package main

import (
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"strings"

	"grade-business/internal/filingaudit"
	"grade-business/internal/reportextract"
	"grade-business/internal/wordtext"
)

// readLocalTopologyText 用途为仅在本机读取已定位的定级报告拓扑图文字。
// 参数 ctx、lines、source、size 为读取上下文、定位段落及原件，remaining 为批次剩余的 OCR 图片数。
// 返回值 有原图出处的标签或具体未读原因。
func readLocalTopologyText(ctx context.Context, lines []filingaudit.Line, source io.ReaderAt, size int64,
	remaining *int,
) []filingaudit.TopologyText {
	// 同一媒体的多个引用可能只有一处实际渲染，优先使用已核实的正文段落。
	visible := make(map[string]int)
	for index, line := range lines {
		for _, name := range line.TopologyImages {
			if _, known := visible[name]; !known && slices.Contains(line.WordImages, name) {
				visible[name] = index
			}
		}
	}
	seen := make(map[string]bool)
	var results []filingaudit.TopologyText
	for index, line := range lines {
		for _, name := range line.TopologyImages {
			preferred, hasVerified := visible[name]
			if seen[name] || hasVerified && preferred != index {
				continue
			}
			seen[name] = true
			result := filingaudit.TopologyText{Location: line.Location + " · 内嵌图像 " + name}
			result.Text, result.Failure = readTopologyImageLabels(ctx, source, size, line, name, remaining)
			results = append(results, result)
			if ctx.Err() != nil || len(results) == filingaudit.TopologyEvidenceLimit {
				return results
			}
		}
	}
	return results
}

// readTopologyImageLabels 用途为读取单张报告拓扑图的标签并区分本机未读原因。
// 参数 ctx、source、size、line、name、remaining 为任务、原件、大小、原段落、媒体名和批次额度。
// 返回值 可读文字和受控的失败原因，两者只有一项非空。
func readTopologyImageLabels(ctx context.Context, source io.ReaderAt, size int64, line filingaudit.Line,
	name string, remaining *int,
) (string, string) {
	if err := ctx.Err(); err != nil {
		return "", reportextract.FilingImageTextFailure(err)
	}
	if *remaining <= 0 {
		return "", "本批拓扑图 OCR 已达到图片数量上限，此图未读取"
	}
	*remaining -= 1
	image, ok := filingaudit.FilingWordImage(source, size, name)
	if !ok {
		return "", "内嵌图像无法解码，未执行本机 OCR"
	}
	if !slices.Contains(line.WordImages, name) {
		return "", "无法核实内嵌图像在报告正文中可见，未执行本机 OCR"
	}
	return readTopologyPixels(ctx, image.Data)
}

// readTopologyPixels 在本机读取经原件定位的有界拓扑图标签。
// 参数 ctx、data 为任务及原图栅格字节。
// 返回值 本机读到的文字或可展示的失败原因。
func readTopologyPixels(ctx context.Context, data []byte) (string, string) {
	text, err := reportextract.FilingImageText(ctx, data)
	if err != nil {
		return "", reportextract.FilingImageTextFailure(err)
	}
	if text == "" {
		return "", "本机 OCR 已执行，未识别到可读标签"
	}
	return text, ""
}

type filingVisualTarget struct {
	index    int
	location string
	reason   string
}

// effectiveWordFormat 用途 区分原始附件扩展名与转换后可实际解析的 Word 格式。
func effectiveWordFormat(format string, converted bool) string {
	if converted {
		return ".docx"
	}
	return strings.ToLower(format)
}

