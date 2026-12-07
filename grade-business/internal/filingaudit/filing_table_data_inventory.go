package filingaudit

import (
	"regexp"
	"slices"
	"strings"
)

type filingDataInventory struct {
	entries  []value
	complete bool
	evidence []Evidence
}

type filingReportDataTotal struct {
	count int
	ref   Evidence
}

type filingReportDataSection struct {
	heading        Evidence
	totals         []filingReportDataTotal
	named          []value
	structured     []value
	structureRefs  []Evidence
	explicit       []value
	structureValid bool
	explicitTable  bool
	explicitValid  bool
}

var (
	filingDataCount = regexp.MustCompile(
		`^(?:(?:本次定级范围(?:内)?|本次定级对象|本定级对象|本系统)(?:实际)?(?:的|承载|处理)?\s*)?` +
			`(数据分类(?:的)?最小单元|数据类别|数据类型|数据)?\s*(?:一共|合计|共计|共有|共)\s*` +
			`([0-9０-９]+|[零〇一二两三四五六七八九十]{1,3})\s*(?:个|项|类)` +
			`(数据(?:分类(?:的)?)?最小单元|数据类别|数据类型|数据)?\s*` +
			`(?:(?:[，,：:]\s*)?(?:分别为|分别是|包括|即)\s*[:：]?\s*(.+))?$`)
	filingDataList = regexp.MustCompile(
		`^(?:(?:本次定级范围(?:内)?|本次定级对象|本定级对象|本系统)(?:的)?\s*)?` +
			`(?:(?:全部|所有|全量|完整)数据分类最小单元(?:清单|名录)?|数据分类最小单元(?:完整|全量)(?:清单|名录)|` +
			`数据分类最小单元(?:清单|名录)[（(](?:完整|全量)[）)])` +
			`(?:\s*[:：]\s*(.*))?$`)
	filingDataNameLabel = regexp.MustCompile(
		`^(?:[0０][1１][\s　、.．）):：]*)?数\s*据\s*名\s*称(?:$|[\s　:：]+(.*)$)`)
	filingDataOtherLabel = regexp.MustCompile(`(?:^|[\s　])(?:[0０][2-9２-９]|[1１][0-2０-２])[\s　、.．）):：]*` +
		`(?:拟定数据级别|数据类别|数据安全|个人信息|数据总量|月增长量|数据来源|单位间数据流转|与其他数据处理者|数据存储)`)
	filingDataJoinedNames = regexp.MustCompile(
		`(?:数据|记录|信息|日志)\s*(?:及|以及|与|和)\s*.+(?:数据|记录|信息|日志)$`)
	filingDataOpenScope = regexp.MustCompile(`历史|上次|其他(?:定级对象|系统)|主要|部分|至少|不少于|待补充|等(?:类|类型|数据)?$|…`)
)

// reportFilingDataInventory 用途 从本次报告的承载数据及业务信息章节独立识别数据分类单元。
// 参数 doc 为可定位到原件的定级报告材料。
// 返回值 可见名称下限、全量名录是否成立及实际取证位置。
func reportFilingDataInventory(doc Document) filingDataInventory {
	if doc.Kind != report {
		return filingDataInventory{}
	}
	sections := reportFilingDataSections(doc)
	var inventory filingDataInventory
	var closed [][]value
	for _, section := range sections {
		inventory.entries = appendFilingDataNames(inventory.entries, section.explicit...)
		inventory.entries = appendFilingDataNames(inventory.entries, section.structured...)
		inventory.entries = appendFilingDataNames(inventory.entries, section.named...)
		if len(section.explicit)+len(section.structured)+len(section.named)+len(section.totals) > 0 {
			inventory.evidence = append(inventory.evidence, section.heading)
		}
		for _, total := range section.totals {
			inventory.evidence = append(inventory.evidence, total.ref)
		}
		inventory.evidence = append(inventory.evidence, section.structureRefs...)
		closed = append(closed, closedFilingDataSets(section)...)
	}
	for _, item := range inventory.entries {
		if !slices.Contains(inventory.evidence, item.source) {
			inventory.evidence = append(inventory.evidence, item.source)
		}
	}
	inventory.complete = doc.UnreadableReason == "" && slices.ContainsFunc(closed, func(list []value) bool {
		return len(list) == len(inventory.entries)
	})
	for _, section := range sections {
		for _, total := range section.totals {
			inventory.complete = inventory.complete && total.count == len(inventory.entries)
		}
	}
	return inventory
}

