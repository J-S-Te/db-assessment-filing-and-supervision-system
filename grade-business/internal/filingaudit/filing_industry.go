package filingaudit

import (
	"slices"
	"strings"
)

// FilingIndustry 保存 AI 预审中从备案表核验的行业填报值及可定位原文。
type FilingIndustry struct {
	Status   string    `json:"status"`
	Code     string    `json:"code,omitempty"`
	Label    string    `json:"label,omitempty"`
	Evidence *Evidence `json:"evidence,omitempty"`
}

// AttachFilingIndustry 用途 保存本次 AI 预审的行业类别和可核实的表一勾选依据。
// 参数 checks 为最终审核项，docs 为同版本原件，modelLabel 为模型引用已核对的类别。
// 返回值 唯一可确认的行业名称，材料缺失、勾选冲突或与模型不一致时为空。
func AttachFilingIndustry(checks []Result, docs []Document, modelLabel string) string {
	industry := filingIndustryResult(docs, modelLabel)
	for i := range checks {
		if checks[i].RuleID != "system_and_unit" {
			continue
		}
		checks[i].Industry = &industry
		if industry.Evidence != nil && !slices.Contains(checks[i].Evidence, *industry.Evidence) {
			checks[i].Evidence = append(slices.Clone(checks[i].Evidence), *industry.Evidence)
		}
		break
	}
	return industry.Label
}

// filingIndustryResult 用途 核对模型行业与可确定的原表一选择。
// 参数 docs 为本次预审原件，modelLabel 为已验证引用对应的行业名称。
// 返回值 行业结论和可定位证据，识别到实填冲突时保留待核状态。
func filingIndustryResult(docs []Document, modelLabel string) FilingIndustry {
	manual := FilingIndustry{Status: "manual"}
	industry := manual
	for _, doc := range docs {
		if doc.Kind != form {
			continue
		}
		actual, conflict := filingIndustryFromForm(doc)
		if conflict {
			return manual
		}
		if actual.Label == "" {
			continue
		}
		if industry.Label != "" && industry.Label != actual.Label ||
			modelLabel != "" && modelLabel != actual.Label {
			return manual
		}
		industry = actual
	}
	if industry.Label == "" && modelLabel != "" {
		return FilingIndustry{Status: "verified", Label: modelLabel}
	}
	return industry
}

// filingIndustryFromForm 用途 读取表一行业类别并绑定真实勾选段落。
// 参数 doc 为一份已识别为备案表的材料。
// 返回值 唯一且可定位的勾选及是否存在多选冲突。
func filingIndustryFromForm(doc Document) (FilingIndustry, bool) {
	var industry FilingIndustry
	var selected bool
	for _, line := range doc.Lines {
		row := line.FormRow
		if row == nil || row.Table != 1 || len(row.Cells) < 2 {
			continue
		}
		label := strings.TrimPrefix(comparable(row.Cells[0].Text), "13")
		if label != "行业类别" && label != "行业类型" {
			continue
		}
		for _, cell := range row.Cells[1:] {
			matches := selectedIndustry.FindAllStringSubmatch(industryText(cell.Text), 2)
			if len(matches) == 0 {
				continue
			}
			if len(matches) > 1 || selected {
				return FilingIndustry{}, true
			}
			selected = true
			industry = filingIndustryInCell(doc, cell, matches[0])
		}
	}
	return industry, false
}

// filingIndustryInCell 用途 将已识别的行业勾选绑定到所在单元格的真实段落。
// 参数 doc、cell、match 分别为原件、选项单元格和已匹配的完整勾选及代码和名称。
// 返回值 有原文证据的行业，缺少实际段落时为空。
func filingIndustryInCell(doc Document, cell filingFormCell, match []string) FilingIndustry {
	end := min(cell.End, len(doc.Lines))
	if cell.Line < 0 || cell.Line >= end {
		return FilingIndustry{}
	}
	for _, line := range doc.Lines[cell.Line:end] {
		if line.Location != "" && doc.AttachmentID != "" && strings.Contains(industryText(line.Text), match[0]) {
			evidence := filingLineEvidence(doc, line, match[0])
			return FilingIndustry{Status: "verified", Code: match[1], Label: match[2], Evidence: &evidence}
		}
	}
	return FilingIndustry{}
}
