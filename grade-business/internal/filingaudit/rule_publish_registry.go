package filingaudit

// rulePublishStrategies 是问题卡发布前的按规则加工策略；空值表示通用发布。
var rulePublishStrategies = map[string]string{
	UnitInformationRuleID: "unit_selection",
	"assets":              "topology",
	"protection_level":    "matrix",
	carriedDataRuleID:     "flow",
	"filing_certificate":  "certificate",
}

// publishStrategyFor 用途 读取规则的问题卡发布策略。
// 参数 ruleID 为稳定规则标识。
// 返回值 策略名；未登记时为空，走通用发布。
func publishStrategyFor(ruleID string) string {
	return rulePublishStrategies[ruleID]
}
