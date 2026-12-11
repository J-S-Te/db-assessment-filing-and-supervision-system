package filingaudit

import (
	"regexp"
	"slices"
	"strings"
)

const filingFormBranchPrefix = "filing_form_branch_"

var conditionalSelectedOption = regexp.MustCompile(`[☑☒✓✔√]\s*(?:[0-9０-９]{1,2}\s*)?[^☑☒✓✔√□☐]+`)
var serviceRegionCount = regexp.MustCompile(`[0-9０-９]+\s*(?:个|省|地市)`)
var conditionalQuantityBlank = regexp.MustCompile(`[_＿]{2,}`)
var filingBareQuantity = regexp.MustCompile(`^[0-9０-９]+(?:[.．][0-9０-９]+)?$`)
var filingGrowthQuantity = regexp.MustCompile(`(?i)[0-9０-９]+(?:[.．][0-9０-９]+)?[_＿\s]*(?:[kmgt]b|字节|万条|条)`)

type filingConditionField struct {
	key, title string
	labels     []string
}

type filingConditionCell struct {
	label filingFormCell
	value filingFormCell
}

// findFilingConditionCell 用途 用独立标签定位同一物理行内的实际值格。
// 参数 table、labels 为当前物理表和可识别的字段名称。
// 返回值 唯一的标签与值格；只定位到栏名或有多处候选时保留待核。
func findFilingConditionCell(table filingSubcheckRows, labels ...string) (cell filingConditionCell, found bool) {
	for _, row := range table.rows {
		for i, entry := range row.Cells {
			name := strings.TrimLeft(filingSelectionHeading(entry.Text), "0123456789")
			if !slices.Contains(labels, name) {
				continue
			}
			if found || i+1 >= len(row.Cells) {
				return filingConditionCell{}, false
			}
			cell, found = filingConditionCell{entry, row.Cells[i+1]}, true
		}
	}
	if found {
		return cell, true
	}
	// 旧版转档或合并单元格可能把多个标签和值放在同一格。
	return mergedFilingConditionCell(table, labels)
}

var mergedConditionLabels = []string{"源站ip地址范围", "源站ip范围", "域名", "源站域名", "主要协议端口",
	"主要协议及端口", "协议及端口", "主要协议／端口", "主要协议/端口", "网络性质", "地理服务范围", "是否分系统",
	"是否为分系统", "上级系统名称", "上级系统所属单位"}

// mergedFilingConditionCell 用途 从合并单元格按标签切出当前条件字段的实际值。
// 参数 table、labels 为表格和当前字段候选标签。
// 返回值 保留原单元格物理位置的合成值格；不把整格文字误当作单一字段。
func mergedFilingConditionCell(table filingSubcheckRows, labels []string) (filingConditionCell, bool) {
	for _, row := range table.rows {
		for _, entry := range row.Cells {
			raw, lower := entry.Text, strings.ToLower(entry.Text)
			for _, label := range labels {
				index := strings.Index(lower, strings.ToLower(label))
				if index < 0 {
					continue
				}
				tail := raw[index+len(label):]
				for _, boundary := range mergedConditionLabels {
					if next := strings.Index(strings.ToLower(tail), strings.ToLower(boundary)); next >= 0 {
						tail = tail[:next]
					}
				}
				value := entry
				value.Text = strings.Trim(tail, " ：:，,；;、\t\r\n")
				return filingConditionCell{entry, value}, true
			}
		}
	}
	return filingConditionCell{}, false
}

// filingSelectionHeading 用途 规范化表内栏名以识别原模板的多选说明。
// 参数 text 为实际物理单元格中的标签文字。
// 返回值 去除格式差异和末尾“可多选”的字段名。
func filingSelectionHeading(text string) string {
	return strings.TrimSuffix(comparable(text), "可多选")
}

// selectedFilingConditionOption 用途 从值格读取带实际勾选符号的一个选项。
// 参数 text、name 为值格文字和条件使用的明确选项。
// 返回值 可从值格原文定位的选项，部分匹配或未勾选时为空。
func selectedFilingConditionOption(text, name string) string {
	for _, option := range conditionalSelectedOption.FindAllString(text, -1) {
		value := strings.TrimLeft(comparable(option), "☑☒✓✔√0123456789")
		if strings.HasPrefix(value, name) {
			return strings.TrimSpace(option)
		}
	}
	return ""
}

// filingConditionCellReadable 用途 在判空前核实有可定位且没有图片替代正文的物理单元格。
// 参数 doc、cell 为实际备案表和已经识别的值格。
// 返回值 能够按该格本身判断实填时为真。
// filingGrowthTemplate 用途 识别表六 08 只有 GB/TB 占位而没有实际数字的模板文字。
// 参数 text 为月增长量值格原文。
// 返回值 没有数字且含 GB/TB 或下划线占位时为真。
func filingGrowthTemplate(text string) bool {
	if strings.ContainsAny(text, "0123456789０１２３４５６７８９") {
		return false
	}
	upper := strings.ToUpper(text)
	return strings.Contains(upper, "GB") || strings.Contains(upper, "TB") || strings.Contains(text, "_")
}

