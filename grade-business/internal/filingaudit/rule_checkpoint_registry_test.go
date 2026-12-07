package filingaudit

import "testing"

// TestCheckpointPlannersCoverRules 用途 验证子项计划注册表只引用目录规则，且首批迁移规则可生成计划。
func TestCheckpointPlannersCoverRules(t *testing.T) {
	for ruleID := range ruleCheckpointPlanners {
		if !HasRule(ruleID) {
			t.Fatalf("子项计划引用目录外规则：%s", ruleID)
		}
	}
	for _, ruleID := range []string{"classification_date", UnitInformationRuleID, "object_number", "assets"} {
		if _, ok := ruleCheckpointPlanners[ruleID]; !ok {
			t.Fatalf("首批迁移规则 %s 缺少计划器", ruleID)
		}
	}
	doc := goldenForm("26001", "甲业务系统", "第二级", [4]string{"1个", "0个", "0个", "0个"})
	input := checkpointPlanning{docs: []Document{doc}, original: []Document{doc}, hasMain: true, hasForm: true}
	dates := planRuleCheckpoints("classification_date", input)
	if len(dates) == 0 || dates[0].RuleID != "classification_date" {
		t.Fatalf("日期计划器应返回备案表日期子项：%+v", dates)
	}
	unknown := planRuleCheckpoints("unknown_rule", input)
	if len(unknown) != 0 {
		t.Fatalf("未迁移规则不应生成子项：%+v", unknown)
	}
}

// TestCheckpointFamilyPlannersRegistered 用途 验证 identity/filing 计划族均已登记且未知名称返回空。
func TestCheckpointFamilyPlannersRegistered(t *testing.T) {
	for _, name := range []string{"identity", "filing_detail", "filing_branch", "filing_table"} {
		if _, ok := checkpointFamilyPlanners[name]; !ok {
			t.Fatalf("计划族 %s 未登记", name)
		}
	}
	doc := goldenForm("26001", "甲业务系统", "第二级", [4]string{"1个", "0个", "0个", "0个"})
	input := checkpointPlanning{docs: []Document{doc}, original: []Document{doc}, unit: Unit{}, hasMain: true, hasForm: true}
	if got := planCheckpointFamily("unknown", input); len(got) != 0 {
		t.Fatalf("未知计划族不应生成子项：%+v", got)
	}
	if got, want := planCheckpointFamily("filing_detail", input), planFilingDetailSubchecks([]Document{doc}); len(got) != len(want) {
		t.Fatalf("filing_detail 注册表分派应与直接调用一致：%d vs %d", len(got), len(want))
	}
}

// TestPublishStrategyRegistry 用途 验证问题卡发布策略只引用目录规则且默认走通用发布。
func TestPublishStrategyRegistry(t *testing.T) {
	want := map[string]string{
		UnitInformationRuleID: "unit_selection",
		"assets":              "topology",
		"protection_level":    "matrix",
		carriedDataRuleID:     "flow",
		"filing_certificate":  "certificate",
	}
	for ruleID, strategy := range want {
		if !HasRule(ruleID) {
			t.Fatalf("发布策略引用目录外规则：%s", ruleID)
		}
		if got := publishStrategyFor(ruleID); got != strategy {
			t.Fatalf("规则 %s 发布策略 = %q，期望 %q", ruleID, got, strategy)
		}
	}
	if got := publishStrategyFor("object_number"); got != "" {
		t.Fatalf("无特殊加工的规则应走通用发布：%q", got)
	}
}

// TestTerminalSummaryStrategiesRegistered 用途 验证终审摘要策略只引用目录规则，且无专属策略时返回空。
func TestTerminalSummaryStrategiesRegistered(t *testing.T) {
	for ruleID := range ruleTerminalSummaryStrategies {
		if !HasRule(ruleID) {
			t.Fatalf("终审摘要策略引用目录外规则：%s", ruleID)
		}
	}
	for _, ruleID := range []string{"assets", "classification_date", "business_description", UnitInformationRuleID, "object_number"} {
		if terminalSummaryStrategyFor(ruleID) == nil {
			t.Fatalf("规则 %s 缺少终审摘要策略", ruleID)
		}
	}
	if terminalSummaryStrategyFor("seals") != nil {
		t.Fatal("未登记规则不应有专属策略")
	}
}

// TestIssueScopeResolversRegistered 用途 验证归属解析器只引用目录规则且默认返回空。
func TestIssueScopeResolversRegistered(t *testing.T) {
	for ruleID := range ruleIssueScopeResolvers {
		if !HasRule(ruleID) {
			t.Fatalf("归属解析器引用目录外规则：%s", ruleID)
		}
	}
	if issueScopeResolverFor("assets") == nil || issueScopeResolverFor("seals") != nil {
		t.Fatal("归属解析器登记不符合预期")
	}
	issues := []Issue{{RuleID: "assets", Message: "表六数据不一致"}, {RuleID: "unknown", Message: "x"}}
	if got := NormalizeIssueAttribution(issues[0]); got.RuleID != carriedDataRuleID {
		t.Fatalf("表六事实应改挂承载数据：%+v", got)
	}
	if got := NormalizeIssueAttribution(issues[1]); got.RuleID != "unknown" {
		t.Fatalf("未登记规则不应改挂：%+v", got)
	}
}

// TestFilingIssueComparatorsRegistered 用途 验证事实比较器只引用目录规则且未登记规则返回空。
func TestFilingIssueComparatorsRegistered(t *testing.T) {
	for ruleID := range ruleFilingIssueComparators {
		if !HasRule(ruleID) {
			t.Fatalf("事实比较器引用目录外规则：%s", ruleID)
		}
	}
	if filingIssueComparatorFor("protection_level") == nil || filingIssueComparatorFor("seals") != nil {
		t.Fatal("事实比较器登记不符合预期")
	}
}

// TestRuleDependencyGraph 用途 验证依赖图只引用目录规则、无自依赖且无环。
func TestRuleDependencyGraph(t *testing.T) {
	for ruleID, deps := range ruleDependencyGraph {
		if !HasRule(ruleID) {
			t.Fatalf("依赖图引用目录外规则：%s", ruleID)
		}
		for _, dep := range deps {
			if dep == ruleID {
				t.Fatalf("规则 %s 自依赖", ruleID)
			}
			if !HasRule(dep) {
				t.Fatalf("规则 %s 依赖目录外规则：%s", ruleID, dep)
			}
		}
	}
	state := make(map[string]int, len(ruleDependencyGraph))
	var visit func(string) bool
	visit = func(ruleID string) bool {
		switch state[ruleID] {
		case 1:
			return false
		case 2:
			return true
		}
		state[ruleID] = 1
		for _, dep := range ruleDependenciesFor(ruleID) {
			if !visit(dep) {
				return false
			}
		}
		state[ruleID] = 2
		return true
	}
	for ruleID := range ruleDependencyGraph {
		if !visit(ruleID) {
			t.Fatalf("依赖图存在环：%s", ruleID)
		}
	}
}
