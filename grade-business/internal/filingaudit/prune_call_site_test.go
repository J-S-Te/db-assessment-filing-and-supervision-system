package filingaudit

import "testing"

// TestCallSitePrunableKeepsCrossMaterialRules 用途 验证调用前剪枝门槛不收跨材料规则，即使严格门槛已通过。
// 参数 t 为规则结论测试上下文。
// 返回值 无。
func TestCallSitePrunableKeepsCrossMaterialRules(t *testing.T) {
	form := Evidence{AttachmentID: "form", Location: "第 1 段", Quote: "系统名称：甲"}
	report := Evidence{AttachmentID: "report", Location: "第 9 段", Quote: "定级对象名称：甲"}
	cross := Result{RuleID: "system_information", Status: "pass", Evidence: []Evidence{form, report}}
	if !strictlyPrunable(cross) {
		t.Fatal("上游严格门槛应接受双边证据的跨材料通过")
	}
	if callSitePrunable(cross) {
		t.Fatal("调用前剪枝不得跳过跨材料规则的模型复核")
	}
	local := Result{RuleID: UnitInformationRuleID, Status: "pass", Evidence: []Evidence{form, report}}
	if !callSitePrunable(local) {
		t.Fatal("本地确定性规则的双边通过应允许剪枝")
	}
	fail := Result{RuleID: UnitInformationRuleID, Status: "fail", Evidence: []Evidence{form}}
	if !callSitePrunable(fail) {
		t.Fatal("本地确定性规则的带据缺陷应允许剪枝")
	}
	single := Result{RuleID: UnitInformationRuleID, Status: "pass", Evidence: []Evidence{form}}
	if callSitePrunable(single) {
		t.Fatal("单边通过不应允许剪枝")
	}
}
