package filingaudit

import (
	"slices"
	"strconv"
	"strings"
)

const maxComparisonEvidencePerField = 4

// prioritizeComparisonEvidence 用途 在通用摘录前保留关键核对项的实填出处。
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
	var priority []preparedSource
	moved := make(map[string]bool)
	for _, rule := range rules {
		for _, field := range comparisonEvidenceFields(rule.ID) {
			normalize := strings.TrimSpace
			if rule.ID == "classification_date" {
				normalize = dateValue
			}
			_, refs := valuesFor(collected[field], normalize)
			seen := make(map[Evidence]bool)
			for _, ref := range refs {
				if len(seen) == maxComparisonEvidencePerField {
					break
				}
				if ref.Location == "" || ref.Quote == "" || ref.Kind != "" || seen[ref] {
					continue
				}
				seen[ref] = true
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

// comparisonEvidenceFields 用途 指定现有两条失证规则需要优先保留的已解析字段。
// 参数 rule 为当前请求的正式规则编号。
// 返回值 已有字段标识，不涉及补充取证的规则返回空。
func comparisonEvidenceFields(rule string) []string {
	switch rule {
	case "system_and_unit":
		return []string{"system", "unit", "credit"}
	case "classification_date":
		return []string{"classification_date", "commission_date", "form_filled_date"}
	default:
		return nil
	}
}
