package filingaudit

// ruleSubcheckContract 登记一条正式规则的最低应审子项，防止计划器静默漏项。
// ModelOnly 表示该规则当前由模型逐规则回执而非本地子项覆盖。
type ruleSubcheckContract struct {
	RuleID    string
	Materials []string
	Keys      []string
	ModelOnly bool
}

// contractVersion 变更合同内容时递增，供检查点与评测追踪。
const contractVersion = "subcheck-contract-v1"

var ruleSubcheckContracts = map[string]ruleSubcheckContract{
	"classification_date": {
		RuleID: "classification_date", Materials: []string{form, report},
		Keys: []string{"filing_form_dates", "form_report_classification_date", "form_report_commission_date"},
	},
	"protection_level": {
		RuleID: "protection_level", Materials: []string{report},
		Keys: []string{"form_report_final_level", "core_final_level", "core_grade_formula"},
	},
	"assets": {
		RuleID: "assets", Materials: []string{report},
		Keys: []string{"topology_asset_count"},
	},
	UnitInformationRuleID: {
		RuleID: UnitInformationRuleID, Materials: []string{form},
		Keys: []string{"filing_unit_name", "filing_unit_credit_code", "district_code", "filing_affiliation"},
	},
	SystemInformationRuleID: {
		RuleID: SystemInformationRuleID, Materials: []string{form},
		Keys: []string{"report_conclusion_object_name"},
	},
	"object_number": {
		RuleID: "object_number", Materials: []string{form},
		Keys: []string{"current_count", "total_count", "object_count_relation", "filing_table_1_count",
			"filing_table_2_count", "filing_table_3_count", "filing_table_4_count", "filing_table_5_count",
			"filing_table_6_count", "filing_batch_object_count"},
	},
	"seals":                {RuleID: "seals", ModelOnly: true},
	"responsible_person":   {RuleID: "responsible_person", ModelOnly: true},
	"business_description": {RuleID: "business_description", ModelOnly: true},
	"carried_data":         {RuleID: "carried_data", ModelOnly: true},
	"responsible_entity":   {RuleID: "responsible_entity", ModelOnly: true},
	"filing_certificate":   {RuleID: "filing_certificate", ModelOnly: true},
}

// ruleSubcheckContractFor 用途 读取规则的子项合同。
func ruleSubcheckContractFor(ruleID string) (ruleSubcheckContract, bool) {
	contract, ok := ruleSubcheckContracts[ruleID]
	return contract, ok
}

// planSatisfiesContract 用途 判断计划中是否已出现该合同要求的任一定位子项。
// 参数 contract 为规则合同，plan 为本批计划。
// 返回值 至少一个合同 key 命中时为真；ModelOnly 规则不参与该判断。
func planSatisfiesContract(contract ruleSubcheckContract, plan, coverageSubchecks []AuditSubcheck) bool {
	for _, checks := range [][]AuditSubcheck{plan, coverageSubchecks} {
		for _, check := range checks {
			for _, key := range contract.Keys {
				if check.RuleID == contract.RuleID && check.Key == key {
					return true
				}
			}
		}
	}
	return false
}

// contractAppliesToDocuments 用途 判断本批材料类型是否要求该合同。
func contractAppliesToDocuments(contract ruleSubcheckContract, docs []Document) bool {
	for _, doc := range docs {
		for _, kind := range contract.Materials {
			if doc.Kind == kind {
				return true
			}
		}
	}
	return false
}

// recordRuleContractGaps 用途 将“有适用材料但计划完全没有该规则子项”登记为覆盖缺口。
// 参数 coverage 为覆盖记录，plan 为已生成的子项计划，docs 为同批材料。
// 返回值 无；ModelOnly 规则由规则回执覆盖，不在此处判缺口。
func recordRuleContractGaps(coverage *Coverage, plan []AuditSubcheck, docs []Document) {
	if coverage == nil {
		return
	}
	for _, contract := range ruleSubcheckContracts {
		if contract.ModelOnly || !contractAppliesToDocuments(contract, docs) {
			continue
		}
		if planSatisfiesContract(contract, plan, coverage.Subchecks) {
			continue
		}
		coverage.ContractGaps = append(coverage.ContractGaps, CoverageGap{
			Kind: GapKindModelIncomplete, Location: "审核规则",
			Reason: "必审子项计划缺失：" + contract.RuleID + "（" + contractVersion + "）",
		})
	}
}