// reportFilingDataSections 用途 只在实际 R04、R06 范围收集分类候选和独立声明。
// 参数 doc 为按原件顺序保存文字和表格坐标的报告。
// 返回值 按原件顺序分组的章节证据，例示另起范围时中止当前取证。
func reportFilingDataSections(doc Document) []filingReportDataSection {
	var sections []filingReportDataSection
	var current *filingReportDataSection
	var listHeading Evidence
	example := false
	for i := 0; i < len(doc.Lines); i++ {
		line := doc.Lines[i]
		if pos := line.Structure; pos != nil && pos.Table > 0 {
			end := i + 1
			for end < len(doc.Lines) && doc.Lines[end].Structure != nil &&
				doc.Lines[end].Structure.Table == pos.Table {
				end++
			}
			if current != nil && !example {
				current.addTable(doc, doc.Lines[i:end], listHeading)
			}
			i, example, listHeading = end-1, false, Evidence{}
			continue
		}
		raw := fieldText(line.Text)
		if next, body := reportDataHeading(raw); next != "" && line.Location != "" {
			sections = append(sections, filingReportDataSection{heading: filingLineEvidence(doc, line, raw)})
			current, raw, example, listHeading = &sections[len(sections)-1], body, false, Evidence{}
		} else if endsReportDataSection(raw) && !filingInventorySubheading(raw) {
			current, listHeading = nil, Evidence{}
		}
		if current != nil && raw != "" {
			example = nonActualProtectionText.MatchString(raw)
			listHeading = current.addLine(doc, line, raw)
		}
	}
	return sections
}

// filingInventorySubheading 用途 在真实报告小节内保留编号的数据清单标题。
// 参数 raw 为位于报告当前节的原件段落。
// 返回值 明确属于清单子节时为真。
func filingInventorySubheading(raw string) bool {
	name := headingPrefix.ReplaceAllString(raw, "")
	return filingDataList.MatchString(name) ||
		slices.Contains([]string{"数据分类分级清单", "数据分类分级表", "数据分类最小单元清单"}, comparable(name))
}

// addLine 用途 登记本小节显式清单、总数及实际具名分级。
// 参数 doc、line 为报告和原件段落，raw 为该段位于本小节的内容。
// 返回值 若该行明确限定紧随其后的全量分类表，返回实际标题出处。
func (section *filingReportDataSection) addLine(doc Document, line Line, raw string) Evidence {
	if line.Location == "" || line.Matrix != nil || nonActualProtectionText.MatchString(raw) ||
		filingDataOpenScope.MatchString(raw) {
		return Evidence{}
	}
	ref := filingLineEvidence(doc, line, line.Text)
	raw = strings.TrimRight(raw, "。；; ")
	if match := filingDataCount.FindStringSubmatch(raw); match != nil &&
		(match[1] != "" || match[3] != "") {
		if count, ok := topologyPrintedCount(comparable(match[2])); ok {
			if !slices.ContainsFunc(section.totals, func(item filingReportDataTotal) bool { return item.count == count }) {
				section.totals = append(section.totals, filingReportDataTotal{count, ref})
			}
			minimal := strings.Contains(match[1]+match[3], "最小单元")
			if count == 0 && minimal && match[4] == "" {
				section.explicitValid = true
			}
			section.addList(match[4], ref, minimal)
		}
		return Evidence{}
	}
	if match := filingDataList.FindStringSubmatch(headingPrefix.ReplaceAllString(raw, "")); match != nil {
		if match[1] == "" {
			return ref
		}
		section.addList(match[1], ref, true)
		return Evidence{}
	}
	for _, clause := range strings.FieldsFunc(raw, func(ch rune) bool {
		return strings.ContainsRune("，,；;。\n", ch)
	}) {
		if match := namedBusinessDataGrade.FindStringSubmatch(strings.TrimSpace(clause)); match != nil &&
			!nonCurrentBusinessDataGrade.MatchString(clause) && filingInventoryName(match[1]) &&
			!slices.Contains([]string{"个人信息", "业务数据", "非个人信息"}, comparable(match[1])) &&
			strings.Contains(ref.Quote, match[1]) {
			section.named = appendFilingDataNames(section.named, value{match[1], ref})
		}
	}
	return Evidence{}
}

