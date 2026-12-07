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
	case ".doc", ".docx":
		input, inputSize, cleanup, err := wordtext.OpenWordDOCX(ctx, name, source, size)
		if err != nil {
			return nil, err
		}
		defer cleanup()
		text, tables, pictures, structure, err := wordtext.DOCXWithTablesAndPictures(input, inputSize)
		lines := wordLines(text)
		attachMatrixCells(lines, tables)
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
		_, _, converted := wordtext.OriginalWordSource(input, inputSize)
		attachTopologyPictures(lines, pictures, converted)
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
// 参数 lines、pictures 为正文和有效媒体引用，converted 表示是否由旧 DOC 转换。
// 返回值 无，重复关系只登记一次，未经图题关联的图片保持原状。
func attachTopologyPictures(lines []Line, pictures []wordtext.Picture, converted bool) {
	for _, picture := range pictures {
		index := picture.Paragraph
		if index < 0 || index >= len(lines) {
			continue
		}
		if !nearbyTopologyCaption(lines, index, converted) || slices.Contains(lines[index].TopologyImages, picture.Name) {
			continue
		}
		lines[index].TopologyImages = append(lines[index].TopologyImages, picture.Name)
	}
}

// LimitWordEvidenceToScope 用途为按划分后的 Word 正文核实附图及表格关键信息。
// 参数 lines 为一个材料范围内保留原始段落位置的连续正文。
// 返回值 无，取证只读取当前范围，保留原件的段落编号。
func LimitWordEvidenceToScope(lines []Line) {
	limitWordEvidenceToScope(lines, false)
}

// LimitConvertedWordEvidenceToScope 用途 为转换后的 DOC 保留同一材料范围内可确认的 Word 图文位置。
// 参数 lines 为一个材料范围内保留转换后物理段号的连续正文。
// 返回值 无，无法确认归属的图文关联被清除。
func LimitConvertedWordEvidenceToScope(lines []Line) {
	limitWordEvidenceToScope(lines, true)
}

// limitWordEvidenceToScope 用途 按材料归属重新检查正文范围内的图像和表格引用。
// 参数 lines、converted 为拆分后的正文及是否由旧 DOC 转换。
// 返回值 无。
func limitWordEvidenceToScope(lines []Line, converted bool) {
	locations := make(map[string]int, len(lines))
	for index, line := range lines {
		locations[line.Location] = index
	}
	for index := range lines {
		line := &lines[index]
		if line.FormRow != nil {
			line.FormRow = scopedFilingFormRow(line.FormRow, locations, len(lines))
		}
		if len(line.TopologyImages) > 0 && !nearbyTopologyCaption(lines, index, converted) {
			line.TopologyImages = nil
		}
		if _, sameScope := locations[line.CertificateSlot]; line.CertificateSlot != "" && !sameScope {
			line.CertificateSlot, line.CertificateTechnology, line.CertificateImages = "", "", nil
		}
	}
}

// nearbyTopologyCaption 用途为检查原图附近是否存在报告拓扑图图题或引用。
// 参数 lines、index、converted 为连续正文、图片下标以及是否由旧 DOC 转换。
// 返回值 找到同范围内短图题或图文引用时为真。
func nearbyTopologyCaption(lines []Line, index int, converted bool) bool {
	if !converted {
		nearby := lines[max(0, index-2):min(len(lines), index+2)]
		return slices.ContainsFunc(nearby, func(line Line) bool {
			text := comparable(line.Text)
			return len([]rune(text)) <= 120 && strings.Contains(text, "拓扑图")
		})
	}
	captions := 0
	for _, offset := range []int{0, -1, 1, -2, 2} {
		caption := index + offset
		if caption < 0 || caption >= len(lines) || !wordTopologyCaption(lines[caption].Text) {
			continue
		}
		if offset == -2 || offset == 2 {
			middle := lines[index+offset/2]
			if strings.TrimSpace(middle.Text) != "" || len(middle.WordImages) != 0 {
				continue
			}
		}
		captions++
	}
	return captions == 1
}

// WordTopologyGaps 用途 记录图题可读但当前 Word 材料范围内缺少可核实正文配图的位置。
// 参数 lines 为同一材料范围内的正文与已核实的 DOCX 图像锚点。
// 返回值 需人工查看原件的图题缺口。
func WordTopologyGaps(lines []Line) []CoverageGap {
	var gaps []CoverageGap
	for i, line := range lines {
		if !wordTopologyCaption(line.Text) {
			continue
		}
		pictures := 0
		for _, offset := range []int{0, -1, 1, -2, 2} {
			index := i + offset
			if index < 0 || index >= len(lines) || len(lines[index].TopologyImages) == 0 {
				continue
			}
			if offset == -2 || offset == 2 {
				middle := lines[i+offset/2]
				if strings.TrimSpace(middle.Text) != "" || len(middle.WordImages) != 0 {
					continue
				}
			}
			pictures += len(lines[index].TopologyImages)
		}
		if pictures != 1 {
			gaps = append(gaps, CoverageGap{Location: line.Location,
				Reason: "无法确认与此图题唯一对应的正文拓扑图，请人工复核"})
		}
	}
	return gaps[:min(len(gaps), TopologyEvidenceLimit)]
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
