package filingaudit

import "testing"

// TestRefineTerminalIssuesKeepsDistinctObjects 用途 验证同一规则同一事实主题不会跨定级对象合并。
// 参数 t 为合成多对象终审问题测试上下文。
// 返回值 无。
func TestRefineTerminalIssuesKeepsDistinctObjects(t *testing.T) {
	anchorA := Evidence{AttachmentID: "att-甲", FileName: "甲报告.docx", Location: "第 3 段", Quote: "定级对象名称：甲系统"}
	anchorB := Evidence{AttachmentID: "att-乙", FileName: "乙报告.docx", Location: "第 4 段", Quote: "定级对象名称：乙系统"}
	issues := []Issue{
		{RuleID: "system_information", Kind: "pending", Status: "pending", Source: "deepseek",
			Subject: "26001", Message: "定级对象名称与表二 01 不一致", Evidence: []Evidence{anchorA}},
		{RuleID: "system_information", Kind: "pending", Status: "pending", Source: "deepseek",
			Subject: "26002", Message: "定级对象名称与表二 01 不一致", Evidence: []Evidence{anchorB}},
		{RuleID: "system_information", Kind: "pending", Status: "pending", Source: "summary",
			Subject: "26001", Message: "定级对象名称在报告结论表缺失", Evidence: []Evidence{anchorA}},
	}
	got := refineTerminalIssues(issues)
	if len(got) != 2 {
		t.Fatalf("不同对象的问题必须保留，实际 %d：%+v", len(got), got)
	}
	var bySubject = map[string]Issue{}
	for _, issue := range got {
		bySubject[issue.Subject] = issue
	}
	if _, ok := bySubject["26001"]; !ok {
		t.Fatalf("甲对象问题缺失：%+v", got)
	}
	if _, ok := bySubject["26002"]; !ok {
		t.Fatalf("乙对象问题缺失：%+v", got)
	}
}