// readFilingEvidence 用途为在原件仍打开时按已分类范围补充本机标签和已批准的视觉区域。
// 参数 ctx、docs、originalLines、name、source、size、model、remaining 为任务、审核范围、
// 划分前原件锚点、文件名、原件、大小、批准配置和本批 OCR 剩余额度。
// 返回值 无，更新对应报告和可确认归属的视觉区域及覆盖缺口。
func readFilingEvidence(ctx context.Context, docs []filingaudit.Document, originalLines []filingaudit.Line,
	name string, source io.ReaderAt, size int64, model *filingaudit.DeepSeek, _ *int,
) {
	if len(docs) == 0 {
		return
	}
	original, originalSize, converted := wordtext.OriginalWordSource(source, size)
	restricted := filingEvidenceNeedsAnchors(docs)
	format := strings.ToLower(filepath.Ext(name))
	wordFormat := effectiveWordFormat(format, converted)
	for index := range docs {
		doc := &docs[index]
		if restricted && wordFormat == ".docx" {
			if converted {
				filingaudit.LimitConvertedWordEvidenceToScope(doc.Lines)
			} else {
				filingaudit.LimitWordEvidenceToScope(doc.Lines)
			}
		}
		// 拓扑图不再做本地 OCR 识字；图像由动态视觉任务直接读取。
		// 这里只保留目标图提取及后续整图核验。
	}
	// 每个回调串行处理同一批准区域，裁切完成后只写回读取时已核实的范围。
	var target filingVisualTarget
	model.VisitApprovedVisualImages(ctx, original, originalSize,
		func(ctx context.Context, region filingaudit.VisionRegion) (filingaudit.Image, bool) {
			if region.DOCParagraph != 0 {
				target = filingVisualTarget{index: -1,
					location: fmt.Sprintf("旧版 Word 第 %d 段", region.DOCParagraph),
					reason:   "旧段号审批待人工复核，请按转换后的 DOCX 图片位置重新审批"}
				return filingaudit.Image{}, false
			}
			target = locateFilingVisualTarget(docs, originalLines, format, region, restricted)
			if converted && region.WordImageSHA256 == "" {
				target.reason = "转换图片须按当前位置和图片摘要重新审批"
			}
			if target.reason != "" {
				return filingaudit.Image{}, false
			}
			return readFilingApprovedRegion(ctx, source, size, region, docs[target.index], &target)
		}, func(region filingaudit.VisionRegion, image filingaudit.Image, ok bool) {
			if !ok && target.reason == "" && region.OCROriginalImage && region.Crop == (filingaudit.VisionRect{}) {
				target.reason = "批准用于 OCR 的原图无法核实为当前报告的可用拓扑图"
			}
			recordFilingApprovedRegion(docs, target, image, ok)
		})
	if !restricted {
		prepareFilingImageEvidence(ctx, &docs[0], wordFormat, source, size, model.TargetVisionEnabled(), true)
	} else if wordFormat == ".docx" && model.TargetVisionEnabled() {
		for i := range docs {
			prepareFilingImageEvidence(ctx, &docs[i], wordFormat, source, size, true, false)
		}
	}
}

// filingEvidenceNeedsAnchors 用途为区分完整分件和只保留了部分原件的读取范围。
// 参数 docs 为从同一原件分类的审核材料。
// 返回值 若发送批准区域前仍需证明它完整属于一个范围，则为真。
func filingEvidenceNeedsAnchors(docs []filingaudit.Document) bool {
	return len(docs) != 1 || docs[0].ScopeID != "" ||
		(len(docs[0].Lines) != 0 && docs[0].UnreadableReason != "")
}

// locateFilingVisualTarget 用途为按原始正文锚点确定批准区域的唯一审核材料。
// 参数 docs、originalLines、format、region、restricted 为各范围、划分前锚点、扩展名、批准区域及是否须核对。
// 返回值 成功时指定范围和位置，失败时保留拒绝发送的具体原因。
func locateFilingVisualTarget(docs []filingaudit.Document, originalLines []filingaudit.Line, format string,
	region filingaudit.VisionRegion, restricted bool,
) filingVisualTarget {
	target := filingVisualTarget{index: -1}
	var expectedFormat string
	if region.WordImage != "" {
		target.location, expectedFormat = "内嵌图像 "+region.WordImage, ".docx"
	} else {
		target.location, expectedFormat = fmt.Sprintf("第 %d 页", region.PDFPage), ".pdf"
	}
	if format != expectedFormat {
		target.reason = "批准的图像位置与原件格式不匹配"
		return target
	}
	if !restricted {
		target.index = 0
		return target
	}
	page, paragraph := target.location, ""
	var scopedCount int
	for index, doc := range docs {
		location, count := filingVisualAnchors(doc.Lines, region.WordImage, page)
		if count == 0 {
			continue
		}
		if target.index >= 0 {
			target.index, target.reason = -1, "批准区域的媒体或物理页同时出现在多个审核范围，无法唯一归属"
			return target
		}
		target.index, paragraph, scopedCount = index, location, count
	}
	_, originalCount := filingVisualAnchors(originalLines, region.WordImage, page)
	if target.index < 0 || originalCount == 0 {
		target.index, target.reason = -1, "批准区域在已确认正文中缺少可核实的原始段落或物理页锚点"
		return target
	}
	if scopedCount != originalCount {
		target.index, target.reason = -1, "批准区域的媒体或物理页还出现在未确认或未读取的原件范围，无法唯一归属"
		return target
	}
	if region.WordImage != "" && paragraph != "" {
		target.location = paragraph + " · " + target.location
	}
	return target
}

