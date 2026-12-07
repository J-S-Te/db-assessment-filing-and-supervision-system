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

// ruleRegistry 登记全部 12 条正式规则的运行时映射。
// 后续 D1 阶段可继续把子项计划、终审/归并策略纳入这里；当前只收拢规则组与本地求值。
var ruleRegistry = []ruleRegistration{
	{ID: "object_number", Group: "identity", Materials: []string{form, report}, Local: evaluateObjectNumber, Terminal: "semantic"},
	{ID: SystemInformationRuleID, Group: "identity", Materials: []string{form, report}, Local: evaluateSystemInformation, Terminal: "semantic"},
	{ID: UnitInformationRuleID, Group: "identity", Materials: []string{form, report}, Local: evaluateUnitInformation, Terminal: "semantic"},
	{ID: "classification_date", Group: "identity", Materials: []string{form, report}, Local: evaluateDates, Terminal: "local_date"},
	{ID: "seals", Group: "filing_materials", Materials: []string{form, report}, Local: evaluateSeals, Terminal: "semantic"},
	{ID: "responsible_person", Group: "identity", Materials: []string{form, report}, Local: evaluateResponsiblePerson, Terminal: "semantic"},
	{ID: "protection_level", Group: "protection", Materials: []string{form, report}, Local: evaluateLevels, Terminal: "semantic"},
	{ID: "assets", Group: "assets_data", Materials: []string{form, report}, Local: evaluateAssets, Terminal: "semantic"},
	{ID: "business_description", Group: "business", Materials: []string{form, report}, Local: evaluateBusiness, Terminal: "semantic"},
	{ID: "carried_data", Group: "assets_data", Materials: []string{form, report}, Local: evaluateCarriedData, Terminal: "semantic"},
	{ID: "responsible_entity", Group: "identity", Materials: []string{form, report}, Local: evaluateResponsibleEntity, Terminal: "semantic"},
	{ID: "filing_certificate", Group: "filing_materials", Materials: []string{form, report}, Local: evaluateCertificate, Terminal: "semantic"},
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
