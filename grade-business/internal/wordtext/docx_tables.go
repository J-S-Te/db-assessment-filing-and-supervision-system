package wordtext

import (
	"encoding/xml"
	"strings"
)

// Table 保存顶层 Word 表格及其前方最近的非空段落。
type Table struct {
	Caption string
	Rows    [][]TableCell
}

// TableCell 保存单元格文字、首个有效段落的零基索引及直接底纹。
type TableCell struct {
	Text           string
	Paragraph      int
	End            int
	DirectFill     string
	FirstParagraph int
	ColumnSpan     int
	VerticalMerge  string
	ShadingPattern string
}

type tableReader struct {
	tables []Table
	table  *Table
	cell   *TableCell
}

// start 用途 在正文的顶层表格中记录物理单元格及其直接背景色。
// 参数 node 为当前 XML 元素，state 提供正文层级和已读段落。
// 返回值 无。
func (r *tableReader) start(node xml.StartElement, state *paragraphReader) {
	if !isWordName(node.Name) || state.body == 0 {
		return
	}
	depth := len(state.stack) - state.body
	switch {
	case depth == 1 && node.Name.Local == "tbl":
		r.table = &Table{}
		for i := len(state.paragraphs) - 1; i >= 0; i-- {
			if state.paragraphs[i] != "" {
				r.table.Caption = state.paragraphs[i]
				break
			}
		}
	case r.table != nil && depth == 2 && node.Name.Local == "tr":
		r.table.Rows = append(r.table.Rows, nil)
	case r.table != nil && depth == 3 && node.Name.Local == "tc" && len(r.table.Rows) > 0:
		last := &r.table.Rows[len(r.table.Rows)-1]
		*last = append(*last, TableCell{Paragraph: len(state.paragraphs), FirstParagraph: len(state.paragraphs), ColumnSpan: 1})
		r.cell = &(*last)[len(*last)-1]
	case r.cell != nil && depth == 5:
		parent := state.stack[len(state.stack)-2]
		if isWordName(parent) && parent.Local == "tcPr" {
			r.cell.captureProperties(node)
		}
	}
}

// end 用途 完成单元格与正文段落的映射并收集顶层表格。
// 参数 name 为结束元素，state 提供更新后的 XML 层级和段落。
// 返回值 无。
func (r *tableReader) end(name xml.Name, state *paragraphReader) {
	if r.table == nil || !isWordName(name) {
		return
	}
	depth := len(state.stack) + 1 - state.body
	switch {
	case depth == 3 && name.Local == "tc" && r.cell != nil:
		r.cell.End = len(state.paragraphs)
		paragraphs := state.paragraphs[r.cell.Paragraph:]
		r.cell.Text = strings.TrimSpace(strings.Join(paragraphs, " "))
		for index, paragraph := range paragraphs {
			if paragraph != "" {
				r.cell.Paragraph += index
				break
			}
		}
		r.cell = nil
	case depth == 1 && name.Local == "tbl":
		r.tables = append(r.tables, *r.table)
		r.table = nil
	}
}

// directCellFill 用途 读取 Word 保存的单元格纯色底纹，使用正文预览所读取的 RGB。
// 参数 attributes 为单元格底纹属性。
// 返回值 大写 RGB 色值，或空值表示没有可确认的直接纯色。
func directCellFill(attributes []xml.Attr) string {
	var value, fill string
	for _, attribute := range attributes {
		if !isWordName(attribute.Name) {
			continue
		}
		switch attribute.Name.Local {
		case "val":
			value = attribute.Value
		case "fill":
			fill = strings.ToUpper(attribute.Value)
		}
	}
	if (value != "" && value != "clear") || len(fill) != 6 ||
		strings.Trim(fill, "0123456789ABCDEF") != "" {
		return ""
	}
	return fill
}
