package main

import (
	"context"
	"io"
	"path/filepath"
	"strings"

	"grade-business/internal/filingaudit"
	"grade-business/internal/reportextract"
)

// readLocalTopologyText 用途为仅在本机读取已定位的定级报告拓扑图文字。
// 参数 ctx、lines、source、size 为读取上下文、定位段落及原件，remaining 为批次剩余的 OCR 图片数。
// 返回值 有原图出处的 OCR 标签，图像或 OCR 不可用时保留原有文字审核能力。
func readLocalTopologyText(ctx context.Context, lines []filingaudit.Line, source io.ReaderAt, size int64,
	remaining *int,
) []filingaudit.TopologyText {
	seen := make(map[string]bool)
	var labels []filingaudit.TopologyText
	for _, line := range lines {
		for _, name := range line.TopologyImages {
			if *remaining <= 0 || ctx.Err() != nil {
				return labels
			}
			if seen[name] {
				continue
			}
			seen[name] = true
			*remaining -= 1
			image, ok := filingaudit.FilingWordImage(source, size, name)
			if !ok {
				continue
			}
			text, err := reportextract.FilingImageText(ctx, image.Data)
			if err == nil && text != "" {
				labels = append(labels, filingaudit.TopologyText{Location: line.Location + " · " + image.Location, Text: text})
			}
		}
	}
	return labels
}

// filingVisionImage 用途为读取批准区域指定的本地 PDF 物理页或 DOCX 内嵌图。
// 参数 ctx、name、source、size、region 为调用期限、原件及其经过校验的读取范围。
// 返回值 有界原件图像和能否读取的状态。
func filingVisionImage(ctx context.Context, name string, source io.ReaderAt, size int64,
	region filingaudit.VisionRegion,
) (filingaudit.Image, bool) {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".pdf":
		return reportextract.FilingPDFPageImage(ctx, io.NewSectionReader(source, 0, size), region.PDFPage)
	case ".docx":
		return filingaudit.FilingWordImage(source, size, region.WordImage)
	default:
		return filingaudit.Image{}, false
	}
}