// addList 用途 将明确的名称串拆成最小数据分类单元并校验可用性。
// 参数 body、ref 为实际名单和值出处，minimal 表示是否明确使用最小分类口径。
// 返回值 无，含开放结尾、空名或重复名的名单保留为已见下限。
func (section *filingReportDataSection) addList(body string, ref Evidence, minimal bool) {
	if body == "" {
		return
	}
	var names []value
	parts := strings.Split(strings.NewReplacer("、", "，", ",", "，", "；", "，", ";", "，").Replace(body), "，")
	for _, part := range parts {
		name := strings.Trim(strings.TrimSpace(part), "“”\"")
		if filingInventoryName(name) && strings.Contains(ref.Quote, name) {
			names = appendFilingDataNames(names, value{name, ref})
		}
	}
	section.explicit = appendFilingDataNames(section.explicit, names...)
	section.explicitValid = minimal && len(names) == len(parts) &&
		len(section.explicit) == len(names) && (len(section.totals) == 0 || section.totalsMatch(len(names)))
}

// totalsMatch 用途 核实同节可定位的独立声明是否只支持同一个总数。
// 参数 count 为已经识别的唯一数据分类单元数量。
// 返回值 声明总数唯一且与该数量一致时为真。
func (section filingReportDataSection) totalsMatch(count int) bool {
	return len(section.totals) == 1 && section.totals[0].count == count
}

// closedFilingDataSets 用途 筛选可以用于精确复算的清单。
// 参数 section 为同一个报告小节的已读范围。
// 返回值 具有明确全量口径或由同节独立总数封闭的候选分类单元集合。
func closedFilingDataSets(section filingReportDataSection) [][]value {
	var closed [][]value
	if section.explicitValid {
		closed = append(closed, section.explicit)
	}
	if section.structureValid && (section.explicitTable || section.totalsMatch(len(section.structured))) {
		closed = append(closed, section.structured)
	}
	return closed
}

// addTable 用途 从本小节的独立数据表读取真正的名称列和各物理行。
// 参数 doc、lines 为报告及单张 Word 表各段，listHeading 为明确的全量清单标题。
// 返回值 无，表头不清、合并续行或多值格不支持封闭名单。
func (section *filingReportDataSection) addTable(doc Document, lines []Line, listHeading Evidence) {
	headerRow := lines[0].Structure.Row
	column, header := filingReportDataColumn(doc, lines, headerRow, listHeading.Location != "")
	if column == 0 {
		return
	}
	firstTable := len(section.structureRefs) == 0
	if listHeading.Location != "" {
		section.structureRefs = append(section.structureRefs, listHeading)
	}
	section.structureRefs = append(section.structureRefs, header)
	names, valid := filingReportDataRows(doc, lines, headerRow, column)
	section.structured = appendFilingDataNames(section.structured, names...)
	section.structureValid, section.explicitTable = firstTable && valid, listHeading.Location != ""

}

// filingReportDataRows 用途 读取名称列并确认每个实际行恰有一个不同的名称。
// 参数 doc、lines 为报告原件及单张物理表，header、column 为表头行号及名称列号。
// 返回值 可验证的唯一名称；每行有且仅有一项时该物理表范围可信。
func filingReportDataRows(doc Document, lines []Line, header, column int) ([]value, bool) {
	var names []value
	row, expected, inRow := header, 0, 0
	valid := true
	for _, line := range lines {
		pos := line.Structure
		if pos.Row != row {
			valid = valid && (row == header || inRow == 1) && pos.Row == row+1
			row, expected, inRow = pos.Row, expected+1, 0
		}
		if row == header || pos.Column != column {
			continue
		}
		name := fieldText(line.Text)
		if line.Location == "" || pos.VerticalMerge != "" || len(line.WordImages) > 0 ||
			!filingInventoryName(name) {
			valid = false
			continue
		}
		inRow++
		names = appendFilingDataNames(names, value{name, filingLineEvidence(doc, line, name)})
	}
	return names, valid && inRow == 1 && len(names) == expected
}

