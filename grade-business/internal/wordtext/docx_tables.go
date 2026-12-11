package wordtext

import (
	"encoding/xml"
	"strings"
)

// Table 保存顶层 Word 表格及其前方最近的非空段落。
type Table struct {
	Caption         string
	Rows            [][]TableCell
	RepeatedHeaders []bool
	// Grid 是展开 gridSpan/vMerge 后的矩形逻辑网格，供标签相对定位使用。
	Grid [][]GridCell
}

// GridCell 保存逻辑网格位置及原物理单元格的文本、底纹和段落定位。
type GridCell struct {
	Text           string
	Shading        string
	ShadingPattern string
	Paragraph      int
	End            int
	Row            int
	Column         int
	RowSpan        int
	ColumnSpan     int
	OriginRow      int
	OriginColumn   int
	Continuation   bool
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
	tables     []Table
	table      *Table
	cell       *TableCell
	headerRows []bool
}

// start 用途 在正文的顶层表格中记录物理单元格及其直接背景色。
// 参数 node 为当前 XML 元素，state 提供正文层级和已读段落。
// 返回值 无。
func (r *tableReader) start(node xml.StartElement, state *paragraphReader) {
	if !isWordName(node.Name) || len(state.tablePositions) != 1 {
		return
	}
	depth := len(state.stack)
	position := state.tablePositions[0]
	switch {
	case depth == position.depth:
		r.table = &Table{}
		r.headerRows = nil
		for i := len(state.paragraphs) - 1; i >= 0; i-- {
			if state.paragraphs[i] != "" {
				r.table.Caption = state.paragraphs[i]
				break
			}
		}
	case r.table != nil && depth == position.rowDepth:
		r.table.Rows = append(r.table.Rows, nil)
		r.headerRows = append(r.headerRows, false)
	case r.table != nil && node.Name.Local == "tblHeader" && depth == position.rowDepth+2 &&
		state.wordAncestors("trPr", "tr"):
		value := wordAttribute(node, "val")
		r.headerRows[len(r.headerRows)-1] = value == "" || value == "1" || value == "on" || value == "true"
	case r.table != nil && depth == position.cellDepth && len(r.table.Rows) > 0:
		last := &r.table.Rows[len(r.table.Rows)-1]
		*last = append(*last, TableCell{Paragraph: len(state.paragraphs), FirstParagraph: len(state.paragraphs), ColumnSpan: 1})
		r.cell = &(*last)[len(*last)-1]
	case r.cell != nil && depth == position.cellDepth+2:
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
	if r.table == nil || !isWordName(name) || len(state.tablePositions) != 1 {
		return
	}
	depth := len(state.stack) + 1
	position := state.tablePositions[0]
	switch {
	case depth == position.cellDepth && r.cell != nil:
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
	case depth == position.depth:
		r.table.RepeatedHeaders = repeatedTableHeaders(r.table.Rows, r.headerRows)
		r.table.Grid = expandTableGrid(r.table.Rows)
		r.tables = append(r.tables, *r.table)
		r.table = nil
	}
}

func expandTableGrid(rows [][]TableCell) [][]GridCell {
	if len(rows) == 0 {
		return nil
	}
	grid := make([][]GridCell, len(rows))
	width := 0
	for rowIndex, row := range rows {
		col := 0
		for _, cell := range row {
			span := max(cell.ColumnSpan, 1)
			originRow, originCol := rowIndex, col
			continuation := cell.VerticalMerge == "continue"
			if continuation && rowIndex > 0 && col < len(grid[rowIndex-1]) {
				above := grid[rowIndex-1][col]
				originRow, originCol = above.OriginRow-1, above.OriginColumn-1
			}
			if continuation {
				for offset := 0; offset < span; offset++ {
					grid[rowIndex] = append(grid[rowIndex], GridCell{Row: rowIndex + 1, Column: col + offset + 1,
						RowSpan: 1, ColumnSpan: 1, OriginRow: originRow + 1,
						OriginColumn: originCol + offset + 1, Continuation: true})
				}
				col += span
				continue
			}
			for offset := 0; offset < span; offset++ {
				item := GridCell{Text: cell.Text, Shading: cell.DirectFill, ShadingPattern: cell.ShadingPattern,
					Paragraph: cell.Paragraph, End: cell.End, Row: rowIndex + 1, Column: col + offset + 1,
					RowSpan: 1, ColumnSpan: span, OriginRow: rowIndex + 1, OriginColumn: col + 1}
				if offset != 0 {
					item.Text, item.Paragraph, item.End = "", 0, 0
					item.Continuation = true
				}
				grid[rowIndex] = append(grid[rowIndex], item)
			}
			col += span
		}
		width = max(width, len(grid[rowIndex]))
	}
	for i := range grid {
		for len(grid[i]) < width {
			grid[i] = append(grid[i], GridCell{Row: i + 1, Column: len(grid[i]) + 1, OriginRow: i + 1,
				OriginColumn: len(grid[i]) + 1, Continuation: true})
		}
	}
	for _, row := range grid {
		for _, cell := range row {
			if !cell.Continuation || cell.OriginRow <= 0 || cell.OriginRow > len(grid) ||
				cell.OriginColumn <= 0 || cell.OriginColumn > len(grid[cell.OriginRow-1]) {
				continue
			}
			origin := &grid[cell.OriginRow-1][cell.OriginColumn-1]
			origin.RowSpan = max(origin.RowSpan, cell.Row-cell.OriginRow+1)
		}
	}
	return grid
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
