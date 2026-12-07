package filingaudit

import (
	"slices"
	"strings"
)

// filingDetailReviewFields 用途 找出模型称未读到实填内容的具体表内字段。
// 参数 rule、line 为规则和原始单条判断。
// 返回值 可用物理单元格核实的字段，正常跨材料问题返回空。
func filingDetailReviewFields(rule, line string) []string {
	text := comparable(line)
	if !containsOne(text, []string{"未见", "未找到", "未显示", "仅见", "缺填", "未填", "未提供",
		"不明确", "未明确", "缺少", "缺失", "漏填", "补填", "补充", "未读到", "未填写"}) {
		return nil
	}
	var fields []string
	switch rule {
	case "business_description":
		if referencesFilingServiceBoxes(text) {
			if strings.Contains(text, "服务范围") {
				fields = append(fields, filingServiceScopeField)
			}
			if strings.Contains(text, "服务对象") {
				fields = append(fields, filingServiceAudienceField)
			}
		}
		if containsOne(text, []string{"互联情况", "网络互联", "对应互联"}) {
			fields = append(fields, filingInterconnectionField)
		}
	case "carried_data":
		if containsOne(text, []string{"单位间数据流转", "本单位内部数据流转", "表六10"}) {
			fields = append(fields, filingInternalFlowField)
		}
		if containsOne(text, []string{"其他数据处理者", "外部数据处理者", "外部单位栏", "表六11"}) {
			fields = append(fields, filingExternalInteractionField)
		}
		if containsOne(text, []string{"数据管理责任", "数据安全责任部门", "数据安全负责人", "表六04", "表六05"}) {
			fields = append(fields, filingDataDepartmentField, filingDataOfficerField)
		}
		if containsOne(text, []string{"个人信息涉及", "个人信息勾选", "表六06"}) {
			fields = append(fields, filingPersonalInfoField)
		}
	}
	return fields
}

// filingDetailReviewGroup 用途 在旧式说明中将复合缺项定位到被核验的字段。
// 参数 fields 为该说明提到的具体字段。
// 返回值 可用于替换原说明的单栏或复合字段标识。
func filingDetailReviewGroup(fields []string) string {
	if len(fields) == 1 {
		return fields[0]
	}
	if len(fields) > 1 {
		switch fields[0] {
		case filingDataDepartmentField, filingDataOfficerField:
			return filingDataResponsibilityField
		case filingInternalFlowField, filingExternalInteractionField:
			return filingDataExchangeFields
		default:
			return filingServiceFields
		}
	}
	return ""
}

// verifyFilingDetailFact 用途 用同份备案表实际勾选、姓名或部门纠正模型的缺项判断。
// 参数 rule、finding、index 为规则、单条判断及本轮实际来源。
// 返回值 原件校正后的结论及是否适用实填核对。
func verifyFilingDetailFact(rule string, finding reviewFinding, index map[string]preparedSource) (reviewFinding, bool) {
	fields := filingDetailReviewFields(rule, finding.Text)
	if rule == "business_description" && isFilingServicePresenceField(finding.Field) {
		fields = []string{finding.Field}
	}
	if len(fields) == 0 {
		return finding, false
	}
	doc, ok := filingDetailDocument(index, finding.Evidence)
	if !ok {
		return finding, false
	}
	table := 2
	if rule == "carried_data" {
		table = 6
	}
	doc, ok = filingDetailPage(doc, table, finding.Evidence)
	if !ok {
		return finding, false
	}
	facts := filingDetailFacts(doc)
	var notes, missing []string
	var outcome evaluation
	if slices.Contains(fields, filingPersonalInfoField) {
		for _, item := range filingPersonalInfoSelection(doc, table) {
			outcome.addEvidence(item.source)
			notes = append(notes, "表六 06 个人信息涉及情况实填为「"+item.text+"」")
		}
	}
	for _, spec := range filingDetailLabels {
		if !slices.Contains(fields, spec.field) {
			continue
		}
		if isFilingServicePresenceField(spec.field) {
			presence := filingServicePresenceOutcome(doc, nil, spec.field)
			outcome.Notes = append(outcome.Notes, presence.Notes...)
			outcome.Manual = append(outcome.Manual, presence.Manual...)
			outcome.Failed = append(outcome.Failed, presence.Failed...)
			outcome.addEvidence(presence.Evidence...)
			continue
		}
		actual := outcome.read(facts[spec.field], strings.TrimSpace)
		if len(actual) == 0 {
			missing = append(missing, spec.name)
			continue
		}
		notes = append(notes, spec.name+"实填为「"+strings.Join(actual, "、")+"」")
	}
	if len(notes) == 0 && len(outcome.Notes) == 0 && len(outcome.Manual) == 0 && len(outcome.Failed) == 0 {
		return finding, false
	}
	finding.Field, finding.Source = filingDetailReviewGroup(fields), "local_rules"
	finding.Kind, finding.Evidence = "checked", outcome.Evidence
	notes = append(notes, outcome.Notes...)
	if len(missing) > 0 {
		outcome.Manual = append(outcome.Manual, "请核对"+strings.Join(missing, "、")+"的实填原文")
	}
	switch {
	case len(outcome.Failed) > 0:
		finding.Kind = "defect"
	case len(outcome.Manual) > 0:
		finding.Kind = "pending"
	}
	notes = append(notes, outcome.Failed...)
	notes = append(notes, outcome.Manual...)
	finding.Text = strings.Join(notes, "。") + "。"
	return finding, true
}

