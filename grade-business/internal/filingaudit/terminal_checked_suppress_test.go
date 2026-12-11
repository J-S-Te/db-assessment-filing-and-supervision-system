package filingaudit

import "testing"

// TestSuppressCheckedPendingIssues 验证已检查回执覆盖的待核事项被抑制。
// 参数 t 为单元测试上下文。
// 返回值 无。
func TestSuppressCheckedPendingIssues(t *testing.T) {
	coverage := &Coverage{Subchecks: []AuditSubcheck{
		{RuleID: "protection_level", Key: "final", Title: "备案表与定级报告最终安全保护等级", Status: "checked"},
		{RuleID: "responsible_person", Key: "person", Title: "表一 06、08、10 联系人与报告 R05 主管人员姓名", Status: "checked"},
		{RuleID: "classification_date", Key: "dates", Title: "表与报告的定级时间", Status: "insufficient_evidence"},
	}}
	issues := []Issue{
		{RuleID: "protection_level", Status: "pending", Source: "deepseek",
			Message: "未见本定级对象最终等级及分项等级，需核对表三03与报告R14。"},
		{RuleID: "responsible_person", Status: "pending", Source: "deepseek",
			Message: "待调阅定级报告 R05 和表一第 06、08、10 栏，核对直接负责的主管人员姓名是否与任一栏姓名相同。"},
		{RuleID: "classification_date", Status: "pending", Source: "deepseek",
			Message: "需核对定级时间与填表日期是否为同一公历日期。"},
		{RuleID: "protection_level", Status: "confirmed", Source: "deepseek",
			Message: "最终等级与报告不一致"},
		{RuleID: "responsible_person", Status: "pending", Source: "human",
			Message: "待调阅定级报告 R05 姓名"},
	}
	got := suppressCheckedPendingIssues(issues, coverage)
	if len(got) != 3 {
		t.Fatalf("应保留 3 条（证据不足、明确缺陷、人工意见），实际 %d：%+v", len(got), got)
	}
}

// TestCheckedSubcheckTopic 验证子项标题到事实主题的映射。
// 参数 t 为单元测试上下文。
// 返回值 无。
func TestCheckedSubcheckTopic(t *testing.T) {
	cases := map[string]string{
		"备案表与定级报告最终安全保护等级":              "final_grade",
		"表一 06、08、10 联系人与报告 R05 主管人员姓名": "person_name",
		"备案表定级时间与填表日期":                  "form_dates",
		"表二 01 与定级报告 R14 的定级对象名称":       "object_name",
		"拓扑资产数量的核验范围":                   "",
		"表五 二级系统适用性":                    "table5_applicability",
	}
	for title, want := range cases {
		got := checkedSubcheckTopic(AuditSubcheck{Title: title})
		if got != want {
			t.Fatalf("%q 主题 = %q，期望 %q", title, got, want)
		}
	}
}
