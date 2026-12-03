package filingaudit

import (
	"regexp"
	"slices"
	"strings"
)

const (
	filingServiceScopeField        = "filing_service_scope"
	filingInterconnectionField     = "filing_interconnection"
	filingInternalFlowField        = "filing_internal_data_flow"
	filingExternalInteractionField = "filing_external_data_interaction"
	filingServiceFields            = "filing_service_fields"
	filingDataExchangeFields       = "filing_data_exchange"
	filingDataDepartmentField      = "filing_data_department"
	filingDataOfficerField         = "filing_data_officer"
	filingDataResponsibilityField  = "filing_data_responsibility"
)

const filingServiceSelectionRule = "表二 05 的地理服务范围和服务对象分别读取各自单元格的实际勾选；07 网络互联也按选中项及名称核对。栏名、未选项和被截断的摘录均不能证明漏填。"
const filingDataExchangeRule = "表六第 10 项「单位间数据流转情况」核对本单位内部部门、机构或系统的数据来源和流出，不要求填外部单位。第 11 项「与其他数据处理者的交互情况」只核对本单位以外的主体，分别读对外提供、委托处理、共同处理或实际勾选的无交互。两个字段独立，内部有流转与外部无交互可以同时成立。只据明确记载的单位归属、数据和关系判断，不能用联网、云部署或系统名称推断外部交互。"
const filingDataResponsibilityRule = "数据管理责任依据同一数据分类单元的表六 04 数据安全责任部门和 05 数据安全负责人两栏实填值。两栏已填写即记录相应部门与人员，报告未重复写明时不要求单独补填数据管理责任单位或部门。同口径实际记载不同时再比对；缺一栏时只提示核对对应栏。"

var dataFlowSlot = regexp.MustCompile(`数据(?:来源|流出)单位\s*[0-9０-９]*`)
var markedFilingOption = regexp.MustCompile(`[☑☒✓✔√]\s*[0-9０-９]{1,2}\s*[^☑☒✓✔√□☐]+`)
var filingDetailLabels = []struct {
	field, name string
	table       int
	labels      []string
}{
	{filingServiceScopeField, "表二 05 服务范围", 2, []string{"服务范围", "地理服务范围"}},
	{filingServiceAudienceField, "表二 05 服务对象", 2, []string{"服务对象"}},
	{filingInterconnectionField, "表二 07 网络互联情况", 2, []string{"07网络互联情况", "网络互联情况"}},
	{filingInternalFlowField, "表六 10 本单位内部数据流转", 6, []string{"10单位间数据流转情况", "单位间数据流转情况", "10单位间数据流转", "单位间数据流转"}},
	{filingExternalInteractionField, "表六 11 与外部数据处理者交互", 6, []string{"11与其他数据处理者的交互情况", "与其他数据处理者的交互情况", "11与其他数据处理者交互情况", "与其他数据处理者交互情况"}},
	{filingDataDepartmentField, "表六 04 数据安全责任部门", 6, []string{"04数据安全责任部门", "数据安全责任部门"}},
	{filingDataOfficerField, "表六 05 数据安全负责人", 6, []string{"05数据安全负责人", "数据安全负责人"}},
}

// filingDetailFacts 用途 读取服务、互联和数据流转字段中已填内容及明确勾选。
// 参数 doc 为含原始物理行列的备案表。
// 返回值 按表内字段分组的实填值和原件定位。
func filingDetailFacts(doc Document) map[string][]value {
	var rows []*filingFormRow
	if doc.Kind == form {
		for _, line := range doc.Lines {
			if row := line.FormRow; row != nil && len(row.Cells) != 0 {
				rows = append(rows, row)
			}
		}
	}
	return filingDetailFactsFromRows(doc, rows)
}

// filingDetailFactsFromRows 用途 从指定物理表格行提取实填值，引用仍使用完整原件定位。
// 参数 doc 为原件，rows 为按原件顺序选择的非空表格行。
// 返回值 当前行范围内的实填值及其证据。
func filingDetailFactsFromRows(doc Document, rows []*filingFormRow) map[string][]value {
	facts := make(map[string][]value)
	var internalCells []filingFormCell
	lastPage := -1
	for _, row := range rows {
		field, cells := filingDetailRow(row)
		if field == filingInternalFlowField {
			addInternalFlowFacts(facts, doc, internalCells)
			internalCells, lastPage = slices.Clone(cells), row.Page
			continue
		}
		if lastPage == row.Page && field == "" && comparable(row.Cells[0].Text) == "" {
			internalCells = append(internalCells, row.Cells...)
			continue
		}
		addInternalFlowFacts(facts, doc, internalCells)
		internalCells, lastPage = nil, -1
		switch field {
		case filingDataDepartmentField, filingDataOfficerField:
			addDataResponsibilityFields(facts, doc, row)
		case filingServiceScopeField, filingServiceAudienceField, filingInterconnectionField, filingExternalInteractionField:
			addMarkedFilingFacts(facts, doc, field, cells)
		}
	}
	addInternalFlowFacts(facts, doc, internalCells)
	return facts
}

