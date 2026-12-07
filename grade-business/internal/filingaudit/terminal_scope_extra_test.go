package filingaudit

import "testing"

// TestSuppressCheckedPendingIssuesKeepsMixedMaterial 用途 验证待核同时含已检查和另一对象材料时不得整体抑制。
// 参数 t 为合成覆盖测试上下文。
// 返回值 无。
func TestSuppressCheckedPendingIssuesKeepsMixedMaterial(t *testing.T) {
	coverage := &Coverage{Subchecks: []AuditSubcheck{
		{RuleID: "protection_level", Key: "final", Title: "备案表与定级报告最终安全保护等级",
			Status:   "checked",
			Evidence: []Evidence{{AttachmentID: "att-甲", Location: "R14", Quote: "最终安全保护等级：第二级"}}},
	}}
	issues := []Issue{
		{RuleID: "protection_level", Status: "pending", Source: "deepseek", Subject: "26002",
			Message: "最终等级待核对，需比较甲、乙两份报告。",
			Evidence: []Evidence{
				{AttachmentID: "att-甲", Location: "R14", Quote: "最终安全保护等级：第二级"},
				{AttachmentID: "att-乙", Location: "R14", Quote: "最终安全保护等级：第三级"},
			}},
	}
	got := suppressCheckedPendingIssues(issues, coverage)
	if len(got) != 1 {
		t.Fatalf("混入另一对象材料时不得抑制：%+v", got)
	}
}

// TestRefineTerminalIssuesKeepsDistinctFields 用途 验证同对象同主题但字段不同的独立缺陷不会合并。
// 参数 t 为合成终审问题测试上下文。
// 返回值 无。
func TestRefineTerminalIssuesKeepsDistinctFields(t *testing.T) {
	anchor := Evidence{AttachmentID: "report", FileName: "乙定级报告.docx", Location: "第 3 段", Quote: "定级对象名称：乙系统"}
	issues := []Issue{
		{RuleID: "system_information", Kind: "pending", Status: "pending", Source: "deepseek", Subject: "26002",
			Field: "system_name_form", Message: "定级对象名称在备案表不一致", Evidence: []Evidence{anchor}},
		{RuleID: "system_information", Kind: "pending", Status: "pending", Source: "deepseek", Subject: "26002",
			Field: "system_name_report", Message: "定级对象名称在报告结论表不一致", Evidence: []Evidence{anchor}},
	}
	got := refineTerminalIssues(issues)
	if len(got) != 2 {
		t.Fatalf("同对象不同字段的独立缺陷必须保留：%+v", got)
	}
}
