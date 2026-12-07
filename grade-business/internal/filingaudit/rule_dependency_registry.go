package filingaudit

// ruleDependencyGraph 显式登记规则间的最小依赖，供计划排序与变更影响分析使用。
// 依赖只表达“读取同一对象/同一事实”，不改变审核结论或模型调用范围。
var ruleDependencyGraph = map[string][]string{
	"object_number":         {},
	SystemInformationRuleID: {"object_number"},
	UnitInformationRuleID:   {},
	"classification_date":   {"object_number"},
	"seals":                 {"object_number"},
	"responsible_person":    {"object_number"},
	"protection_level":      {"object_number", "classification_date"},
	"assets":                {"object_number"},
	"business_description":  {"object_number"},
	"carried_data":          {"assets", "object_number"},
	"responsible_entity":    {"object_number"},
	"filing_certificate":    {"object_number", "assets"},
}

// ruleDependenciesFor 用途 读取规则的直接依赖。
func ruleDependenciesFor(ruleID string) []string {
	return ruleDependencyGraph[ruleID]
}