func filingConditionBlankReadable(doc Document, cell filingConditionCell, text string) bool {
	if filingConditionCellReadable(doc, cell.value) {
		return true
	}
	// 空值格没有独立正文行时，标签格存在即证明模板字段实际存在，空白应按缺项处理。
	return strings.Trim(text, " \t　_＿—-") == "" && filingConditionCellReadable(doc, cell.label)
}

func filingConditionCellReadable(doc Document, cell filingFormCell) bool {
	if cell.Line < 0 || cell.End > len(doc.Lines) || cell.Line >= cell.End ||
		filingCellEvidence(doc, cell).Location == "" {
		// 旧版文字层没有表格行列索引，但仍保留实际段落位置；该位置无图片替代时可判空白。
		if cell.Location == "" {
			return false
		}
		return !slices.ContainsFunc(doc.Lines, func(line Line) bool {
			return line.Location == cell.Location && len(line.WordImages) > 0
		})
	}
	return !slices.ContainsFunc(doc.Lines[cell.Line:cell.End], func(line Line) bool {
		return len(line.WordImages) > 0
	})
}

// filingConditionReceipt 用途 保留当前表触发条件与目标格的可核验依据。
// 参数 doc、table、rule、spec、cell 为原件、物理表、规则、字段定义和目标格，outcome 为检查结果。
// 返回值 可精确区分其他物理表和其他条件的回执。
func filingConditionReceipt(doc Document, table filingSubcheckRows, rule string,
	spec filingConditionField, cell filingConditionCell, outcome evaluation,
) AuditSubcheck {
	ref := filingCellEvidence(doc, cell.value)
	location := table.first
	if cell.label.Location != "" && ref.Location != "" {
		location = ref.Location
	}
	check := plannedFieldSubcheck(doc, rule, filingFormBranchPrefix+spec.key, spec.title, outcome)
	check.ScopeKey = fieldSubcheckScope(doc, table.first)
	check.target = doc.evidenceAt(location, "")
	if check.Status == "issue_found" {
		check.finding = reviewFinding{Kind: "defect", Field: check.Key, Place: location}
	}
	return check
}

// checkConditionalFilingPresence 用途 在分支实际启用时核对同表内目标格是否填写。
// 参数 doc、table、rule、spec、trigger 为原件、物理表、正式规则、目标字段与选中分支证据。
// 返回值 已填写、明确空白或待核的字段回执。
func checkConditionalFilingPresence(doc Document, table filingSubcheckRows, rule string,
	spec filingConditionField, trigger Evidence,
) AuditSubcheck {
	cell, found := findFilingConditionCell(table, spec.labels...)
	var outcome evaluation
	outcome.addEvidence(trigger)
	switch {
	case !found:
		outcome.Manual = append(outcome.Manual, "未唯一定位可核对的"+spec.title+"值格")
	case strings.Trim(cell.value.Text, " \t　_＿—-") == "" && filingConditionBlankReadable(doc, cell, cell.value.Text):
		outcome.addEvidence(filingCellEvidence(doc, cell.label))
		outcome.Failed = append(outcome.Failed, spec.title+"未填写")
	case !filingConditionCellReadable(doc, cell.value):
		outcome.Manual = append(outcome.Manual, "未唯一定位可核对的"+spec.title+"值格")
	case !filled(cell.value.Text):
		outcome.Manual = append(outcome.Manual, spec.title+"实填内容无法确认")
	default:
		outcome.addEvidence(filingCellEvidence(doc, cell.value))
		outcome.Notes = append(outcome.Notes, spec.title+"已填写")
	}
	return filingConditionReceipt(doc, table, rule, spec, cell, outcome)
}

