package filingaudit

import "testing"

// TestSelectedAuditRuleGroupsKeepsUnassignedRule 用途 验证目录新增但未登记分组的规则仍有兜底审核范围。
// 参数 t 为规则组测试上下文。
// 返回值 无。
func TestSelectedAuditRuleGroupsKeepsUnassignedRule(t *testing.T) {
	if groups := selectedAuditRuleGroups(nil); len(groups) != len(auditRuleGroups) {
		t.Fatalf("完整目录不应产生兜底组，实际 %d 组", len(groups))
	}
	future := Rule{ID: "future_rule", Title: "未来规则", Method: "核对未来事项"}
	groups := selectedAuditRuleGroups([]Rule{future})
	if len(groups) != 1 || groups[0].id != "unassigned" ||
		len(groups[0].rules) != 1 || groups[0].rules[0] != "future_rule" {
		t.Fatalf("未分组规则应进入兜底组：%+v", groups)
	}
	// 已登记分组仍按原规则范围返回，不与兜底组合并。
	first := auditRuleGroups[0]
	groups = selectedAuditRuleGroups(first.selectedRules())
	if len(groups) != 1 || groups[0].id != first.id {
		t.Fatalf("已登记分组不应被兜底组替代：%+v", groups)
	}
}