// filingReportDataColumn 用途 识别分类表中可独立定位的名称列表头。
// 参数 doc、lines、row 为报告、单张 Word 表各段和表头行号，explicit 表示表题已有全量口径。
// 返回值 唯一的名称列及其原文，没有数据表结构时返回零值。
func filingReportDataColumn(doc Document, lines []Line, row int, explicit bool) (int, Evidence) {
	column := 0
	var heading Evidence
	var minimal, grade bool
	for _, line := range lines {
		pos := line.Structure
		if pos.Row != row {
			break
		}
		switch comparable(fieldText(line.Text)) {
		case "数据分类最小单元", "数据最小分类单元", "数据名称", "数据类别", "数据类型":
			if column != 0 {
				return 0, Evidence{}
			}
			column, heading = pos.Column, filingLineEvidence(doc, line, fieldText(line.Text))
			minimal = strings.Contains(line.Text, "最小")
		case "数据级别", "数据等级", "数据分级":
			grade = true
		}
	}
	if !minimal && !grade && !explicit {
		return 0, Evidence{}
	}
	return column, heading
}

// appendFilingDataNames 用途 以既有格式归一规则去重并保留首次可定位引文。
// 参数 names、items 为已有分类单元及从原件新识别的名称。
// 返回值 按首见顺序保存的唯一名称。
func appendFilingDataNames(names []value, items ...value) []value {
	for _, item := range items {
		key := comparable(item.text)
		if !slices.ContainsFunc(names, func(existing value) bool { return comparable(existing.text) == key }) {
			names = append(names, item)
		}
	}
	return names
}

// filingInventoryName 用途 确认原文可作单个数据名称比较。
// 参数 name 为报告或表六 01 的候选实填内容。
// 返回值 明确可读且无列表符号、通用栏名或开放范围时为真。
func filingInventoryName(name string) bool {
	key := comparable(name)
	return key != "" && branchActualValue(name) && !nonActualProtectionText.MatchString(name) &&
		!filingDataOpenScope.MatchString(name) && !strings.ContainsAny(name, "、，,；;：:/／\n�") &&
		!filingDataOtherLabel.MatchString(name) && !filingDataJoinedNames.MatchString(name) &&
		!slices.Contains([]string{"数据名称", "数据类型", "数据类别", "数据分类最小单元", "数据级别",
			"拟定数据级别", "一般数据", "重要数据", "核心数据", "是否涉及个人信息"}, key)
}

// filingTableSixData 用途 从单张物理表六的 01 栏核实唯一数据分类单元名称。
// 参数 doc 为备案原件，table 为已定位的一张表六及其行。
// 返回值 可直接比较的实填名称和真实引文，字段位置或分类边界不明时返回假。
func filingTableSixData(doc Document, table filingSubcheckRows) (value, bool) {
	if doc.Kind != form || table.table.number != 6 {
		return value{}, false
	}
	var result value
	found := false
	for _, row := range table.rows {
		for i, cell := range row.Cells {
			if !filingDataNameLabel.MatchString(fieldText(cell.Text)) {
				continue
			}
			if found {
				return value{}, false
			}
			found = true
			result = filingTableSixNameCell(doc, row.Cells[i:])
		}
	}
	return result, result.text != ""
}

// filingTableSixNameCell 用途 读取同格或紧邻实格中的表六 01 名称。
// 参数 doc、cells 为原件和从该栏标签开始的原行物理单元格，或旧版文字层的逻辑行。
// 返回值 唯一实填名称与所在段落，格不可读、值有歧义或无法定位时为空。
func filingTableSixNameCell(doc Document, cells []filingFormCell) value {
	field := branchCellInput(doc, cells[0], Evidence{})
	match := filingDataNameLabel.FindStringSubmatch(field.text)
	if !field.known || match == nil {
		return value{}
	}
	name := strings.TrimSpace(match[1])
	if name == "" && len(cells) > 1 {
		// 旧版逻辑行的栏名和值格由同一段落范围划定，没有 Word 行列坐标可核对。
		if !legacyFormAdjacentCells(doc, cells[0], cells[1]) {
			label, next := branchCellPosition(doc, cells[0]), branchCellPosition(doc, cells[1])
			if next == nil || next.Table != label.Table || next.Row != label.Row ||
				next.Column != label.Column+max(label.ColumnSpan, 1) {
				return value{}
			}
		}
		field = branchCellInput(doc, cells[1], Evidence{})
		name = field.text
	}
	if !field.known || !filingInventoryName(name) {
		return value{}
	}
	for _, ref := range field.evidence {
		if strings.Contains(ref.Quote, name) {
			return value{name, ref}
		}
	}
	return value{}
}
