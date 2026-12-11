package main

import (
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"grade-business/internal/filingaudit"
	"grade-business/internal/reportextract"
	"grade-business/internal/wordtext"
)

// prepareFilingImageEvidence 用途 预提取指定原件的本机章印与获准时可发送的动态目标图。
// 参数 ctx、doc、format、source、size 为材料及字节输入，dynamic 为视觉开关，whole 表示整份原件归属明确。
// 返回值 无，未能可靠定位或未完成脱敏的候选保留待核。
func prepareFilingImageEvidence(ctx context.Context, doc *filingaudit.Document, format string,
	source io.ReaderAt, size int64, dynamic, whole bool,
) {
	if doc.Kind != "filing_form" && doc.Kind != "classification_report" {
		return
	}
	_, _, legacy := wordtext.OriginalWordSource(source, size)
	var pdf io.ReadSeeker
	if whole && format == ".pdf" {
		pdf = io.NewSectionReader(source, 0, size)
	} else if whole && format == ".docx" && (legacy || filingSealPageCandidate(doc.Lines)) {
		if file, cleanup, err := wordtext.RenderWordPDF(ctx, source, size); err == nil {
			defer cleanup()
			pdf = file
		}
	}
	if pdf != nil {
		doc.SealObservations = readFilingSealPages(ctx, pdf, doc.Kind == "filing_form")
	}
	if !dynamic {
		slog.Info("备案动态视觉跳过", "attachmentId", doc.AttachmentID, "reason", "视觉开关或视觉模型未启用")
		return
	}
	// 先在本机完成图片提取与脱敏，解决预提取阶段尚无用户授权时图片丢失；
	// 是否外发仍由 runTargetVision 的 TargetImagesAuthorized 严格决定。
	authorized := filingaudit.TargetImagesAuthorized(ctx)
	if !authorized {
		slog.Info("备案动态视觉仅本地提取", "attachmentId", doc.AttachmentID,
			"reason", "缺少用户整图外发授权，保留本机脱敏结果不发送")
	}
	if format == ".docx" {
		doc.TargetImages = readTargetVisionImages(*doc, source, size)
	}
	if len(doc.TargetImages) == 0 && pdf != nil && doc.Kind == "classification_report" {
		doc.TargetImages = filingTopologyPDFImage(ctx, pdf, format == ".pdf", *doc)
	}
	slog.Info("备案动态视觉任务", "attachmentId", doc.AttachmentID, "format", format,
		"extracted", len(doc.TargetImages), "includeImages", dynamic)
	var safe []filingaudit.Image
	for _, candidate := range doc.TargetImages {
		original := sha256.Sum256(candidate.Data)
		raster, masked, err := reportextract.RedactFilingImage(ctx, candidate.Data)
		slog.Info("备案动态视觉取证", "attachmentId", doc.AttachmentID,
			"rule", candidate.RuleID, "location", candidate.Location, "maskedRegions", masked, "ready", err == nil)
		if err != nil {
			continue
		}
		candidate.OCRImageDigest = fmt.Sprintf("%x", original)
		candidate.MIME, candidate.Data, candidate.PixelRedacted = "image/png", raster, true
		candidate.Dynamic, candidate.MaskedRegions = true, masked
		safe = append(safe, candidate)
	}
	doc.TargetImages = safe
	slog.Info("备案动态视觉完成", "attachmentId", doc.AttachmentID, "ready", len(safe))
}

// filingSealPageCandidate 用途 判断 Word 文档是否有明确的用章题签或落款需本机渲染。
// 参数 lines 为 Word 正文及表格段落。
// 返回值 含明确用章题签时为真。
func filingSealPageCandidate(lines []filingaudit.Line) bool {
	for _, line := range lines {
		if strings.Contains(line.Text, "（盖章）") || strings.Contains(line.Text, "(盖章)") ||
			strings.Contains(line.Text, "（签章）") || strings.Contains(line.Text, "用章") {
			return true
		}
	}
	return false
}

// readFilingSealPages 用途 在备案表封面或报告末尾的有限物理页做本机红章核验。
// 参数 ctx、pdf、cover 为读取任务、受控版式与是否只查封面。
// 返回值 真实页码、坐标及印文识别信息。
func readFilingSealPages(ctx context.Context, pdf io.ReadSeeker, cover bool) []filingaudit.SealObservation {
	var observations []filingaudit.SealObservation
	for i, picture := range reportextract.FilingPDFImages(ctx, pdf) {
		page := filingImagePage(picture.Location)
		if page == 0 || cover && page != 1 || !cover && i != 0 && page == 1 {
			continue
		}
		started := time.Now()
		text, box, ok := reportextract.FilingRedSeal(ctx, picture.Data)
		if ok {
			observations = append(observations, filingaudit.SealObservation{Page: page, Text: text,
				BBox: box, DurationMS: time.Since(started).Milliseconds()})
		}
	}
	return observations
}

// filingImagePage 用途 读取内部物理页定位的页码。
// 参数 location 为转换器生成的原始页标签。
// 返回值 1 起页码，无法确认为 0。
func filingImagePage(location string) int {
	fields := strings.Fields(location)
	if len(fields) != 3 || fields[0] != "第" || fields[2] != "页" {
		return 0
	}
	page, _ := strconv.Atoi(fields[1])
	return page
}

// filingTopologyPDFImage 用途 只渲染可唯一证明含拓扑图题的 PDF 页。
// 参数 ctx、pdf、nativePDF、doc 为任务、PDF 内容、是否为真正的 PDF 附件及已解析报告。
// 返回值 含物理页、Word 图题段落或单独图像坐标的动态目标图。
func filingTopologyPDFImage(ctx context.Context, pdf io.ReadSeeker, nativePDF bool, doc filingaudit.Document) []filingaudit.Image {
	pages, err := reportextract.FilingPDFText(ctx, pdf)
	if err != nil {
		return nil
	}
	page := 0
	for i, text := range pages {
		if !filingTopologyCaption(text) {
			continue
		}
		if page != 0 {
			return nil
		}
		page = i + 1
	}
	picture, ok := reportextract.FilingPDFPageImage(ctx, pdf, page)
	if !ok {
		return nil
	}
	picture.Topology, picture.RuleID = true, "assets"
	if nativePDF {
		picture.PDFAnchor.Page = page
	}
	if !nativePDF {
		location := ""
		for _, line := range doc.Lines {
			if filingTopologyCaption(line.Text) {
				if location != "" {
					return nil
				}
				location = line.Location
			}
		}
		if location == "" {
			return nil
		}
		picture.Location = location + " · 拓扑图版式页"
	}
	return []filingaudit.Image{picture}
}

// filingTopologyCaption 用途 在 PDF 文字中识别实际图题，排除正文中描述图纸的长句。
// 参数 text 为一页文本或单个 Word 段落。
// 返回值 有短图题且指向拓扑或架构图时为真。
func filingTopologyCaption(text string) bool {
	for _, line := range strings.Split(text, "\n") {
		if filingaudit.FilingTopologyCaption(line) {
			return true
		}
	}
	return false
}
