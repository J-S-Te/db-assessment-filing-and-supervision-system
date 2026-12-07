package filingaudit

import (
	"context"
	"slices"
	"testing"
)

// TestSettledTerminalRulesDropsLocalRule 用途 验证终审请求排除本地结清规则并把它记入复用集合。
// 参数 t 为规则集合测试上下文。
// 返回值 无。
func TestSettledTerminalRulesDropsLocalRule(t *testing.T) {
	settled := map[string]Result{UnitInformationRuleID: {RuleID: UnitInformationRuleID, Status: "fail",
		Message: "本地单位信息不一致"}}
	ctx := withPrunedRules(context.Background(), settled)
	rules, reused := settledTerminalRules(ctx, Rules(), nil)
	if len(rules) != len(catalog)-1 || slices.ContainsFunc(rules, func(rule Rule) bool { return rule.ID == UnitInformationRuleID }) {
		t.Fatalf("终审规则应排除 unit_information：%+v", rules)
	}
	if len(reused) != 1 || reused[0].RuleID != UnitInformationRuleID || reused[0].Status != "fail" {
		t.Fatalf("本地结论应进入复用集合：%+v", reused)
	}
	plain, plainReused := settledTerminalRules(context.Background(), Rules(), nil)
	if len(plain) != len(catalog) || len(plainReused) != 0 {
		t.Fatalf("未启用剪枝时终审规则应保持完整：%d %d", len(plain), len(plainReused))
	}
}