// filingDetailPage 用途 按同一个物理表限制字段核对，避免将另一对象或数据分类的实填写入结论。
// 参数 doc、table、refs 为备案表、相应表号及本条已经核验的引用。
// 返回值 唯一可对应的表格行，以及是否可确定具体表。
func filingDetailPage(doc Document, table int, refs []Evidence) (Document, bool) {
	pages, cited := make(map[int]bool), make(map[int]bool)
	for _, line := range doc.Lines {
		row := line.FormRow
		if row == nil || row.Table != table {
			continue
		}
		pages[row.Page] = true
		for _, cell := range row.Cells {
			if slices.ContainsFunc(refs, func(ref Evidence) bool {
				return ref.materialKey() == doc.materialKey() &&
					ref.Location != "" && ref.Location == cell.Location
			}) {
				cited[row.Page] = true
			}
		}
	}
	if len(pages) <= 1 {
		return doc, true
	}
	if len(cited) != 1 {
		return doc, false
	}
	doc.Lines = slices.Clone(doc.Lines)
	for index, line := range doc.Lines {
		if row := line.FormRow; row != nil && row.Table == table && !cited[row.Page] {
			doc.Lines[index].FormRow = nil
		}
	}
	return doc, true
}

// filingDetailDocument 用途 选出模型引用或本轮已经配对的唯一备案表。
// 参数 index、refs 为本轮来源和当前发现的引用。
// 返回值 可用于当前核对的原件，存在多个候选或对象冲突时为假。
func filingDetailDocument(index map[string]preparedSource, refs []Evidence) (Document, bool) {
	docs := citedFilingDocuments(index, refs)
	forms := slices.DeleteFunc(slices.Clone(docs), func(doc Document) bool { return doc.Kind != form })
	if len(forms) == 1 {
		return forms[0], true
	}
	if len(forms) > 1 {
		return Document{}, false
	}
	var formDoc Document
	for _, source := range index {
		if source.Prompt.Category != form || len(source.OriginalText) == 0 {
			continue
		}
		if formDoc.Lines != nil && formDoc.materialKey() != source.Ref.materialKey() {
			return Document{}, false
		}
		formDoc = Document{Kind: form, AttachmentID: source.Ref.AttachmentID,
			FileName: source.Ref.FileName, ScopeID: source.Ref.ScopeID, Lines: source.OriginalText}
	}
	for _, doc := range docs {
		if doc.Kind == report && !compatibleFilingDetailObjects(formDoc, doc) {
			return Document{}, false
		}
	}
	return formDoc, formDoc.Lines != nil
}

// compatibleFilingDetailObjects 用途 排除对象名称或编号冲突时将备案表字段用于报告。
// 参数 formDoc、reportDoc 分别为本备案的候选备案表和报告。
// 返回值 单一材料的明确标识没有冲突时为真。
func compatibleFilingDetailObjects(formDoc, reportDoc Document) bool {
	fields := collect([]Document{formDoc, reportDoc})
	for _, key := range []string{"system", "object"} {
		formValues, _ := valuesFor(fields[form][key], comparable)
		reportValues, _ := valuesFor(fields[report][key], comparable)
		if len(formValues) > 1 || len(reportValues) > 1 ||
			len(formValues) == 1 && len(reportValues) == 1 && formValues[0] != reportValues[0] {
			return false
		}
	}
	return true
}
