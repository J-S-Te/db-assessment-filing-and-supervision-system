package filingaudit

import (
	"context"
	"strings"
	"testing"
)

// TestAssessRuleGroupRetriesMissingRules 验证缺项重试只附加剩余规则说明并递增尝试次数。
func TestAssessRuleGroupRetriesMissingRules(t *testing.T) {
	group := ruleGroup{id: "assets_data", rules: []string{"assets", "carried_data"}}
	var notes []string
	calls := 0
	assess := func(ctx context.Context, _ ruleGroup, rules []Rule) ([]Result, error) {
		calls++
		notes = append(notes, groupRetryNote(ctx))
		if calls == 1 {
			return []Result{{RuleID: "assets", Status: "pass", Message: "ok"}}, nil
		}
		return []Result{{RuleID: "carried_data", Status: "pass", Message: "ok"}}, nil
	}
	got, err := assessRuleGroup(context.Background(), nil, "scope", group, nil, 0, nil, assess)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || calls != 2 {
		t.Fatalf("缺项重试结果不完整：%d 项，%d 次调用", len(got), calls)
	}
	if notes[0] != "" || !strings.Contains(notes[1], "carried_data") || strings.Contains(notes[1], "assets、") {
		t.Fatalf("缺项说明未限定剩余规则：%q", notes)
	}
}
