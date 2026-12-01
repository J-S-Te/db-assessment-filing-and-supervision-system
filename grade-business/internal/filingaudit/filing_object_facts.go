package filingaudit

import (
	"strings"
)

const (
	filingObjectField   = "object_number"
	filingCurrentCount  = "current_count"
	filingTotalCount    = "total_count"
	filingCountRelation = "object_count_relation"
)

type filingCountBlock struct {
	key      string
	label    string
	minLevel int
	cells    []filingFormCell
}

// filingObjectFields 用途 读取备案表中具有物理行列依据的编号与数量。
// 参数 doc 为单份备案表及段落所在的 Word 表格行。
// 返回值 有结构依据的字段，空编号栏保留键以阻止回退到相邻段落。
func filingObjectFields(doc Document) map[string][]value {
	fields := make(map[string][]value)
	for _, line := range doc.Lines {
		row := line.FormRow
		if row == nil || row.Table != 2 {
			continue
		}
		cells := filingLabeledCells(row.Cells, "02", labels["object"])
		if len(cells) == 0 {
			continue
		}
		if _, known := fields["object"]; !known {
			fields["object"] = nil
		}
		if raw, ok := filingObjectCellValue(cells[1:]); ok {
			ref := filingBlockEvidence(doc, cells)
			fields["object"] = append(fields["object"], value{text: raw, source: ref})
		}
	}
	for _, block := range filingCountBlocks(doc) {
		cells := block.cells
		if _, known := fields[block.key]; !known {
			fields[block.key] = nil
		}
		if len(cells) >= 2 && filled(cells[1].Text) {
			fields[block.key] = append(fields[block.key], value{text: cells[1].Text,
				source: filingBlockEvidence(doc, cells)})
		}
	}
	return fields
}

// checkStructuredFilingNumbers 用途 复算可确认范围内的 Word 五位编号。
// 参数 out、doc 为核验输出及带实际表格的备案表。
// 返回值 无，结构不完整时保留待核事项。
func checkStructuredFilingNumbers(out *evaluation, doc Document) {
	for _, item := range filingObjectFields(doc)["object"] {
		out.addEvidence(item.source)
		if objectNumberValue(item.text) == "" {
			out.Failed = append(out.Failed, "表二 02 已实填的定级对象编号应为五位数字，且本单位顺序号应从 001 起")
		}
	}
}

// filingLabeledCells 用途 从一行开头识别同格或单独一格的栏号及实际字段名。
// 参数 cells 为原件单元格，ordinal 为字段号，names 为等价名称。
// 返回值 从字段名开始的单元格，字段不匹配时为空。
func filingLabeledCells(cells []filingFormCell, ordinal string, names []string) []filingFormCell {
	if len(cells) > 1 && comparable(cells[0].Text) == ordinal {
		cells = cells[1:]
	}
	if len(cells) == 0 {
		return nil
	}
	label := strings.TrimPrefix(comparable(cells[0].Text), ordinal)
	for _, name := range names {
		if label == comparable(name) {
			return cells
		}
	}
	return nil
}

// filingObjectCellValue 用途 按同一行从左至右读取编号的全部实填格。
// 参数 cells 为编号标签之后的原件单元格。
// 返回值 保留原始分格的值及是否可以确认读取范围。
func filingObjectCellValue(cells []filingFormCell) (string, bool) {
	if len(cells) == 1 && filled(cells[0].Text) {
		return cells[0].Text, true
	}
	if len(cells) != 5 {
		return "", false
	}
	parts := make([]string, 0, len(cells))
	for _, cell := range cells {
		if text := strings.TrimSpace(cell.Text); len([]rune(text)) == 1 && filled(text) {
			parts = append(parts, text)
		} else {
			return "", false
		}
	}
	return strings.Join(parts, " "), true
}

// filingCountBlocks 用途 分别收集表一 14、15 及其同表连续的分级数量。
// 参数 doc 为含原始表格行列的备案表。
// 返回值 各自独立的数量块。
func filingCountBlocks(doc Document) []filingCountBlock {
	var blocks []filingCountBlock
	page := -1
	for _, line := range doc.Lines {
		row := line.FormRow
		if row == nil || row.Table != 1 || len(row.Cells) == 0 {
			continue
		}
		first := comparable(row.Cells[0].Text)
		current := filingLabeledCells(row.Cells, "14", labels[filingCurrentCount])
		total := filingLabeledCells(row.Cells, "15", labels[filingTotalCount])
		switch {
		case len(current) != 0:
			blocks = append(blocks, filingCountBlock{filingCurrentCount, "表一 14", 2, current})
			page = row.Page
		case len(total) != 0:
			blocks = append(blocks, filingCountBlock{filingTotalCount, "表一 15", 1, total})
			page = row.Page
		case page == row.Page && (first == "" || strings.HasSuffix(first, "定级对象数")):
			last := &blocks[len(blocks)-1]
			last.cells = append(last.cells[:len(last.cells):len(last.cells)], row.Cells...)
		default:
			page = -1
		}
	}
	return blocks
}

// filingBlockEvidence 用途 提供同一字段跨 Word 单元格的实际脱敏原文。
// 参数 doc 为来源备案表，cells 为单个字段的物理单元格。
// 返回值 指向字段标签并保留各填报值的证据。
func filingBlockEvidence(doc Document, cells []filingFormCell) Evidence {
	ref := filingCellEvidence(doc, cells[0])
	text := make([]string, 0, len(cells))
	for _, cell := range cells {
		if cell.Text != "" {
			text = append(text, cell.Text)
		}
	}
	ref.Quote = evidenceQuote(strings.Join(text, " "))
	return ref
}