// addDataResponsibilityFields 用途 同时读取表六 04 和 05 各自紧邻的实填单元格。
// 参数 facts、doc、row 为核对结果、备案表及可能含双栏的原件行。
// 返回值 无。
func addDataResponsibilityFields(facts map[string][]value, doc Document, row *filingFormRow) {
	for index, cell := range row.Cells[:len(row.Cells)-1] {
		label := comparable(cell.Text)
		for _, spec := range filingDetailLabels[len(filingDetailLabels)-2:] {
			if !slices.Contains(spec.labels, label) {
				continue
			}
			content := row.Cells[index+1]
			if !filled(content.Text) || containsOne(comparable(content.Text), []string{"数据安全责任部门", "数据安全负责人"}) {
				continue
			}
			ref := filingCellEvidence(doc, content)
			ref.Quote = evidenceQuote(cell.Text + " " + content.Text)
			facts[spec.field] = append(facts[spec.field], value{text: content.Text, source: ref})
		}
	}
}

// filingDetailRow 用途 将同一表格行的字段标签对应到右侧内容单元格。
// 参数 row 为来自备案 Word 原件的实际行。
// 返回值 字段标识以及从该标签开始的单元格。
func filingDetailRow(row *filingFormRow) (string, []filingFormCell) {
	for position, cell := range row.Cells[:len(row.Cells)-1] {
		label := comparable(cell.Text)
		for _, spec := range filingDetailLabels {
			if row.Table == spec.table && slices.Contains(spec.labels, label) {
				return spec.field, row.Cells[position:]
			}
		}
	}
	return "", nil
}

// addMarkedFilingFacts 用途 保留实际选中的选项及其所在的 Word 字段原文。
// 参数 facts、doc 为核验结果和备案表，field、cells 为字段及其原始物理格。
// 返回值 无，看到模板选项但未确认勾选时无需填入事实。
func addMarkedFilingFacts(facts map[string][]value, doc Document, field string, cells []filingFormCell) {
	for _, cell := range cells[1:] {
		for _, raw := range markedFilingOption.FindAllString(cell.Text, -1) {
			selected := strings.Trim(strings.TrimSpace(raw), " _＿")
			ref := filingDetailEvidence(doc, cell, raw)
			ref.Quote = evidenceQuote(cells[0].Text + " " + strings.TrimSpace(raw))
			facts[field] = append(facts[field], value{text: strings.TrimSpace(selected), source: ref})
		}
	}
}

// addInternalFlowFacts 用途 保留已填写的本单位数据来源和流出方向。
// 参数 facts、doc 为核验结果和备案表，cells 为表六 10 的起始及续行格。
// 返回值 无，空白占位和模板提示不作为数据流向。
func addInternalFlowFacts(facts map[string][]value, doc Document, cells []filingFormCell) {
	if len(cells) < 2 {
		return
	}
	for _, cell := range cells[1:] {
		positions := dataFlowSlot.FindAllStringIndex(cell.Text, -1)
		for i, position := range positions {
			end := len(cell.Text)
			if i+1 < len(positions) {
				end = positions[i+1][0]
			}
			raw := strings.TrimSpace(cell.Text[position[0]:end])
			party := strings.TrimSpace(cell.Text[position[1]:end])
			if at := strings.Index(party, "可根据实际情况添加"); at >= 0 {
				party = strings.TrimRight(party[:at], "（(")
			}
			party = strings.Trim(party, " _＿:：")
			if !filled(party) {
				continue
			}
			ref := filingDetailEvidence(doc, cell, raw)
			ref.Quote = evidenceQuote(raw)
			direction := "数据流出单位"
			if strings.Contains(raw, "来源") {
				direction = "数据来源单位"
			}
			facts[filingInternalFlowField] = append(facts[filingInternalFlowField],
				value{text: direction + " " + party, source: ref})
		}
	}
}

// filingDetailEvidence 用途 优先把实填内容定位到其实际所在的段落。
// 参数 doc、cell、quote 为原件、合并后的 Word 单元格和待定位的原文。
// 返回值 实际段落的指针，内容跨段时回落到单元格首段。
func filingDetailEvidence(doc Document, cell filingFormCell, quote string) Evidence {
	ref := filingCellEvidence(doc, cell)
	quote = evidenceQuote(quote)
	if start := cell.Line; start >= 0 && start < cell.End && cell.End <= len(doc.Lines) &&
		doc.Lines[start].Location == ref.Location {
		for _, line := range doc.Lines[start:cell.End] {
			if strings.Contains(evidenceQuote(line.Text), quote) {
				ref.Location = line.Location
				break
			}
		}
	}
	return ref
}
