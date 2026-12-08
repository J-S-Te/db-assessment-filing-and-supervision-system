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

// planAssetCheckpoints 用途 登记报告拓扑、章节编号和同对象云部署模式的核验。
// 参数 input 为当前备案表和报告的材料范围。
// 返回值 各项独立覆盖和原件有证据的本地核验回执。
func planAssetCheckpoints(input checkpointPlanning) []AuditSubcheck {
	var plan []AuditSubcheck
	for _, doc := range input.docs {
		if doc.Kind == report {
			plan = append(plan, plannedTopologyCounts(doc)...)
			plan = append(plan, planReportR02HeadingNumber(doc)...)
		}
	}
	return append(plan, planCloudDeploymentComparisons(input.docs)...)
}

// checkpointFamilyPlanners 登记尚未按单规则拆分、但已统一走注册表的子项计划族。
var checkpointFamilyPlanners = map[string]checkpointPlanner{
	"identity":      planIdentityFamily,
	"filing_detail": planFilingDetailFamily,
	"filing_branch": planFilingBranchFamily,
	"filing_table":  planFilingTableFamily,
}

// planIdentityFamily 用途 登记备案身份字段与报告各处对象名称的本地核验。
// 参数 input 为同批原件、既有字段解析及绑定单位名录。
// 返回值 保留物理出处的身份子项及报告内部名称缺陷。
func planIdentityFamily(input checkpointPlanning) []AuditSubcheck {
	plan := planIdentitySubchecks(input.original, input.unit)
	for _, doc := range input.original {
		if doc.Kind == report {
			plan = append(plan, planReportInternalNames(doc)...)
		}
	}
	return plan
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
