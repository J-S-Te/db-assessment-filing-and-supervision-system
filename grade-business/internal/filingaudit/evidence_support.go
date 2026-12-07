package filingaudit

import (
	"slices"
	"strings"
)

type filingEvidenceField struct {
	table int
	names []string
}

// 每个模型参与的表内比较只承认对应题签的实填值。表三、表五等
// 确定性字段由本地结构化读取，未进入语义请求。
var filingEvidenceFields = map[string][]filingEvidenceField{
	"filing_industry_identity": {{1, []string{"所属行业", "行业类别"}}},
	"filing_business_description": {{2, []string{"业务描述", "业务情况", "业务功能", "业务类型",
		"地理服务范围", "服务范围", "服务对象"}}},
	"filing_interconnection_consistency": {{2, []string{"网络互联情况"}}},
	"form_report_technology_usage": {
		{2, []string{"采用新技术新应用情况", "新技术新应用", "采用技术情况"}},
		{4, []string{"云计算", "移动互联", "物联网", "工业控制", "大数据"}},
	},
	"filing_report_data_pair": {{6, []string{
		"数据名称", "数据类别", "拟定数据级别", "数据级别", "数据存储位置", "存储位置",
		"单位间数据流转情况", "与其他数据处理者的交互情况", "与其他数据处理者交互情况",
	}}},
}

// semanticEvidenceSupports 用途 校验已通过逐字定位的原文是否属于目标栏位。
// 参数 spec、src、quote 为检查点、服务端原件位置和已匹配的原文。
// 返回值 章节及可识别的栏位归属相符时为真。
func semanticEvidenceSupports(spec checkpointRegistration, src preparedSource, quote string) bool {
	meta := src.Prompt.Metadata
	if meta.DocType == report {
		switch spec.CheckpointID {
		case "report_actual_final_grade", "business_report_grade", "service_report_grade":
			return semanticFactRole(spec.CheckpointID, quote, src.Ref, src, true)
		default:
			return true
		}
	}
	if meta.DocType != form || !semanticFormDependency(spec, meta.SectionCode) {
		return false
	}
	if src.proof == nil {
		return len(filingEvidenceFields[spec.CheckpointID]) == 0 && spec.CheckpointID != unitLeadResponsibilityField
	}
	doc := src.proof.doc
	if spec.CheckpointID == unitLeadResponsibilityField {
		return semanticUnitLeadLocations(doc)[src.Ref.Location]
	}
	fields := filingEvidenceFields[spec.CheckpointID]
	return len(fields) == 0 || slices.ContainsFunc(fields, func(field filingEvidenceField) bool {
		return filingEvidenceValueCell(doc, field, src.Ref)
	})
}

// filingEvidenceValueCell 用途 仅接受已知题签之后同一实体行的实填单元格。
// 参数 doc、field、ref 为完整备案表、目标表号和同义题签、待核原件引用。
// 返回值 引文命中任一目标值格时为真。
func filingEvidenceValueCell(doc Document, field filingEvidenceField, ref Evidence) bool {
	for _, table := range filingSubcheckTables(doc, field.table) {
		for _, row := range table.rows {
			for i, cell := range row.Cells[:len(row.Cells)-1] {
				label := strings.TrimLeft(filingSelectionHeading(cell.Text), "0123456789")
				if !slices.Contains(field.names, label) {
					continue
				}
				next := row.Cells[i+1]
				for j := max(0, next.Line); j < min(next.End, len(doc.Lines)); j++ {
					if doc.Lines[j].Location == ref.Location {
						return true
					}
				}
			}
		}
	}
	return false
}

const contradictoryEvidenceFinding = "conflicting_original_values"
const contradictoryEvidenceMessage = "同一原件中本项实填内容不一致，请核对所列原文。"

