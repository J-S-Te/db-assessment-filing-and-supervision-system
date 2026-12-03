package filingaudit

import (
	"slices"
	"strings"
)

// FilingIndustry 保存备案表行业勾选及本地留存的“其他”实填说明。
type FilingIndustry struct {
	Status    string    `json:"status"`
	Code      string    `json:"code,omitempty"`
	Label     string    `json:"label,omitempty"`
	Evidence  *Evidence `json:"evidence,omitempty"`
	OtherText string    `json:"otherText,omitempty"`
}

const filingIndustryField = "filing_industry"
const filingIndustryMultiple = "备案表表一 13 行业类别明确勾选了两项或以上"

type industryReading struct {
	selection FilingIndustry
	marks     []Evidence
	codes     []string
}

// AttachFilingIndustry 用途 在单位信息中保存行业勾选依据及仅供留存的实填说明。
// 参数 checks 为最终审核项，docs 为原件，modelLabel 为模型引用已核对的标准类别。
// 返回值 可确认的行业选项名称，需要核实时返回空。
func AttachFilingIndustry(checks []Result, docs []Document, modelLabel string) string {
	index := slices.IndexFunc(checks, func(check Result) bool { return check.RuleID == UnitInformationRuleID })
	if index < 0 {
		return ""
	}
	industry := filingIndustryResult(docs, modelLabel)
	check := &checks[index]
	check.Industry = &industry
	if industry.Evidence != nil && !slices.Contains(check.Evidence, *industry.Evidence) {
		check.Evidence = append(slices.Clone(check.Evidence), *industry.Evidence)
	}
	applyIndustrySelectionFindings(checks, docs)
	return industry.Label
}

// filingIndustryResult 用途 核对模型行业与原件勾选，同时收集只供落库的其他说明。
// 参数 docs 为本次预审原件，modelLabel 为已验证引用对应的行业选项名称。
// 返回值 可确认的标准选项、原件引用及实填说明，多选或冲突时保留待核。
func filingIndustryResult(docs []Document, modelLabel string) FilingIndustry {
	industry := FilingIndustry{Status: "manual"}
	var remarks []string
	var conflict bool
	for _, doc := range docs {
		actual := filingIndustryFromForm(doc)
		candidate := actual.selection
		if candidate.OtherText != "" && !slices.Contains(remarks, candidate.OtherText) {
			remarks = append(remarks, candidate.OtherText)
		}
		conflict = conflict || len(actual.marks) > 1
		if candidate.Label == "" {
			continue
		}
		conflict = conflict || (industry.Label != "" && industry.Label != candidate.Label) ||
			(modelLabel != "" && modelLabel != candidate.Label && candidate.Code != "99")
		industry = candidate
	}
	switch {
	case conflict:
		industry = FilingIndustry{Status: "manual"}
	case industry.Label == "" && modelLabel != "":
		industry = FilingIndustry{Status: "verified", Label: modelLabel}
	}
	industry.OtherText = strings.Join(remarks, "\n\n")
	return industry
}

// filingIndustryFromForm 用途 逐行读取可辨认的标记，99 以后的文字仅作原样留存。
// 参数 doc 为保留原文及坐标的单份材料。
// 返回值 选项、全部可定位的勾选及仅供本地保存的其他说明。
func filingIndustryFromForm(doc Document) industryReading {
	var reading industryReading
	var remarks []string
	for _, field := range industryFieldRanges(doc) {
		other, found := industryOtherInField(doc, field)
		end := field.end
		if found {
			end = other.line + 1
			if remark := filingIndustryRemark(doc, field, other); remark != "" {
				remarks = append(remarks, remark)
			}
		}
		for i := field.start; i < end; i++ {
			line := doc.Lines[i]
			if found && i == other.line {
				line.Text = line.Text[:other.endOfOption]
			}
			for _, match := range selectedIndustry.FindAllStringSubmatch(industryText(line.Text), -1) {
				reading.addIndustryMark(doc, line, match)
			}
		}
	}
	if len(reading.marks) != 1 {
		reading.selection = FilingIndustry{}
	}
	reading.selection.OtherText = strings.Join(remarks, "\n\n")
	return reading
}

// addIndustryMark 用途 把一个清晰勾选绑定到实际段落及选项文字。
// 参数 doc、line、match 为原件、实际段落、带勾选标记的选项及代码、名称。
// 返回值 无。
func (reading *industryReading) addIndustryMark(doc Document, line Line, match []string) {
	if line.Location == "" || doc.AttachmentID == "" || slices.Contains(reading.codes, match[1]) {
		return
	}
	evidence := filingLineEvidence(doc, line, match[0])
	reading.codes = append(reading.codes, match[1])
	reading.marks = append(reading.marks, evidence)
	if len(reading.marks) == 1 {
		reading.selection = FilingIndustry{Status: "verified", Code: match[1], Label: match[2], Evidence: &evidence}
	}
}

// filingIndustryRemark 用途 提取 99 其他后的实填文字，保留段内空格和分段。
// 参数 doc、field、other 为原件、行业字段及 99 选项的实际位置。
// 返回值 不含选项标签或空白模板线的文本。
func filingIndustryRemark(doc Document, field industryFieldRange, other industryOtherLocation) string {
	first := doc.Lines[other.line].Text[other.endOfOption:]
	parts := []string{strings.TrimLeft(fieldText(first), "：: \t　_＿")}
	for _, line := range doc.Lines[other.line+1 : field.end] {
		parts = append(parts, fieldText(line.Text))
	}
	text := strings.TrimSpace(strings.Join(parts, "\n"))
	switch strings.Trim(text, " \n\t　_＿—-：:（()）") {
	case "", "请注明", "请填写":
		return ""
	}
	return text
}

// applyIndustrySelectionFindings 用途 在单位信息中追加可独立复查的行业多选缺陷。
// 参数 checks 为已生成的规则结果，docs 为其中各份备案材料。
// 返回值 无，其他规则及同一规则的既有结论保留。
func applyIndustrySelectionFindings(checks []Result, docs []Document) {
	index := slices.IndexFunc(checks, func(check Result) bool { return check.RuleID == UnitInformationRuleID })
	if index < 0 {
		return
	}
	for _, doc := range docs {
		if item, found := industrySelectionSubcheck(doc); found {
			applyProvenFieldSubcheck(&checks[index], item)
		}
	}
}

// industrySelectionSubcheck 用途 判定单份备案表中能直接确认的行业多选。
// 参数 doc 为本次批次中一份原件。
// 返回值 多选缺陷及其全部勾选原文，只有至少两个选项可确认时返回。
func industrySelectionSubcheck(doc Document) (AuditSubcheck, bool) {
	reading := filingIndustryFromForm(doc)
	if len(reading.marks) < 2 {
		return AuditSubcheck{}, false
	}
	check := AuditSubcheck{
		RuleID: UnitInformationRuleID, Key: filingIndustryField, Title: "表一 13 行业类别勾选",
		Status: "issue_found", Message: filingIndustryMultiple, Evidence: reading.marks,
	}
	setFieldOccurrence(&check, doc, reading.marks[0].Location)
	return check, true
}
