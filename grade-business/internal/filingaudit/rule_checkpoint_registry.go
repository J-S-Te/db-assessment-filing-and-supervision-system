package filingaudit

// checkpointPlanning 是一次子项计划所需的只读输入，避免各规则 planner 依赖全局状态。
type checkpointPlanning struct {
	docs     []Document
	original []Document
	unit     Unit
	hasMain  bool
	hasForm  bool
}

// checkpointPlanner 为一个规则生成原子审核子项。
type checkpointPlanner func(checkpointPlanning) []AuditSubcheck

// ruleCheckpointPlanners 登记已迁移到 D1 的子项计划；其余规则仍使用原有显式调用。
var ruleCheckpointPlanners = map[string]checkpointPlanner{
	"classification_date": planDateCheckpoints,
	UnitInformationRuleID: planUnitSelectionCheckpoints,
	"object_number":       planObjectNumberCheckpoints,
	"assets":              planAssetCheckpoints,
}

// planDateCheckpoints 用途 为每份备案表登记表内日期核验，缺备案表时保留缺件回执。
func planDateCheckpoints(input checkpointPlanning) []AuditSubcheck {
	var plan []AuditSubcheck
	for _, doc := range input.docs {
		if doc.Kind == form {
			plan = append(plan, formDateSubcheck(doc))
		}
	}
	if input.hasMain && !input.hasForm {
		plan = append(plan, formDateSubcheck(Document{}))
	}
	return plan
}

// planUnitSelectionCheckpoints 用途 为表一单位类型/行业勾选登记本地子项。
func planUnitSelectionCheckpoints(input checkpointPlanning) []AuditSubcheck {
	return planUnitSelectionSubchecks(input.original)
}

// planRuleCheckpoints 用途 按规则读取已迁移的子项计划；未迁移时返回空。
func planRuleCheckpoints(ruleID string, input checkpointPlanning) []AuditSubcheck {
	planner, ok := ruleCheckpointPlanners[ruleID]
	if !ok {
		return nil
	}
	return planner(input)
}

// planObjectNumberCheckpoints 用途 登记编号格式、表一 14/15 数量与 R14 等级核对子项。
func planObjectNumberCheckpoints(input checkpointPlanning) []AuditSubcheck {
	return planObjectNumberSubchecks(input.docs)
}

// planAssetCheckpoints 用途 为每份定级报告登记拓扑数量核验子项。
func planAssetCheckpoints(input checkpointPlanning) []AuditSubcheck {
	var plan []AuditSubcheck
	for _, doc := range input.docs {
		if doc.Kind == report {
			plan = append(plan, plannedTopologyCounts(doc)...)
		}
	}
	return plan
}

// checkpointFamilyPlanners 登记尚未按单规则拆分、但已统一走注册表的子项计划族。
var checkpointFamilyPlanners = map[string]checkpointPlanner{
	"identity":      planIdentityFamily,
	"filing_detail": planFilingDetailFamily,
	"filing_branch": planFilingBranchFamily,
	"filing_table":  planFilingTableFamily,
}

func planIdentityFamily(input checkpointPlanning) []AuditSubcheck {
	return planIdentitySubchecks(input.original, input.unit)
}

func planFilingDetailFamily(input checkpointPlanning) []AuditSubcheck {
	return planFilingDetailSubchecks(input.docs)
}

func planFilingBranchFamily(input checkpointPlanning) []AuditSubcheck {
	return planFilingBranchSubchecks(input.docs)
}

func planFilingTableFamily(input checkpointPlanning) []AuditSubcheck {
	return planFilingTableCoverage(input.docs, input.unit)
}

// planCheckpointFamily 用途 按名称读取计划族；未知名称返回空。
func planCheckpointFamily(name string, input checkpointPlanning) []AuditSubcheck {
	planner, ok := checkpointFamilyPlanners[name]
	if !ok {
		return nil
	}
	return planner(input)
}
