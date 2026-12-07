package filingaudit

import "testing"

// TestIssueStableKeyIgnoresWording 验证同一事实换措辞后稳定身份不变。
func TestIssueStableKeyIgnoresWording(t *testing.T) {
	evidence := []Evidence{{AttachmentID: "att-1", Location: "第 3 段", Quote: "盖章状态：未盖章"}}
	first := Issue{ID: "old", RuleID: "seals", Field: "seal", Place: "定级报告", Kind: "defect", Message: "原件明确记载存在未盖章材料。", Evidence: evidence}
	second := Issue{ID: "new", RuleID: "seals", Field: "seal", Place: "定级报告", Kind: "defect", Message: "报告缺少盖章，请补充。", Evidence: evidence}
	if IssueStableKey(first) != IssueStableKey(second) {
		t.Fatal("同一规则、字段和原件位置换措辞后稳定身份应不变")
	}
	second.Evidence = []Evidence{{AttachmentID: "att-1", Location: "第 9 段", Quote: "盖章状态：未盖章"}}
	if IssueStableKey(first) == IssueStableKey(second) {
		t.Fatal("不同原件位置应改变稳定身份")
	}
}

// TestMatchIssueDecisionsUsesStableKey 验证问题标识随措辞变化时仍沿用人工决定。
func TestMatchIssueDecisionsUsesStableKey(t *testing.T) {
	evidence := []Evidence{{AttachmentID: "att-1", Location: "第 3 段"}}
	oldIssue := Issue{ID: "old-id", RuleID: "seals", Field: "seal", Kind: "defect", Message: "旧说明", Evidence: evidence}
	newIssue := Issue{ID: "new-id", RuleID: "seals", Field: "seal", Kind: "defect", Message: "新说明", Evidence: evidence}
	got := MatchIssueDecisions([]Issue{oldIssue}, []Issue{newIssue}, map[string]bool{"old-id": true})
	if got["old-id"] != "new-id" {
		t.Fatalf("稳定身份未映射到新问题：%v", got)
	}
	exact := MatchIssueDecisions([]Issue{oldIssue}, []Issue{oldIssue}, map[string]bool{"old-id": true})
	if exact["old-id"] != "old-id" {
		t.Fatalf("精确标识应优先映射：%v", exact)
	}
}

// TestMatchIssueDecisionsSkipsAmbiguousKeys 验证同键多问题时不猜测决定归属。
func TestMatchIssueDecisionsSkipsAmbiguousKeys(t *testing.T) {
	evidence := []Evidence{{AttachmentID: "att-1", Location: "第 3 段"}}
	oldIssue := Issue{ID: "old-id", RuleID: "seals", Field: "seal", Kind: "defect", Evidence: evidence}
	firstNew := Issue{ID: "new-a", RuleID: "seals", Field: "seal", Kind: "defect", Evidence: evidence}
	secondNew := Issue{ID: "new-b", RuleID: "seals", Field: "seal", Kind: "defect", Evidence: evidence}
	if got := MatchIssueDecisions([]Issue{oldIssue}, []Issue{firstNew, secondNew}, map[string]bool{"old-id": true}); len(got) != 0 {
		t.Fatalf("同键多问题不应迁移：%v", got)
	}
}
