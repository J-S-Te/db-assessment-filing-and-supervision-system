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
	objectNumberSerialDigits  = 3
	objectNumberLength        = objectNumberYearDigits + objectNumberSerialDigits
	legacyObjectNumberLength  = objectNumberLength + 1
	firstObjectSerial         = "001"
	zeroObjectSerial          = "000"
	filingObjectSerialPending = "请核对表二 02 完整的五位定级对象编号（两位年份加三位顺序号）"
	filingObjectSerialRule    = "表二 02 定级对象编号总长五位数字。前两位是备案年份的后两位，" +
		"后三位是顺序号，从 " + firstObjectSerial + " 起并保留前导零。例如同一行分格 2 6 0 0 1 读作 26001，" +
		"三位顺序号是 001，顺序号证据指向对应的三个实填数字格。有空白数字格或原文不可读时按实际位置待核。" +
		"已完整读取且多于五位时，注明实际编号及位数错误。不可根据顺序号推算数量。"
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
			cells := filingTableTwoField(row.Cells, "01", filingTableTwoNameLabels)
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
			if cells := filingTableTwoField(row.Cells, "02", labels["object"]); len(cells) != 0 {
				rows = append(rows, cells)
			}
		}
	}
	return rows
}

var filingTableTwoNameLabels = append(slices.Clone(labels["system"]), "定级对象")

// filingTableTwoField 用途 定位表二同一行内并排填写的对象名称或编号。
// 参数 cells 为当前物理行，ordinal、names 为目标栏号和等价标签。
// 返回值 从字段标签到相邻字段之前的单元格，同一行找不到标签时为空。
func filingTableTwoField(cells []filingFormCell, ordinal string, names []string) []filingFormCell {
	labelOptions := strings.Join(names, "|")
	for i := range cells {
		if matched := filingLabeledCells(cells[i:], ordinal, names); len(matched) != 0 {
			return filingTableTwoFieldCells(matched)
		}
		if matched, inline, text := branchLabel(cells[i].Text, labelOptions); matched && inline {
			actual := cells[i]
			actual.Text = text
			return []filingFormCell{cells[i], actual}
		}
	}
	return nil
}

// filingTableTwoFieldCells 用途 保持表二并排字段间的物理边界。
// 参数 cells 为从当前字段标签起算的同行单元格。
// 返回值 当前字段的标签和值格，空值保留标签。
func filingTableTwoFieldCells(cells []filingFormCell) []filingFormCell {
	nextLabels := strings.Join(filingTableTwoNameLabels, "|") + "|" + strings.Join(labels["object"], "|")
	for i := 1; i < len(cells); i++ {
		if matched, _, _ := branchLabel(cells[i].Text, nextLabels); matched {
			if i > 1 && (comparable(cells[i-1].Text) == "01" || comparable(cells[i-1].Text) == "02") {
				return cells[:i-1]
			}
			return cells[:i]
		}
	}
	return cells
}

// evaluateFilingNumber 用途 核对五位定级对象编号并引用实际数字格。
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

// filingNumberEvidence 用途 取得顺序号或存在格式问题的编号格在原件中的定位。
// 参数 doc 为备案表，cells 为表二 02 标签后的编号格。
// 返回值 实填数字的出处，确认格式错误时包含可读的全部编号格。
func filingNumberEvidence(doc Document, cells []filingFormCell) []Evidence {
	var refs []Evidence
	raw, _ := filingObjectCellValue(cells)
	characters := len([]rune(strings.Join(strings.Fields(raw), "")))
	digits := objectNumberDigits(raw)
	allCells := len(cells) == 1 || len(digits) > objectNumberLength ||
		characters == objectNumberLength && digits == ""
	position := 0
	for _, cell := range cells {
		end := position + max(1, len([]rune(strings.Join(strings.Fields(cell.Text), ""))))
		if allCells || end > objectNumberYearDigits && position < objectNumberLength {
			if ref := filingCellEvidence(doc, cell); ref.Location != "" && ref.Quote != "" {
				refs = append(refs, ref)
			}
		}
		position = end
	}
	return refs
}

// inspectFilingNumber 用途 核对两位年份和三位顺序号的实际格式并保留前导零。
// 参数 out 为核验输出，raw 为同一栏完整的实填原文。
// 返回值 无，按编号的实际可读情况写入对应结论。
func inspectFilingNumber(out *evaluation, raw string) {
	digits := objectNumberDigits(raw)
	if len(digits) > objectNumberLength {
		out.Failed = append(out.Failed, fmt.Sprintf(
			"表二 02 定级对象编号实填为 %s，长度为 %d 位，应为五位数字（两位年份加三位顺序号）",
			digits, len(digits)))
		return
	}
	if len(digits) != objectNumberLength {
		if len([]rune(strings.Join(strings.Fields(raw), ""))) == objectNumberLength {
			out.Failed = append(out.Failed, "表二 02 定级对象编号应填写五位数字（两位年份加三位顺序号）")
		} else {
			out.Manual = append(out.Manual, filingObjectSerialPending)
		}
		return
	}
	serial := digits[objectNumberYearDigits:]
	if serial == zeroObjectSerial {
		out.Failed = append(out.Failed, "表二 02 定级对象编号的三位顺序号应从 "+firstObjectSerial+" 起")
		return
	}
	out.Notes = append(out.Notes, fmt.Sprintf("表二 02 定级对象编号 %s 的三位顺序号为 %s", digits, serial))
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
	if len(cells) == 0 {
		return "", false
	}
	parts := make([]string, 0, len(cells))
	for _, cell := range cells {
		text := strings.TrimSpace(cell.Text)
		if !filled(text) {
			return "", false
		}
		parts = append(parts, text)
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
