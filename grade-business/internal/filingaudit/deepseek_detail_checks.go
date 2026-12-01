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
		if strings.Contains(text, "服务范围") {
			fields = append(fields, filingServiceScopeField)
		}
		if strings.Contains(text, "服务对象") {
			fields = append(fields, filingServiceAudienceField)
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
	for _, spec := range filingDetailLabels {
		if !slices.Contains(fields, spec.field) {
			continue
		}
		actual := outcome.read(facts[spec.field], strings.TrimSpace)
		if len(actual) == 0 {
			missing = append(missing, spec.name)
			continue
		}
		notes = append(notes, spec.name+"实填为「"+strings.Join(actual, "、")+"」")
	}
	if len(notes) == 0 {
		return finding, false
	}
	finding.Field, finding.Source = filingDetailReviewGroup(fields), "local_rules"
	finding.Kind, finding.Evidence = "checked", outcome.Evidence
	finding.Text = strings.Join(notes, "。") + "。"
	if len(missing) > 0 {
		finding.Kind = "pending"
		finding.Text += "请核对" + strings.Join(missing, "、") + "的实填原文。"
	}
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
				return ref.AttachmentID == doc.AttachmentID && ref.FileName == doc.FileName &&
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
		if formDoc.Lines != nil && (formDoc.AttachmentID != source.Ref.AttachmentID || formDoc.FileName != source.Ref.FileName) {
			return Document{}, false
		}
		formDoc = Document{Kind: form, AttachmentID: source.Ref.AttachmentID,
			FileName: source.Ref.FileName, Lines: source.OriginalText}
	}
	for _, doc := range docs {
		if doc.Kind == report && !comparableServiceAudienceDocuments([]Document{formDoc, doc}) {
			return Document{}, false
		}
	}
	return formDoc, formDoc.Lines != nil
}
