package filingaudit

import "strings"

// issueScopeResolver 按问题文本返回应归属的规则；空表示符合约定。
type issueScopeResolver func(string) string

// ruleIssueScopeResolvers 登记规则归属约定的专属解析器。
var ruleIssueScopeResolvers = map[string]issueScopeResolver{
	"assets":               resolveAssetIssueScope,
	"protection_level":     resolveProtectionIssueScope,
	"responsible_entity":   resolveResponsibleIssueScope,
	UnitInformationRuleID:  resolveResponsibleIssueScope,
	"carried_data":         resolveGradeFactIssueScope,
	"business_description": resolveGradeFactIssueScope,
	"filing_certificate":   resolveGradeFactIssueScope,
}

// issueScopeResolverFor 用途 读取规则的归属解析器。
func issueScopeResolverFor(ruleID string) issueScopeResolver {
	return ruleIssueScopeResolvers[ruleID]
}

func resolveAssetIssueScope(message string) string {
	switch {
	case gradeFactPattern.MatchString(message):
		return "protection_level"
	case strings.Contains(message, "表五"):
		return "filing_certificate"
	case strings.Contains(message, "表六"):
		return "carried_data"
	}
	return ""
}

func resolveProtectionIssueScope(message string) string {
	if strings.Contains(message, "表六") {
		return "carried_data"
	}
	return ""
}

func resolveResponsibleIssueScope(message string) string {
	switch {
	case unitScopePattern.MatchString(message):
		return UnitInformationRuleID
	case dateScopePattern.MatchString(message):
		return "classification_date"
	case personFactPattern.MatchString(message):
		return "responsible_person"
	}
	return ""
}

func resolveGradeFactIssueScope(message string) string {
	if gradeFactPattern.MatchString(message) {
		return "protection_level"
	}
	return ""
}
