package filingaudit

import (
	"slices"
	"testing"
)

// TestRuleAndGroupCoverageIsConsistent 用途 验证 12 条正式规则在规则组中恰好出现一次且不引用目录外规则。
// 参数 t 为规则目录测试上下文。
// 返回值 无。
func TestRuleAndGroupCoverageIsConsistent(t *testing.T) {
	rules := Rules()
	catalog := make(map[string]Rule, len(rules))
	for _, rule := range rules {
		if rule.ID == "" || rule.Title == "" || rule.Method == "" {
			t.Fatalf("规则目录项缺少标识、标题或方法：%+v", rule)
		}
		if _, exists := catalog[rule.ID]; exists {
			t.Fatalf("规则目录存在重复标识：%s", rule.ID)
		}
		catalog[rule.ID] = rule
	}
	if len(rules) != 12 {
		t.Fatalf("正式规则目录应保持 12 项，实际 %d", len(rules))
	}
	seen := make(map[string]string, len(rules))
	for _, group := range auditRuleGroups {
		if group.id == "" || group.label == "" || len(group.rules) == 0 {
			t.Fatalf("规则组缺少标识、标题或规则：%+v", group)
		}
		for _, ruleID := range group.rules {
			if _, exists := catalog[ruleID]; !exists {
				t.Fatalf("规则组 %s 引用了目录外规则 %s", group.id, ruleID)
			}
			if owner, exists := seen[ruleID]; exists {
				t.Fatalf("规则 %s 同时出现在 %s 和 %s", ruleID, owner, group.id)
			}
			seen[ruleID] = group.id
		}
	}
	for _, rule := range rules {
		if _, exists := seen[rule.ID]; !exists {
			t.Fatalf("规则 %s 未进入任何规则组，分组审核会漏审", rule.ID)
		}
	}
	selected := selectedAuditRuleGroups(nil)
	var ordered []string
	for _, group := range selected {
		ordered = append(ordered, group.rules...)
	}
	want := make([]string, len(rules))
	for index, rule := range rules {
		want[index] = rule.ID
	}
	if !slices.Equal(slices.Sorted(slices.Values(ordered)), slices.Sorted(slices.Values(want))) {
		t.Fatalf("规则组全集与正式目录不一致：%v vs %v", ordered, want)
	}
}

// TestDocumentRulesKeepMaterialScope 用途 验证主材料使用完整规则目录，补充材料不引入规则审核。
// 参数 t 为材料类别测试上下文。
// 返回值 无。
func TestDocumentRulesKeepMaterialScope(t *testing.T) {
	for _, kind := range []string{form, report} {
		if got := documentRules(kind); len(got) != len(catalog) {
			t.Fatalf("%s 应使用完整规则目录，实际 %d", kind, len(got))
		}
	}
	if got := documentRules(ExpertOpinion); got != nil {
		t.Fatalf("补充材料不应进入规则审核：%+v", got)
	}
	if got := documentRules(AuthorizationLetter); got != nil {
		t.Fatalf("委托书不应进入规则审核：%+v", got)
	}
}
