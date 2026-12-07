package filingaudit

import "testing"

// TestRulesForPending 验证 rules 与待核动作同步过滤。
func TestRulesForPending(t *testing.T) {
	rules := []Rule{{ID: "protection_level"}, {ID: "assets"}}
	got := rulesForPending(rules, []ModelPendingCheck{{RuleID: "assets", CheckKey: "assets"}})
	if len(got) != 1 || got[0].ID != "assets" {
		t.Fatalf("只应保留有待核动作的规则：%+v", got)
	}
}

// TestPutRuleResultsKeepsProvenFail 验证已证实失败不被后续 manual 覆盖。
func TestPutRuleResultsKeepsProvenFail(t *testing.T) {
	destination := map[string]Result{"assets": {RuleID: "assets", Status: "fail", Message: "已证实",
		Evidence: []Evidence{{AttachmentID: "a", Location: "R02", Quote: "资产缺失"}}}}
	putRuleResults(destination, []Result{{RuleID: "assets", Status: "manual", Message: "空窗口"}})
	if destination["assets"].Status != "fail" {
		t.Fatalf("已证实失败被覆盖：%+v", destination["assets"])
	}
}

// TestFilterWindowRulesKeepsOtherRules 验证只剔除保护等级，不误删其他规则。
func TestFilterWindowRulesKeepsOtherRules(t *testing.T) {
	source := preparedSource{Prompt: promptSource{ID: "S1", Category: form}, Ref: Evidence{AttachmentID: "a", Location: "表五"}}
	model := &DeepSeek{auditSubcheckPlan: []AuditSubcheck{{RuleID: "protection_level", target: Evidence{AttachmentID: "a", Location: "表三"}}}}
	got := model.filterWindowRules([]Rule{{ID: "object_number"}, {ID: "protection_level"}}, []preparedSource{source})
	if len(got) != 1 || got[0].ID != "object_number" {
		t.Fatalf("窗口应只保留非保护等级规则：%+v", got)
	}
}
