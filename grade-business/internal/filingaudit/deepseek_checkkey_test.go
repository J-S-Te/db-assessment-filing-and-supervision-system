package filingaudit

import (
	"strings"
	"testing"
)

// TestValidateScopedItemsAggregatesCheckKeys 验证同一规则多个检查点聚合为一条规则结论。
func TestValidateScopedItemsAggregatesCheckKeys(t *testing.T) {
	raw := []byte(`{"items":[
		{"ruleId":"unit_information","checkKey":"unit_information.a","status":"manual","message":"检查点A"},
		{"ruleId":"unit_information","checkKey":"unit_information.b","status":"manual","message":"检查点B"}
	]}`)
	got, err := validateScopedItems(raw, nil, []Rule{{ID: UnitInformationRuleID}})
	if err != nil || len(got) != 1 {
		t.Fatalf("多检查点应聚合为一条规则结论：%+v %v", got, err)
	}
	if !strings.Contains(got[0].Message, "检查点A") || !strings.Contains(got[0].Message, "检查点B") {
		t.Fatalf("聚合后丢失检查点：%+v", got[0])
	}
}

// TestValidateExpectedCheckKeys 验证缺失、越界和完全一致三种集合结果。
func TestValidateExpectedCheckKeys(t *testing.T) {
	expected := []string{"unit_information.a", "unit_information.b"}
	full := []Result{{RuleID: UnitInformationRuleID, CheckKeys: expected}}
	if err := validateExpectedCheckKeys(full, expected); err != nil {
		t.Fatalf("完整集合应通过：%v", err)
	}
	missing := []Result{{RuleID: UnitInformationRuleID, CheckKeys: expected[:1]}}
	if err := validateExpectedCheckKeys(missing, expected); err != modelIncomplete {
		t.Fatalf("缺项应为 incomplete，实际 %v", err)
	}
	extra := []Result{{RuleID: UnitInformationRuleID, CheckKeys: append(expected, "unit_information.c")}}
	if err := validateExpectedCheckKeys(extra, expected); err != modelInvalid {
		t.Fatalf("越界应为 invalid，实际 %v", err)
	}
}
