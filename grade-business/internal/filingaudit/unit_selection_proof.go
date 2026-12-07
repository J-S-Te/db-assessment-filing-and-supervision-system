package filingaudit

import (
	"regexp"
	"slices"
	"strings"
)

var unitRegistrationLegalName = regexp.MustCompile(
	`(?:登记单位名称|企业名称|法人名称|单位名称|市场主体名称)\s*[:：]\s*([^，,；;。\n]{2,75})`)
var unitRegistrationDeclaredType = regexp.MustCompile(
	`(?:登记性质|登记类型|法人类型|组织类型|企业类型)\s*[:：]\s*([\p{Han}]{2,30})`)
var unitRegistrationDeclaredIndustry = regexp.MustCompile(
	`(?:所属行业|登记行业|行业类别|行业分类)\s*[:：]\s*([\p{Han}A-Za-z0-9]{2,35})`)

// verifiedUnitSelectionDecision 用途 保留已由同法人独立登记或行业原文结清的字段。
// 参数 findings 为单位规则的已核结论，row 为对应实填，name 为同表法人，docs 为原件。
// 返回值 有同一实填及独立同法人业务证据的核对结论时为真。
func verifiedUnitSelectionDecision(findings []reviewFinding, row unitSelectionRow,
	name identityFieldReading, docs []Document,
) bool {
	if name.text == "" {
		return false
	}
	return slices.ContainsFunc(findings, func(finding reviewFinding) bool {
		if finding.ForRule != "" || finding.Field == row.field.key ||
			!unitSelectionFieldMatches(finding.Field, row.field) ||
			(finding.Kind != "checked" && finding.Kind != "defect" && finding.Kind != "cross_defect") ||
			!issueTextCites(finding.Evidence, row.marks[0]) {
			return false
		}
		return slices.ContainsFunc(finding.Evidence, func(ref Evidence) bool {
			return verifiedUnitRegistrationReference(ref, row, name.text, docs)
		})
	})
}

// verifiedUnitRegistrationReference 用途 核实可独立追溯的同法人登记性质或行业实填原文。
// 参数 ref 为已核发现的原件引文，row 为对应勾选栏，name 为核对的法人，docs 为本批原件。
// 返回值 独立原件可定位且明确载有相应实填时为真。单位名称和定级报告自述不足以证明。
func verifiedUnitRegistrationReference(ref Evidence, row unitSelectionRow, name string, docs []Document) bool {
	if ref.Location == "" || ref.Quote == "" || !separateMaterialSources(ref, row.marks[0]) {
		return false
	}
	identity := unitRegistrationLegalName.FindStringSubmatch(ref.Quote)
	if len(identity) != 2 || comparable(identity[1]) != comparable(name) ||
		!containsOne(ref.Quote, []string{"营业执照", "法人登记证书", "法人登记信息", "企业登记信息",
			"工商登记信息", "国家企业信用信息公示系统", "行业归属证明"}) {
		return false
	}
	pattern := unitRegistrationDeclaredType
	if row.field.ordinal == "13" {
		pattern = unitRegistrationDeclaredIndustry
	}
	if match := pattern.FindStringSubmatch(ref.Quote); len(match) != 2 || !filled(match[1]) ||
		containsOne(match[1], []string{"未填", "待核", "待确认", "不详", "未知", "以登记为准"}) {
		return false
	}
	return slices.ContainsFunc(docs, func(doc Document) bool {
		return doc.materialKey() == ref.materialKey() && doc.Kind != form && doc.Kind != report &&
			!IsSupplementalMaterial(doc.Kind) && slices.ContainsFunc(doc.Lines, func(line Line) bool {
			return line.Location == ref.Location && strings.Contains(comparable(line.Text), comparable(ref.Quote))
		})
	})
}
