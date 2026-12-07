package filingaudit

import (
	"context"
	"io"
	"path"
	"slices"
	"strconv"
	"strings"

	"grade-business/internal/wordtext"
)

// PDFText 从有界的本地 PDF 输入中读取文字层并保留物理分页。
type PDFText func(context.Context, io.ReadSeeker) ([]string, error)

// Parse 用途 根据保存附件的格式读取可用于规则比对的原文。
// 参数 ctx、name、source、size 和 pdf 分别为执行上下文、文件名、内容、大小和文字层解析器。
// 返回值 带实际位置的文档文字，或类型、边界及解析错误。
func Parse(ctx context.Context, name string, source io.ReaderAt, size int64, pdf PDFText) ([]Line, error) {
	switch strings.ToLower(path.Ext(name)) {
	case ".doc":
		text, pictures, err := wordtext.DOCWithPictures(source, size, false)
		lines := wordLines(text)
		// 旧版 DOC 只能读出逐格文字，按栏名补出逻辑行，让按行读取的规则同样可用。
		attachLegacyFilingFormRows(lines)
		locations := make([]int, 0, len(pictures))
		for _, picture := range pictures {
			locations = append(locations, picture.Paragraph-1)
		}
		attachCertificatePictures(lines, locations, false)
		return lines, err
	case ".docx":
		text, tables, pictures, structure, err := wordtext.DOCXWithTablesAndPictures(source, size)
		lines := wordLines(text)
		attachMatrixCells(lines, tables)
		attachTopologyPictures(lines, pictures)
		attachWordStructure(lines, tables, structure)
		attachFilingFormRows(lines, tables)
		var locations []int
		for _, picture := range pictures {
			if !picture.VerifiedImage || picture.Paragraph < 0 || picture.Paragraph >= len(lines) {
				continue
			}
			line := &lines[picture.Paragraph]
			if !slices.Contains(line.WordImages, picture.Name) {
				line.WordImages = append(line.WordImages, picture.Name)
				locations = append(locations, picture.Paragraph)
			}
		}
		attachCertificatePictures(lines, locations, true)
		for _, picture := range pictures {
			if picture.VerifiedImage && picture.Paragraph >= 0 && picture.Paragraph < len(lines) &&
				lines[picture.Paragraph].CertificateTechnology != "" {
				line := &lines[picture.Paragraph]
				line.CertificateImages = append(line.CertificateImages, picture.Name)
			}
		}
		return lines, err
	case ".pdf":
		if pdf == nil || size < 1 || size > 20<<20 {
			return nil, wordtext.ErrInvalid
		}
		pages, err := pdf(ctx, io.NewSectionReader(source, 0, size))
		return pdfLines(pages), err
	case ".xlsx":
		return workbookLines(source, size)
	default:
		return nil, wordtext.ErrInvalid
	}
}

// attachTopologyPictures 用途为把图题或图文引用附近的内嵌图片关联到原始段落。
// 参数 lines、pictures 为同一原件中保持顺序的段落和有效媒体引用。
// 返回值 无，重复关系只登记一次，未经图题关联的图片保持原状。
func attachTopologyPictures(lines []Line, pictures []wordtext.Picture) {
	for _, picture := range pictures {
		index := picture.Paragraph
		if index < 0 || index >= len(lines) {
			continue
		}
		if !nearbyTopologyCaption(lines, index) || slices.Contains(lines[index].TopologyImages, picture.Name) {
			continue
		}
		lines[index].TopologyImages = append(lines[index].TopologyImages, picture.Name)
	}
}

// LimitWordEvidenceToScope 用途为按划分后的 Word 正文核实附图及表格关键信息。
// 参数 lines 为一个材料范围内保留原始段落位置的连续正文。
// 返回值 无，取证只读取当前范围，保留原件的段落编号。
func LimitWordEvidenceToScope(lines []Line) {
	locations := make(map[string]int, len(lines))
	for index, line := range lines {
		locations[line.Location] = index
	}
	for index := range lines {
		line := &lines[index]
		if line.FormRow != nil {
			line.FormRow = scopedFilingFormRow(line.FormRow, locations, len(lines))
		}
		if len(line.TopologyImages) > 0 && !nearbyTopologyCaption(lines, index) {
			line.TopologyImages = nil
		}
		if _, sameScope := locations[line.CertificateSlot]; line.CertificateSlot != "" && !sameScope {
			line.CertificateSlot, line.CertificateTechnology, line.CertificateImages = "", "", nil
		}
	}
}

// nearbyTopologyCaption 用途为检查原图附近是否存在报告拓扑图图题或引用。
// 参数 lines 和 index 分别为可核对的连续正文及内嵌图段落下标。
// 返回值 找到同范围内短图题或图文引用时为真。
func nearbyTopologyCaption(lines []Line, index int) bool {
	nearby := lines[max(0, index-2):min(len(lines), index+2)]
	return slices.ContainsFunc(nearby, func(line Line) bool {
		text := comparable(line.Text)
		return len([]rune(text)) <= 120 && strings.Contains(text, "拓扑图")
	})
}

// wordLines 将 Word 正文及表格段落保留为从一开始的定位。
// 参数 text 为解析得到的全部段落。
// 返回值 带段落序号的文字。
func wordLines(text []string) []Line {
	lines := make([]Line, 0, len(text))
	for i, paragraph := range text {
		lines = append(lines, Line{Location: "第 " + strconv.Itoa(i+1) + " 段", Text: paragraph})
	}
	return lines
}

// pdfLines 将 PDF 的物理页拆为原文行。
// 参数 pages 为正序物理页中的文字层。
// 返回值 带准确页码的原文片段。
func pdfLines(pages []string) []Line {
	var lines []Line
	for i, page := range pages {
		location := "第 " + strconv.Itoa(i+1) + " 页"
		if strings.TrimSpace(page) == "" {
			lines = append(lines, Line{Location: location})
			continue
		}
		for raw := range strings.SplitSeq(page, "\n") {
			if line := strings.TrimSpace(raw); line != "" {
				lines = append(lines, Line{Location: location, Text: line})
			}
		}
	}
	return lines
}
