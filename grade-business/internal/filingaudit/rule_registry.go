package filingaudit

// ruleRegistration 是 D1 注册表的单条声明：规则、分组、适用材料与本地确定性实现。
// 目录文本仍由 rules.go 的 catalog 提供；注册表集中运行时映射，避免多处 switch/if 分派。
type ruleRegistration struct {
	ID        string
	Group     string
	Materials []string
	Local     func(*evaluation, auditInput)
	Terminal  string
}

// localRuleHandlers 将正式规则标识绑定到已有确定性执行器。
var localRuleHandlers = map[string]func(*evaluation, auditInput){
	"object_number":         evaluateObjectNumber,
	SystemInformationRuleID: evaluateSystemInformation,
	UnitInformationRuleID:   evaluateUnitInformation,
	"classification_date":   evaluateDates,
	"seals":                 evaluateSeals,
	"responsible_person":    evaluateResponsiblePerson,
	"protection_level":      evaluateLevels,
	"assets":                evaluateAssets,
	"business_description":  evaluateBusiness,
	"carried_data":          evaluateCarriedData,
	"responsible_entity":    evaluateResponsibleEntity,
	"filing_certificate":    evaluateCertificate,
}

// ruleRegistrationFor 用途 按规则标识读取注册表条目。
// 参数 id 为稳定规则标识。
// 返回值 命中的条目及是否存在。
func ruleRegistrationFor(id string) (ruleRegistration, bool) {
	for _, entry := range ruleRegistry {
		if entry.ID == id {
			return entry, true
		}
	}
	return ruleRegistration{}, false
}

// init 把注册表条目接入本地求值分派；目录中未登记实现的规则仍会显式降为待核。
func init() {
	for _, entry := range ruleRegistry {
		ruleEvaluators[entry.ID] = entry.Local
	}
	// 规则组归属只由注册表维护，按目录顺序生成，避免两处规则 ID 列表漂移。
	for _, rule := range catalog {
		entry, ok := ruleRegistrationFor(rule.ID)
		if !ok {
			continue
		}
		for index := range auditRuleGroups {
			if auditRuleGroups[index].id == entry.Group {
				auditRuleGroups[index].rules = append(auditRuleGroups[index].rules, rule.ID)
			}
		}
	}
}

// terminalStrategyFor 用途 读取规则的终审策略；未登记时按语义终审处理。
func terminalStrategyFor(ruleID string) string {
	if entry, ok := ruleRegistrationFor(ruleID); ok && entry.Terminal != "" {
		return entry.Terminal
	}
	return "semantic"
}