// filingVisualAnchors 用途为统计批准位置在原件段落或物理页上的出现次数。
// 参数 lines、wordImage、page 为有原始位置的正文、批准的媒体名或物理页位置。
// 返回值 首个锚点位置和锚点条数，未找到时为空和零。
func filingVisualAnchors(lines []filingaudit.Line, wordImage, page string) (string, int) {
	var location string
	var count int
	for _, line := range lines {
		if line.Location == "" || wordImage != "" && !slices.Contains(line.WordImages, wordImage) ||
			wordImage == "" && line.Location != page {
			continue
		}
		if count == 0 {
			location = line.Location
		}
		count++
	}
	return location, count
}

// readFilingApprovedRegion 用途为读取单个已批准区域并按归属范围标注图像用途。
// 参数 ctx、source、size、region、doc、target 为任务、原件、大小、批准配置、对应材料及其位置。
// 返回值 交给批准裁切流程的本地图像及读取状态。
func readFilingApprovedRegion(ctx context.Context, source io.ReaderAt, size int64,
	region filingaudit.VisionRegion, doc filingaudit.Document, target *filingVisualTarget,
) (filingaudit.Image, bool) {
	var image filingaudit.Image
	var ok bool
	if region.WordImage == "" {
		image, ok = reportextract.FilingPDFPageImage(ctx, io.NewSectionReader(source, 0, size), region.PDFPage)
	} else {
		image, ok = filingaudit.FilingWordImage(source, size, region.WordImage)
	}
	if !ok {
		target.reason = "已批准的原件图像无法读取、解码或渲染"
		return image, false
	}
	if region.WordImageSHA256 != "" && fmt.Sprintf("%x", sha256.Sum256(image.Data)) != region.WordImageSHA256 {
		target.reason = "转换图片已变化，需核对并重新审批"
		return filingaudit.Image{}, false
	}
	image.Location = target.location
	if doc.Kind == "classification_report" && region.RuleID == "assets" {
		if location := filingaudit.FilingTopologyImageLocation(doc.Lines, region.WordImage); location != "" {
			image.Topology, image.Location = true, location+" · 内嵌图像 "+region.WordImage
		} else if region.PDFPage != 0 && slices.ContainsFunc(doc.Lines, func(line filingaudit.Line) bool {
			return line.Location == target.location && filingaudit.FilingTopologyCaption(line.Text)
		}) {
			image.Topology = true
		}
	}
	if doc.Kind == "filing_form" && region.RuleID == "filing_certificate" {
		if technology, location := filingaudit.FilingCertificateImageLocation(doc.Lines, region.WordImage); technology != "" {
			image.CertificateTechnology, image.Location = technology, location+" · 内嵌图像 "+region.WordImage
		}
	}
	target.location = image.Location
	return image, true
}

// recordFilingApprovedRegion 用途为保存成功裁切的图像或定位其未覆盖原因。
// 参数 docs、target、image、ok 为同原件各范围、归属结果、批准裁切及其状态。
// 返回值 无，无法确认归属时仅记录待核位置。
func recordFilingApprovedRegion(docs []filingaudit.Document, target filingVisualTarget,
	image filingaudit.Image, ok bool,
) {
	if ok {
		docs[target.index].Images = append(docs[target.index].Images, image)
		return
	}
	if target.reason == "" {
		target.reason = "批准区域的原图尺寸、裁切或脱敏边界无法核验"
	}
	gap := filingaudit.CoverageGap{Location: target.location, Reason: target.reason}
	if target.index >= 0 {
		doc := &docs[target.index]
		doc.VisualGaps = append(doc.VisualGaps, gap)
		return
	}
	for index := range docs {
		docs[index].VisualGaps = append(docs[index].VisualGaps, gap)
	}
}
