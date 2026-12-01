package filingaudit

import (
	"strings"

	"grade-business/internal/wordtext"
)

type wordLocation struct {
	Section       string            `json:"section,omitempty"`
	Table         int               `json:"table,omitempty"`
	Row           int               `json:"row,omitempty"`
	Column        int               `json:"column,omitempty"`
	ColumnSpan    int               `json:"columnSpan,omitempty"`
	VerticalMerge string            `json:"verticalMerge,omitempty"`
	Fill          string            `json:"fill,omitempty"`
	Pattern       string            `json:"pattern,omitempty"`
	Symbols       []wordtext.Symbol `json:"symbols,omitempty"`
}

// attachWordStructure 用途 保留有助于分块的 Word 章节、表格和原始视觉标记。
// 参数 lines、tables、paragraphs 取自同一次原件解析并共享段号。
// 返回值 无，现有段落定位和可验证的原文内容不变。
func attachWordStructure(lines []Line, tables []wordtext.Table, paragraphs map[int]wordtext.ParagraphStructure) {
	var headings [9]string
	section := ""
	for i := range lines {
		paragraph := paragraphs[i]
		if paragraph.HeadingLevel > 0 {
			level := paragraph.HeadingLevel - 1
			clear(headings[level:])
			headings[level] = findingText(lines[i].Text, 80)
			section = headingPath(headings)
		}
		if section != "" || len(paragraph.Symbols) > 0 {
			loc := &wordLocation{Section: section}
			for _, symbol := range paragraph.Symbols {
				loc.Symbols = append(loc.Symbols, wordtext.Symbol{
					Font: maskPersonalData(symbol.Font), Code: maskPersonalData(symbol.Code),
				})
			}
			lines[i].Structure = loc
		}
	}
	for i, table := range tables {
		for j, row := range table.Rows {
			column := 1
			for _, cell := range row {
				attachTableCell(lines, cell, i+1, j+1, column)
				column += max(cell.ColumnSpan, 1)
			}
		}
	}
}

// headingPath 用途 将原文标题级别整理为有长度上限的章节路径。
// 参数 headings 为不同大纲级别的已脱敏标题。
// 返回值 当前段落的章节上下文。
func headingPath(headings [9]string) string {
	var path []string
	for _, heading := range headings {
		if heading != "" {
			path = append(path, heading)
		}
	}
	return findingText(strings.Join(path, " / "), 120)
}

// attachTableCell 用途 将单元格物理位置和格式映射到同一原件的所有相关段落。
// 参数 lines、cell 为原件段落和表格单元格，table、row、column 为从一开始的位置。
// 返回值 无，保留行内已有的章节及字形记录。
func attachTableCell(lines []Line, cell wordtext.TableCell, table, row, column int) {
	for i := cell.FirstParagraph; i < min(cell.End, len(lines)); i++ {
		line := &lines[i]
		if line.Structure == nil {
			line.Structure = &wordLocation{}
		}
		loc := line.Structure
		loc.Table, loc.Row, loc.Column = table, row, column
		loc.ColumnSpan = cell.ColumnSpan
		loc.VerticalMerge = maskPersonalData(cell.VerticalMerge)
		loc.Fill, loc.Pattern = cell.DirectFill, maskPersonalData(cell.ShadingPattern)
	}
}