// conflictingSemanticFacts 用途 保留单值字段中无法同时成立的原件实填值。
// 参数 checkpoint、facts 为当前检查点和值、角色、原文均已通过校验的候选。
// 返回值 同一材料内实际互相冲突的原件引用。合法的多值职责不走单值检查。
func conflictingSemanticFacts(checkpoint string, facts []value) []Evidence {
	if len(facts) < 2 {
		return nil
	}
	var norm func(string) string
	switch checkpoint {
	case "report_classification_date", "report_commission_date":
		norm = dateValue
	case "report_actual_final_grade", "business_report_grade", "service_report_grade":
		norm = levelValue
	case "report_direct_supervisor":
		norm = responsibilityNameKey
	case "report_unit_name":
		norm = unitComparisonNameKey
	case "report_object_number":
		norm = objectNumberValue
	case "report_system_name":
		norm = comparable
	default:
		return nil
	}
	keys := make(map[materialKey]string)
	conflict := make(map[materialKey]bool)
	for _, fact := range facts {
		key, text := fact.source.materialKey(), norm(fact.text)
		if text == "" {
			continue
		}
		if first, ok := keys[key]; ok && first != text {
			conflict[key] = true
		}
		keys[key] = text
	}
	var refs []Evidence
	for _, fact := range facts {
		if conflict[fact.source.materialKey()] && !slices.Contains(refs, fact.source) {
			refs = append(refs, fact.source)
		}
	}
	return refs
}

// reconcileTypedReportGrades 用途 将公式中已核实的原件等级回填到同一报告的具体字段。
// 参数 coverage、docs 为终态覆盖台账和同批原件。
// 返回值 无。只补结同文档、同角色的模型缺口，独立的矩阵、公式缺陷及冲突继续保留。
func reconcileTypedReportGrades(coverage *Coverage, docs []Document) {
	for _, doc := range docs {
		if doc.Kind != report || doc.AttachmentID == "" {
			continue
		}
		scope := fieldSubcheckScope(doc, "")
		formula := slices.IndexFunc(coverage.Subchecks, func(item AuditSubcheck) bool {
			return item.Key == "core_grade_formula" && item.ScopeKey == scope &&
				(item.Status == "checked" || item.Status == "issue_found") && len(item.Evidence) == 3
		})
		if formula < 0 {
			continue
		}
		refs := coverage.Subchecks[formula].Evidence
		sections := semanticSectionCodes(doc)
		for i, field := range [...]string{"business_report_grade", "service_report_grade", "report_actual_final_grade"} {
			ref, section := refs[i], [...]string{"R09", "R13", "R14"}[i]
			// 复算引文必须同时位于该字段要求的章节，结论表不能代填缺失的分项章节。
			if ref.materialKey() != doc.materialKey() {
				continue
			}
			for j, line := range doc.Lines {
				if line.Location == ref.Location && sections[j] == section {
					settleTypedReportGrade(coverage, doc, field, section, ref)
					break
				}
			}
		}
	}
}

// settleTypedReportGrade 用途 由一个已经使用的等级原件引用覆盖同字段的模型缺口。
// 参数 coverage、doc、field、section、ref 为台账、报告、检查点、章节和确证的原件引用。
// 返回值 无。有冲突或没有同范围缺口时保留原状态。
func settleTypedReportGrade(coverage *Coverage, doc Document, field, section string, ref Evidence) {
	scope := fieldSubcheckScope(doc, "")
	matches := func(gap CoverageGap) bool {
		return gap.SubcheckRuleID == "protection_level" && gap.SubcheckKey == field &&
			gap.SubcheckScopeKey == scope && (gap.Kind == GapKindFieldUnverified || gap.Kind == GapKindModelIncomplete)
	}
	if !slices.ContainsFunc(coverage.Gaps, matches) || slices.ContainsFunc(coverage.Gaps, func(gap CoverageGap) bool {
		return matches(gap) && gap.Reason == contradictoryEvidenceMessage
	}) {
		return
	}
	entry := AuditSubcheck{RuleID: "protection_level", Key: field, ScopeKey: scope,
		Title: section, Status: "checked", Evidence: []Evidence{ref}}
	found := slices.IndexFunc(coverage.Subchecks, func(item AuditSubcheck) bool {
		return item.RuleID == entry.RuleID && item.Key == field && item.ScopeKey == scope
	})
	if found >= 0 {
		if coverage.Subchecks[found].Status == "issue_found" {
			return
		}
		coverage.Subchecks[found] = entry
	} else {
		coverage.Subchecks = append(coverage.Subchecks, entry)
	}
	coverage.Gaps = slices.DeleteFunc(coverage.Gaps, matches)
}