// planNetworkFilingConditions 用途 核对表二部署范围、实际网络选型与分系统条件。
// 参数 doc、table 为原件和当前一张表二。
// 返回值 当前表已证实的部署范围矛盾及触发的分支核验。
func planNetworkFilingConditions(doc Document, table filingSubcheckRows) []AuditSubcheck {
	checks := planFilingServiceQuantities(doc, table)
	if conflict, found := filingNetworkScopeConflict(doc, table); found {
		checks = append(checks, conflict)
	}
	if cell, found := findFilingConditionCell(table, "网络性质"); found &&
		selectedFilingConditionOption(cell.value.Text, "互联网") != "" {
		ref := filingCellEvidence(doc, cell.value)
		for _, spec := range []filingConditionField{
			{"internet_source_ip", "表二互联网源站 IP 范围", []string{"源站ip地址范围", "源站ip范围"}},
			{"internet_domain", "表二互联网域名", []string{"域名", "源站域名"}},
			{"internet_protocol_port", "表二互联网主要协议和端口", []string{"主要协议端口", "主要协议/端口", "主要协议／端口", "主要协议、端口", "协议及端口", "主要协议及端口"}},
		} {
			checks = append(checks, checkConditionalFilingPresence(doc, table, "assets", spec, ref))
		}
	}
	if cell, found := findFilingConditionCell(table, "是否分系统", "是否为分系统"); found &&
		technologyChoice(cell.value.Text) == "yes" {
		ref := filingCellEvidence(doc, cell.value)
		checks = append(checks, checkConditionalFilingPresence(doc, table, SystemInformationRuleID,
			filingConditionField{"parent_system", "表二上级系统名称", []string{"上级系统名称"}}, ref))
		checks = append(checks, checkConditionalFilingPresence(doc, table, UnitInformationRuleID,
			filingConditionField{"parent_unit", "表二上级系统所属单位", []string{"上级系统所属单位", "上级系统所属单位名称"}}, ref))
	}
	return checks
}

// planFilingServiceQuantities 用途 分别核对表二地理服务范围中实际选中的跨区数量。
// 参数 doc、table 为备案表和当前一张表二。
// 返回值 跨省和跨地市的独立回执，无法确认数量格时保持待核。
func planFilingServiceQuantities(doc Document, table filingSubcheckRows) []AuditSubcheck {
	cell, found := findFilingConditionCell(table, "地理服务范围", "服务范围")
	if !found {
		return nil
	}
	var checks []AuditSubcheck
	for _, item := range []struct{ key, option string }{{"cross_province_quantity", "跨省"}, {"cross_city_quantity", "跨地市"}} {
		option := selectedFilingConditionOption(cell.value.Text, item.option)
		if option == "" {
			continue
		}
		spec := filingConditionField{key: item.key, title: "表二" + item.option + "数量"}
		var outcome evaluation
		outcome.addEvidence(filingCellEvidence(doc, cell.value))
		switch {
		case serviceRegionCount.MatchString(option):
			outcome.Notes = append(outcome.Notes, spec.title+"已填写")
		case filingConditionCellReadable(doc, cell.value) && conditionalQuantityBlank.MatchString(option):
			outcome.Failed = append(outcome.Failed, spec.title+"未填写")
		default:
			outcome.Manual = append(outcome.Manual, "请核对"+spec.title+"的实填值")
		}
		checks = append(checks, filingConditionReceipt(doc, table, "business_description", spec, cell, outcome))
	}
	return checks
}

// planDataFilingConditions 用途 核对一张表六内个人信息、规模和数据来源的确定性条件。
// 参数 doc、table 为备案表原件与当前数据分类单元。
// 返回值 各项分别独立定位的回执。
func planDataFilingConditions(doc Document, table filingSubcheckRows) []AuditSubcheck {
	checks := planFilingPersonalConditions(doc, table)
	if cell, found := findFilingConditionCell(table, "月增长量", "数据月增长量"); found {
		checks = append(checks, filingMonthlyGrowthReceipt(doc, table, cell))
	}
	if cell, found := findFilingConditionCell(table, "数据来源"); found {
		option := selectedFilingConditionOption(cell.value.Text, "其他")
		if option != "" {
			var outcome evaluation
			outcome.addEvidence(filingCellEvidence(doc, cell.value))
			if suffix := strings.Trim(strings.SplitN(option, "其他", 2)[1], " \t　（）():：_＿—-"); filled(suffix) {
				outcome.Notes = append(outcome.Notes, "表六其他数据来源已填写说明")
			} else if filingConditionCellReadable(doc, cell.value) {
				outcome.Failed = append(outcome.Failed, "表六选中其他数据来源但未填写说明")
			} else {
				outcome.Manual = append(outcome.Manual, "请核对表六其他数据来源的说明")
			}
			checks = append(checks, filingConditionReceipt(doc, table, carriedDataRuleID,
				filingConditionField{key: "other_data_source", title: "表六其他数据来源说明"}, cell, outcome))
		}
	}
	return checks
}

