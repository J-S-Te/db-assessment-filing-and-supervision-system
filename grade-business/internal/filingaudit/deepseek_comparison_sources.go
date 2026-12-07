package filingaudit

import (
	"slices"
	"strconv"
	"strings"
)

const maxComparisonEvidencePerField = 4

// prioritizeComparisonEvidence 用途 在通用摘录前保留关键字段及已解析的原件出处。
// 参数 existing、docs、rules、prefix 为已选来源、同类原件、当前规则和独占的来源编号前缀，knownR14 为前置核验确认的R14实填原文。
// 返回值 原编号可继续引用且关键字段优先的脱敏来源。
func prioritizeComparisonEvidence(existing []preparedSource, docs []Document, rules []Rule,
	prefix string, knownR14 []Evidence,
) []preparedSource {
	if len(docs) == 0 || !slices.ContainsFunc(rules, func(rule Rule) bool {
		return len(comparisonEvidenceFields(rule.ID)) != 0
	}) {
		return existing
	}
	owners := make(map[materialKey]Document, len(docs))
	for _, doc := range docs {
		owners[doc.materialKey()] = doc
	}
	collected := collect(docs)[docs[0].Kind]
	var dates map[string][]value
	if len(rules) == 1 && rules[0].ID == "classification_date" {
		dates = make(map[string][]value)
		for _, doc := range docs {
			for field, values := range crossMaterialDateFields(doc) {
				dates[field] = append(dates[field], values...)
			}
		}
	}
	var unitNames []value
	if slices.ContainsFunc(rules, func(rule Rule) bool { return rule.ID == UnitInformationRuleID }) {
		for _, doc := range docs {
			unitNames = append(unitNames, unitComparisonReadings(doc)...)
		}
	}
	var priority []preparedSource
	moved := make(map[string]bool)
	for _, rule := range rules {
		for _, field := range comparisonEvidenceFields(rule.ID) {
			values, normalize := collected[field], strings.TrimSpace
			switch field {
			case filingCurrentReportLevelField:
				for _, ref := range knownR14 {
					if _, belongs := owners[ref.materialKey()]; belongs {
						values = append(values, value{text: ref.Quote, source: ref})
					}
				}
			case "unit":
				if len(unitNames) != 0 {
					values = slices.Concat(unitNames, values)
				}
			case "classification_date", "commission_date":
				normalize = dateValue
				if dates != nil {
					values = dates[field]
				}
			case "form_filled_date":
				normalize = dateValue
			}
			_, refs := valuesFor(values, normalize)
			seen := make(map[Evidence]bool)
			for _, ref := range refs {
				if len(seen) == maxComparisonEvidencePerField {
					break
				}
				if ref.Location == "" || ref.Quote == "" || ref.Kind != "" || seen[ref] {
					continue
				}
				seen[ref] = true
				if rule.ID == "classification_date" && (field == "system" || field == "object") &&
					(slices.ContainsFunc(priority, comparisonSourceContains(ref)) ||
						slices.ContainsFunc(existing, comparisonSourceContains(ref))) {
					continue
				}
				index := slices.IndexFunc(existing, func(source preparedSource) bool {
					return source.Ref == ref && source.Prompt.RuleID == rule.ID
				})
				if index >= 0 {
					entry := existing[index]
					if !moved[entry.Prompt.ID] {
						priority = append(priority, entry)
						moved[entry.Prompt.ID] = true
					}
					continue
				}
				entry := filingReferenceSource(owners[ref.materialKey()], filingSourceReference{rule.ID, ref})
				entry.Prompt.ID = prefix + strconv.Itoa(len(priority)+1)
				priority = append(priority, entry)
			}
		}
	}
	for _, entry := range existing {
		if !moved[entry.Prompt.ID] {
			priority = append(priority, entry)
		}
	}
	return priority
}

// pairedR14ComparisonEvidence 用途 复用前置核验已确认的表一14与R14实填证据。
// 参数 plan 为本轮本地回执，docs 首项为当前报告，其余为本比较的备案表范围。
// 返回值 能唯一配对到本次比较双方的引文。仅有单件值或范围不明时返回空。
func pairedR14ComparisonEvidence(plan []AuditSubcheck, docs []Document) []Evidence {
	if len(docs) < 2 {
		return nil
	}
	var refs []Evidence
	for _, check := range plan {
		if check.Key != filingCurrentReportLevelField || !isProvenR14Receipt(check) ||
			check.Evidence[2].materialKey() != docs[0].materialKey() {
			continue
		}
		related := slices.ContainsFunc(docs[1:], func(doc Document) bool {
			return doc.Kind == form && doc.materialKey() == check.Evidence[0].materialKey()
		})
		if related {
			if refs != nil {
				return nil
			}
			refs = check.Evidence
		}
	}
	return refs
}

// comparisonSourceContains 用途 复用已包含同一对象实填标识的原文编号。
// 参数 ref 为实际对象名称或编号的出处。
// 返回值 在材料、位置及连续原文相同的情况下为真的来源匹配函数。
func comparisonSourceContains(ref Evidence) func(preparedSource) bool {
	return func(source preparedSource) bool {
		return source.Ref.Kind == "" && source.Ref.materialKey() == ref.materialKey() &&
			source.Ref.Location == ref.Location && strings.Contains(source.Prompt.Text, ref.Quote)
	}
}

// comparisonEvidenceFields 用途 指定当前规则需要优先保留的已解析字段。
// 参数 rule 为当前请求的正式规则编号。
// 返回值 已有字段标识，不涉及补充取证的规则返回空。
func comparisonEvidenceFields(rule string) []string {
	switch rule {
	case "object_number":
		return []string{"object", filingCurrentReportLevelField}
	case SystemInformationRuleID:
		return []string{"system"}
	case UnitInformationRuleID:
		return []string{"unit", "credit", "district_code", "relation"}
	case "classification_date":
		return []string{"classification_date", "commission_date", "form_filled_date", "system", "object"}
	default:
		return nil
	}
}
