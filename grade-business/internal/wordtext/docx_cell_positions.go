package wordtext

import "encoding/xml"

// CellPosition 保存未经合并展开的 Word 表号、物理行和单元格序号，均从一开始。
type CellPosition struct {
	Table, Row, Column int
}

type wordTablePosition struct {
	CellPosition
	depth, rowDepth, cellDepth int
}

// startTablePosition 用途 跟踪原件实体表格、行和单元格，穿透内容控件与插入修订。
// 参数 name 为当前 Word 正文元素。
// 返回值 无，嵌套表也按文档顺序单独登记。
func (p *paragraphReader) startTablePosition(name xml.Name) {
	if !isWordName(name) || p.body == 0 {
		return
	}
	depth := len(p.stack)
	switch name.Local {
	case "tbl":
		parent := p.tableContainer()
		if parent == "body" || parent == "tc" {
			p.tableCount++
			p.tablePositions = append(p.tablePositions, wordTablePosition{
				CellPosition: CellPosition{Table: p.tableCount}, depth: depth,
			})
		}
	case "tr", "tc":
		if len(p.tablePositions) == 0 {
			return
		}
		table := &p.tablePositions[len(p.tablePositions)-1]
		parent := p.tableContainer()
		switch {
		case name.Local == "tr" && parent == "tbl" && table.rowDepth == 0:
			table.Row++
			table.Column, table.rowDepth = 0, depth
		case name.Local == "tc" && parent == "tr" && table.rowDepth > 0 && table.cellDepth == 0:
			table.Column++
			table.cellDepth = depth
		}
	}
}

// tableContainer 用途 找到当前表结构节点真正的 Word 容器。
// 参数 无。
// 返回值 跳过插入修订与内容控件后的直接容器名。
func (p *paragraphReader) tableContainer() string {
	for i := len(p.stack) - 2; i >= 0; i-- {
		name := p.stack[i]
		if !isWordName(name) {
			return ""
		}
		switch name.Local {
		case "sdt", "sdtContent", "ins", "moveTo", "customXml":
			continue
		default:
			return name.Local
		}
	}
	return ""
}

// endTablePosition 用途 在结构闭合时恢复父格位置。
// 参数 depth 为刚关闭的 XML 元素深度。
// 返回值 无。
func (p *paragraphReader) endTablePosition(depth int) {
	if len(p.tablePositions) == 0 {
		return
	}
	last := len(p.tablePositions) - 1
	table := &p.tablePositions[last]
	switch depth {
	case table.cellDepth:
		table.cellDepth = 0
	case table.rowDepth:
		table.rowDepth = 0
	case table.depth:
		p.tablePositions = p.tablePositions[:last]
	}
}

// cellPosition 用途 查询正文元素所在最内层 Word 单元格。
// 参数 无。
// 返回值 原始表格三元坐标，正文段落或非值格位置为空。
func (p *paragraphReader) cellPosition() CellPosition {
	if len(p.tablePositions) > 0 {
		table := p.tablePositions[len(p.tablePositions)-1]
		if table.cellDepth > 0 {
			return table.CellPosition
		}
	}
	return CellPosition{}
}
