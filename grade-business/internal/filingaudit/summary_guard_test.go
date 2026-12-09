package filingaudit

import "testing"

// TestCompleteSummaryRules 用途 验证本地复用不足时补齐目录规则，避免终审被跳过。
func TestCompleteSummaryRules(t *testing.T) {
	reused := []Result{{RuleID: catalog[0].ID}}
	got := completeSummaryRules(nil, reused)
	if len(got) != len(catalog)-1 {
		t.Fatalf("应补齐 %d 条规则，实际 %d", len(catalog)-1, len(got))
	}
	full := make([]Result, 0, len(catalog))
	for _, rule := range catalog {
		full = append(full, Result{RuleID: rule.ID})
	}
	if got := completeSummaryRules(nil, full); len(got) != 0 {
		t.Fatalf("完整复用不应补规则：%+v", got)
	}
}
