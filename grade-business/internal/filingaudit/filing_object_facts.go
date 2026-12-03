package filingaudit

import (
	"fmt"
	"slices"
	"strings"
)

const (
	filingObjectField         = "object_number"
	filingCurrentCount        = "current_count"
	filingTotalCount          = "total_count"
	filingCountRelation       = "object_count_relation"
	objectNumberYearDigits    = 2
	objectNumberSerialDigits  = 4
	objectNumberLength        = objectNumberYearDigits + objectNumberSerialDigits
	legacyObjectNumberLength  = objectNumberLength - 1
	filingObjectSerialPending = "请核对表二 02 定级对象编号右侧的四位顺序号"
	filingObjectSerialRule    = "表二 02 按同一行从左到右读取编号格，核对年份前缀之后的四位顺序号，" +
		"从 0001 起并保留前导零。例如 260001 的前两位是备案年份的后两位，四位顺序号是 0001。" +
		"年份前缀用于定位顺序号，按编号栏的实填数字完成核对。分格时引用对应的实际数字格。" +
		"实填不足四位或不可读时注明该位置待核。不可根据顺序号推算数量。"
)

type filingCountBlock struct {
	key      string
	label    string
	minLevel int
	page     int
	cells    []filingFormCell
}

// filingObjectFields 用途 读取备案表中具有物理行列依据的编号与数量。
// 参数 doc 为单份备案表及段落所在的 Word 表格行。
// 返回值 有结构依据的字段，空编号栏保留键以阻止回退到相邻段落。
func filingObjectFields(doc Document) map[string][]value {
	fields := make(map[string][]value)
	for _, cells := range filingNumberRows(doc) {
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

// filingTableTwoNames 用途 取备案表表二 01 名称标签右侧的实填名称。
// 参数 doc 为带 Word 表格结构的备案表。
// 返回值 名称及原件位置，以及是否已找到真实的 01 栏。
func filingTableTwoNames(doc Document) (names []value, known bool) {
	for _, line := range doc.Lines {
		if row := line.FormRow; row != nil && row.Table == 2 {
			cells := filingLabeledCells(row.Cells, "01", labels["system"])
			known = known || len(cells) != 0
			if len(cells) >= 2 && filled(cells[1].Text) {
				names = append(names, value{cells[1].Text, filingCellEvidence(doc, cells[1])})
			}
		}
	}
	return names, known
}

// filingNumberRows 用途 收集表二 02 中编号标签和右侧实填格。
// 参数 doc 为已解析的备案表。
// 返回值 每个对象的独立编号行，保留空格的物理位置。
func filingNumberRows(doc Document) [][]filingFormCell {
	var rows [][]filingFormCell
	for _, line := range doc.Lines {
		if row := line.FormRow; row != nil && row.Table == 2 {
			if cells := filingLabeledCells(row.Cells, "02", labels["object"]); len(cells) != 0 {
				rows = append(rows, cells)
			}
		}
	}
	return rows
}

// evaluateFilingNumber 用途 核对编号的四位顺序号并引用实际数字格。
// 参数 out 为核验输出，doc 为单份备案表。
// 返回值 无，不能完整读取顺序号时将该栏列为待核。
func evaluateFilingNumber(out *evaluation, doc Document) {
	if rows := filingNumberRows(doc); len(rows) != 0 {
		for _, row := range rows {
			cells := row[1:]
			out.addEvidence(filingNumberEvidence(doc, cells)...)
			raw, _ := filingObjectCellValue(cells)
			inspectFilingNumber(out, raw)
		}
		return
	}
	items := collect([]Document{doc})[form]["object"]
	if len(items) == 0 {
		out.Manual = append(out.Manual, filingObjectSerialPending)
	}
	for _, item := range items {
		digits := objectNumberDigits(item.text)
		if digits != "" {
			out.addEvidence(item.source)
		}
		inspectFilingNumber(out, digits)
	}
}

// filingNumberEvidence 用途 取得实际顺序号格在原件中的定位。
// 参数 doc 为备案表，cells 为表二 02 标签后的编号格。
// 返回值 实填顺序号的出处，合为一格填写时指向该格。
func filingNumberEvidence(doc Document, cells []filingFormCell) []Evidence {
	var refs []Evidence
	position := 0
	for _, cell := range cells {
		end := position + max(1, len([]rune(strings.Join(strings.Fields(cell.Text), ""))))
		if len(cells) == 1 || end > objectNumberYearDigits && position < objectNumberLength {
			if ref := filingCellEvidence(doc, cell); ref.Location != "" && ref.Quote != "" {
				refs = append(refs, ref)
			}
		}
		position = end
	}
	return refs
}

// inspectFilingNumber 用途 核对已读取编号的四位顺序号并保留前导零。
// 参数 out 为核验输出，raw 为同一栏完整的实填原文。
// 返回值 无，按编号的实际可读情况写入对应结论。
func inspectFilingNumber(out *evaluation, raw string) {
	chars := []rune(strings.Join(strings.Fields(raw), ""))
	if len(chars) != objectNumberLength {
		message := filingObjectSerialPending
		if len(chars) == legacyObjectNumberLength && objectNumberDigits(raw) != "" {
			message = fmt.Sprintf("表二 02 定级对象编号实填为 %s，年份前缀后只读到三位，需核对四位顺序号", string(chars))
		}
		out.Manual = append(out.Manual, message)
		return
	}
	serial := objectNumberDigits(string(chars[objectNumberYearDigits:]))
	if serial == "" || serial == "0000" {
		out.Failed = append(out.Failed, "表二 02 定级对象编号的顺序号应为四位数字，从 0001 起")
		return
	}
	label := "表二 02 定级对象编号"
	if number := objectNumberValue(raw); number != "" {
		label += " " + number
	}
	out.Notes = append(out.Notes, fmt.Sprintf("%s 的四位顺序号为 %s", label, serial))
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
	if len(cells) > objectNumberLength {
		return "", false
	}
	parts := make([]string, 0, len(cells))
	size := 0
	for _, cell := range cells {
		text := strings.TrimSpace(cell.Text)
		if !filled(text) {
			return "", false
		}
		parts = append(parts, text)
		size += len([]rune(strings.Join(strings.Fields(text), "")))
	}
	if size != objectNumberLength && size != legacyObjectNumberLength {
		return "", false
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
			blocks = append(blocks, filingCountBlock{filingCurrentCount, "表一 14", 2, row.Page, current})
			page = row.Page
		case len(total) != 0:
			blocks = append(blocks, filingCountBlock{filingTotalCount, "表一 15", 1, row.Page, total})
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

// countBlocksOnPage 用途 取得同一物理表的数量栏，不跨表复用。
// 参数 blocks、page 为原件的全部数量栏及目标物理表编号。
// 返回值 按原件顺序保留的当前表数量栏。
func countBlocksOnPage(blocks []filingCountBlock, page int) []filingCountBlock {
	return slices.DeleteFunc(slices.Clone(blocks), func(block filingCountBlock) bool {
		return block.page != page
	})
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
