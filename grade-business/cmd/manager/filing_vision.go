package main

import (
	"context"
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
	legacy   wordtext.EmbeddedPicture
}

// readFilingEvidence 用途为在原件仍打开时按已分类范围补充本机标签和已批准的视觉区域。
// 参数 ctx、docs、originalLines、name、source、size、model、remaining 为任务、审核范围、
// 划分前原件锚点、文件名、原件、大小、批准配置和本批 OCR 剩余额度。
// 返回值 无，更新对应报告和可确认归属的视觉区域及覆盖缺口。
func readFilingEvidence(ctx context.Context, docs []filingaudit.Document, originalLines []filingaudit.Line,
	name string, source io.ReaderAt, size int64, model *filingaudit.DeepSeek, remaining *int,
) {
	if len(docs) == 0 {
		return
	}
	restricted := filingEvidenceNeedsAnchors(docs)
	format := strings.ToLower(filepath.Ext(name))
	var legacySites [][]filingaudit.LegacyTopologySite
	if format == ".doc" {
		legacySites = readLegacyReportTopologies(ctx, docs, source, size, remaining)
	}
	for index := range docs {
		doc := &docs[index]
		if restricted && (format == ".docx" || format == ".doc") {
			filingaudit.LimitWordEvidenceToScope(doc.Lines)
		}
		if doc.Kind == "classification_report" && format == ".docx" {
			doc.LocalTopologyText = readLocalTopologyText(ctx, doc.Lines, source, size, remaining)
		}
	}
	// 每个回调串行处理同一批准区域，裁切完成后只写回读取时已核实的范围。
	var target filingVisualTarget
	model.VisitApprovedVisualImages(ctx, source, size,
		func(ctx context.Context, region filingaudit.VisionRegion) (filingaudit.Image, bool) {
			if region.DOCParagraph != 0 {
				target = locateLegacyTopologyTarget(docs, originalLines, format, region.DOCParagraph, legacySites, restricted)
			} else {
				target = locateFilingVisualTarget(docs, originalLines, format, region, restricted)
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
}

// readLegacyReportTopologies 从同一旧版原件读取可验证的正文配图并在本机识别标签。
// 参数 ctx、docs、source、size、remaining 为任务、各范围、原件内容、大小和本机 OCR 额度。
// 返回值 每个材料范围按原段号索引的拓扑图位置，可供精确审批匹配使用。
func readLegacyReportTopologies(ctx context.Context, docs []filingaudit.Document, source io.ReaderAt,
	size int64, remaining *int,
) [][]filingaudit.LegacyTopologySite {
	if !slices.ContainsFunc(docs, func(doc filingaudit.Document) bool {
		return doc.Kind == "classification_report" && slices.ContainsFunc(doc.Lines, func(line filingaudit.Line) bool {
			return filingaudit.FilingLegacyTopologyCaption(line.Text)
		})
	}) {
		return nil
	}
	_, pictures, err := wordtext.DOCWithPictures(source, size, true)
	sites := make([][]filingaudit.LegacyTopologySite, len(docs))
	for index := range docs {
		doc := &docs[index]
		if doc.Kind != "classification_report" {
			continue
		}
		sites[index] = filingaudit.FilingLegacyTopologySites(doc.Lines, pictures)
		for _, site := range sites[index] {
			if site.Location == "" {
				reason := "无法确认与此图题对应的正文内嵌拓扑图或图像归属"
				if err != nil {
					reason = "旧版 Word 原件图像读取失败，无法确认与此图题对应的拓扑图"
				}
				doc.VisualGaps = append(doc.VisualGaps, filingaudit.CoverageGap{Location: site.Caption, Reason: reason})
				continue
			}
			text, failure := readLegacyTopologyLabels(ctx, site.Picture, remaining)
			doc.LocalTopologyText = append(doc.LocalTopologyText, filingaudit.TopologyText{
				Location: site.Location, Text: text, Failure: failure,
			})
		}
	}
	return sites
}

// readLegacyTopologyLabels 识别旧版正文配图中的文字标签，区分未读、不可解码和工具失败。
// 参数 ctx、picture、remaining 为任务、原段落的已验证图片和本批 OCR 图片余量。
// 返回值 可读文字或未读取的明确原因。
func readLegacyTopologyLabels(ctx context.Context, picture wordtext.EmbeddedPicture, remaining *int) (string, string) {
	if err := ctx.Err(); err != nil {
		return "", reportextract.FilingImageTextFailure(err)
	}
	if len(picture.Data) == 0 {
		return "", "旧版 Word 内嵌图像无法解码为本机 OCR 支持的栅格图"
	}
	if *remaining <= 0 {
		return "", "本批拓扑图 OCR 已达到图片数量上限，此图未读取"
	}
	*remaining -= 1
	return readTopologyPixels(ctx, picture.Data)
}

// locateLegacyTopologyTarget 按原件段号查找审批指定的唯一旧版 Word 拓扑图。
// 参数 docs、original、format、paragraph、sites、restricted 为各范围、原稿、类型、审批段号和已验证图片归属。
// 返回值 可读取的原件图像与范围，或归属及原图不可用的原因。
func locateLegacyTopologyTarget(docs []filingaudit.Document, original []filingaudit.Line, format string,
	paragraph int, sites [][]filingaudit.LegacyTopologySite, restricted bool,
) filingVisualTarget {
	position := fmt.Sprintf("第 %d 段", paragraph)
	target := filingVisualTarget{index: -1, location: position + " · 旧版内嵌图像"}
	if format != ".doc" {
		target.reason = "批准的图像位置与原件格式不匹配"
		return target
	}
	for index, candidates := range sites {
		for _, site := range candidates {
			if site.Picture.Paragraph == paragraph && site.Location == target.location {
				target.index, target.legacy = index, site.Picture
			}
		}
	}
	if restricted && !uniqueLegacyTopologyScope(docs, original, position) {
		target.index, target.reason = -1, "旧版内嵌图像的段落无法唯一归属到已确认的原件范围"
	} else if target.index < 0 {
		target.reason = "批准的段落缺少与图题唯一对应的旧版 Word 正文内嵌拓扑图"
	} else if len(target.legacy.Data) == 0 {
		target.reason = "已定位的原件拓扑图无法解码为受支持的栅格图"
	}
	return target
}

// uniqueLegacyTopologyScope 检查审批段号在完整原件及持有范围内均唯一存在。
// 参数 docs、original、position 为材料范围、拆分前原文及真实段号。
// 返回值 原件和已识别范围都仅有一处匹配时为真。
func uniqueLegacyTopologyScope(docs []filingaudit.Document, original []filingaudit.Line, position string) bool {
	_, originalCount := filingVisualAnchors(original, "", position)
	var scopeCount int
	for _, doc := range docs {
		_, count := filingVisualAnchors(doc.Lines, "", position)
		scopeCount += count
	}
	return originalCount == 1 && scopeCount == 1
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
	if region.DOCParagraph != 0 {
		image = filingaudit.Image{Topology: true, MIME: target.legacy.MIME, Data: target.legacy.Data}
		ok = len(image.Data) != 0
	} else if region.WordImage == "" {
		image, ok = reportextract.FilingPDFPageImage(ctx, io.NewSectionReader(source, 0, size), region.PDFPage)
	} else {
		image, ok = filingaudit.FilingWordImage(source, size, region.WordImage)
	}
	if !ok {
		target.reason = "已批准的原件图像无法读取、解码或渲染"
		return image, false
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
