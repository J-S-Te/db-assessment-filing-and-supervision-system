package filingaudit

import (
	"slices"
	"strconv"
	"strings"
)

const maxComparisonEvidencePerField = 4

// prioritizeComparisonEvidence 用途 在通用摘录前保留关键字段，单项日期核对补入实际日期出处。
// 参数 existing、docs、rules、prefix 为已选来源、同类原件、当前规则和独占的来源编号前缀。
// 返回值 原编号可继续引用且关键字段优先的脱敏来源。
func prioritizeComparisonEvidence(existing []preparedSource, docs []Document, rules []Rule,
	prefix string,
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
	var priority []preparedSource
	moved := make(map[string]bool)
	for _, rule := range rules {
		for _, field := range comparisonEvidenceFields(rule.ID) {
			values, normalize := collected[field], strings.TrimSpace
			switch field {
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
