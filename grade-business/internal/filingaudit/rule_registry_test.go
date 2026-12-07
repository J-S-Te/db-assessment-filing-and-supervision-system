package filingaudit

import "testing"

// TestRuleRegistryEntriesAreConsistent 用途 验证注册表覆盖全部目录规则且与分组、材料范围及求值分派一致。
// 参数 t 为规则注册表测试上下文。
// 返回值 无。
func TestRuleRegistryEntriesAreConsistent(t *testing.T) {
	if len(ruleRegistry) != len(catalog) {
		t.Fatalf("注册表应覆盖 %d 条规则，实际 %d", len(catalog), len(ruleRegistry))
	}
	seen := make(map[string]bool, len(ruleRegistry))
	for _, entry := range ruleRegistry {
		if seen[entry.ID] {
			t.Fatalf("注册表重复规则：%s", entry.ID)
		}
		seen[entry.ID] = true
		if !HasRule(entry.ID) {
			t.Fatalf("注册表引用目录外规则：%s", entry.ID)
		}
		grouped := false
		for _, group := range auditRuleGroups {
			if group.id == entry.Group && slicesContainsString(group.rules, entry.ID) {
				grouped = true
			}
		}
		if !grouped {
			t.Fatalf("规则 %s 的分组 %s 与 auditRuleGroups 不一致", entry.ID, entry.Group)
		}
		if entry.Local == nil || ruleEvaluators[entry.ID] == nil {
			t.Fatalf("规则 %s 未接入本地求值", entry.ID)
		}
		for _, material := range entry.Materials {
			if material != form && material != report {
				t.Fatalf("规则 %s 材料范围非法：%s", entry.ID, material)
			}
		}
	}
	for _, rule := range catalog {
		if !seen[rule.ID] {
			t.Fatalf("规则 %s 未登记注册表", rule.ID)
		}
		if _, ok := ruleRegistrationFor(rule.ID); !ok {
			t.Fatalf("规则 %s 无法按标识读取", rule.ID)
		}
	}
}

// TestTerminalStrategyRegistry 用途 验证每条规则都有终审策略，日期规则为本地复用。
func TestTerminalStrategyRegistry(t *testing.T) {
	for _, entry := range ruleRegistry {
		if entry.Terminal == "" {
			t.Fatalf("规则 %s 缺少终审策略", entry.ID)
		}
	}
	if got := terminalStrategyFor("classification_date"); got != "local_date" {
		t.Fatalf("日期规则终审策略 = %q", got)
	}
	if got := terminalStrategyFor("protection_level"); got != "semantic" {
		t.Fatalf("保护等级规则终审策略 = %q", got)
	}
	if got := terminalStrategyFor("unknown_rule"); got != "semantic" {
		t.Fatalf("未登记规则应按语义终审：%q", got)
	}
}
