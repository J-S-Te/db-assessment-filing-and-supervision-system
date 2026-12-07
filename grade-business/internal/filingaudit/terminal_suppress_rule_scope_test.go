package filingaudit

import "testing"

// TestSuppressCheckedPendingIssuesKeepsOtherRuleTopic 用途 验证不同规则共用事实主题时不得互相抑制。
// 参数 t 为合成覆盖测试上下文。
// 返回值 无。
func TestSuppressCheckedPendingIssuesKeepsOtherRuleTopic(t *testing.T) {
	coverage := &Coverage{Subchecks: []AuditSubcheck{
		{RuleID: "system_information", Key: "name", Title: "定级对象名称",
			Status:   "checked",
			Evidence: []Evidence{{AttachmentID: "att-甲", Location: "第 2 段", Quote: "定级对象名称：甲系统"}}},
	}}
	issues := []Issue{
		{RuleID: UnitInformationRuleID, Status: "pending", Source: "deepseek", Subject: "26001",
			Message:  "定级对象名称与单位信息待核对。",
			Evidence: []Evidence{{AttachmentID: "att-甲", Location: "第 2 段", Quote: "定级对象名称：甲系统"}}},
	}
	got := suppressCheckedPendingIssues(issues, coverage)
	if len(got) != 1 || got[0].RuleID != UnitInformationRuleID {
		t.Fatalf("不同规则的相同主题不得互相抑制：%+v", got)
	}
}