// filingMonthlyGrowthReceipt 用途 核对表六 08 月增长量是否带明确数字及计量单位。
// 参数 doc、table、cell 为原件、当前表和月增长量值格。
// 返回值 对明确实填或可证实缺项的单项回执。
func filingMonthlyGrowthReceipt(doc Document, table filingSubcheckRows, cell filingConditionCell) AuditSubcheck {
	spec := filingConditionField{key: "monthly_growth", title: "表六 08 月增长量及单位"}
	var outcome evaluation
	outcome.addEvidence(filingCellEvidence(doc, cell.label), filingCellEvidence(doc, cell.value))
	text := strings.TrimSpace(cell.value.Text)
	switch {
	case filingQuantityFilled(text, filingGrowthQuantity):
		outcome.Notes = append(outcome.Notes, spec.title+"已填写")
	case filingConditionBlankReadable(doc, cell, text) &&
		(strings.Trim(text, " \t　_＿—-") == "" || filingBareQuantity.MatchString(text) || filingGrowthTemplate(text)):
		outcome.Failed = append(outcome.Failed, spec.title+"未完整填写")
	default:
		outcome.Manual = append(outcome.Manual, "请核对表六 08 月增长量的实际数值和单位")
	}
	return filingConditionReceipt(doc, table, carriedDataRuleID, spec, cell, outcome)
}

// filingPersonalInfoField 是表六 06 个人信息涉及情况的稳定字段标识。
const filingPersonalInfoField = "filing_personal_info"

// filingPersonalInfoSelection 用途 读取备案表表六 06 实际勾选的个人信息类别。
// 参数 doc 为备案表，table 为表六的表号。
// 返回值 各物理表中已勾选项的原文及位置；没有勾选或未定位到该栏时为空。
func filingPersonalInfoSelection(doc Document, table int) []value {
	var selection []value
	for _, group := range filingSubcheckTables(doc, table) {
		cell, found := findFilingConditionCell(group, "个人信息涉及情况")
		if !found || cell.value.Line < 0 || cell.value.End > len(doc.Lines) || cell.value.Line >= cell.value.End {
			continue
		}
		for _, line := range doc.Lines[cell.value.Line:cell.value.End] {
			text := fieldText(line.Text)
			for _, mark := range selectedPersonalData.FindAllString(text, -1) {
				selection = append(selection, value{text: mark, source: filingLineEvidence(doc, line, mark)})
			}
			if mark := selectedFilingConditionOption(text, "不涉及"); mark != "" {
				selection = append(selection, value{text: mark, source: filingLineEvidence(doc, line, mark)})
			}
		}
	}
	return selection
}

// planFilingPersonalConditions 用途 在同一张表六核对个人信息勾选冲突和万条实填。
// 参数 doc、table 为实际备案表和当前数据分类单元。
// 返回值 勾选与数量的独立回执，不从容量单位推导记录数。
func planFilingPersonalConditions(doc Document, table filingSubcheckRows) []AuditSubcheck {
	cell, found := findFilingConditionCell(table, "个人信息涉及情况")
	if !found {
		return nil
	}
	personal := selectedPersonalData.MatchString(cell.value.Text)
	noPersonal := selectedFilingConditionOption(cell.value.Text, "不涉及") != ""
	if !personal && !noPersonal {
		return nil
	}
	ref := filingCellEvidence(doc, cell.value)
	outcome := evaluation{Evidence: []Evidence{ref}, Notes: []string{"表六个人信息涉及时的实际勾选已核对"}}
	if personal && noPersonal {
		outcome.Failed = []string{"备案表表六同时勾选不涉及和具体个人信息类别"}
	}
	checks := []AuditSubcheck{filingConditionReceipt(doc, table, carriedDataRuleID,
		filingConditionField{key: "personal_selection", title: "表六个人信息勾选"}, cell, outcome)}
	if !personal {
		return checks
	}
	return append(checks, filingPersonalCountReceipt(doc, table, ref))
}

// filingPersonalCountReceipt 用途 只在实际勾选个人信息后核对同一表六的万条栏。
// 参数 doc、table、trigger 为当前备案原件、物理表及实际勾选证据。
// 返回值 万条栏已填写、明确空白或证据不足的回执。
func filingPersonalCountReceipt(doc Document, table filingSubcheckRows, trigger Evidence) AuditSubcheck {
	spec := filingConditionField{key: "personal_count", title: "表六个人信息万条"}
	cell, found := findFilingConditionCell(table, "数据总量", "数据总量万条")
	var outcome evaluation
	outcome.addEvidence(trigger)
	if found {
		outcome.addEvidence(filingCellEvidence(doc, cell.value))
	}
	switch {
	case found && filingQuantityFilled(cell.value.Text, personalCountValue):
		outcome.Notes = append(outcome.Notes, spec.title+"栏已填写")
	case found && filingConditionBlankReadable(doc, cell, cell.value.Text) && personalCountBlank.MatchString(cell.value.Text):
		outcome.Failed = append(outcome.Failed, "备案表表六勾选了涉及个人信息，数据总量的个人信息万条栏空白")
	default:
		outcome.Manual = append(outcome.Manual, "请核对同一表六的个人信息万条实填栏")
	}
	return filingConditionReceipt(doc, table, carriedDataRuleID, spec, cell, outcome)
}
