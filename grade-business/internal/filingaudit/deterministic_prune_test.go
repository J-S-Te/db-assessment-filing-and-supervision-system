package filingaudit

import (
	"testing"
	"time"
)

// TestLocallyDetermined 验证只有带证据的明确结论才算本地结清。
// 参数 t 为单元测试上下文。
// 返回值 无。
func TestLocallyDetermined(t *testing.T) {
	ref := Evidence{AttachmentID: "form", Location: "第 1 段", Quote: "统一社会信用代码：91330000000000000A"}
	cases := []struct {
		name string
		in   Result
		want bool
	}{
		{"通过且有证据", Result{Status: "pass", Evidence: []Evidence{ref}}, true},
		{"缺陷且有证据", Result{Status: "fail", Evidence: []Evidence{ref}}, true},
		{"待核实不算结清", Result{Status: "manual", Evidence: []Evidence{ref}}, false},
		{"通过但无证据", Result{Status: "pass"}, false},
		{"证据缺少附件", Result{Status: "fail", Evidence: []Evidence{{Quote: "统一社会信用代码"}}}, false},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			if got := locallyDetermined(test.in); got != test.want {
				t.Fatalf("locallyDetermined = %v，期望 %v", got, test.want)
			}
		})
	}
}

// TestPruneCandidatesLocalRule 验证单位信息可本地结清时进入剪枝候选。
// 参数 t 为单元测试上下文。
// 返回值 无。
func TestPruneCandidatesLocalRule(t *testing.T) {
	doc := auditFixture(form, "备案表.doc", "单位名称：台州市统计局", "统一社会信用代码：91330000000000000A",
		"行政区划代码：0576")
	unit := Unit{Name: "台州市统计局", Code: "91330000000000000B"}
	candidates := PruneCandidates([]Document{doc}, unit, time.Date(2026, 12, 6, 0, 0, 0, 0, time.UTC))
	if len(candidates) != 1 || candidates[0].RuleID != UnitInformationRuleID {
		t.Fatalf("单位信息应进入剪枝候选：%+v", candidates)
	}
	if candidates[0].Result.Status != "fail" {
		t.Fatalf("信用代码不一致应判缺陷：%+v", candidates[0].Result)
	}
}

// TestPruneCandidatesSkipsCrossMaterialRules 验证跨材料规则不会进入候选。
// 参数 t 为单元测试上下文。
// 返回值 无。
func TestPruneCandidatesSkipsCrossMaterialRules(t *testing.T) {
	doc := auditFixture(form, "备案表.doc", "单位名称：台州市统计局")
	unit := Unit{Name: "台州市统计局"}
	candidates := PruneCandidates([]Document{doc}, unit, time.Date(2026, 12, 6, 0, 0, 0, 0, time.UTC))
	for _, candidate := range candidates {
		if candidate.RuleID != UnitInformationRuleID {
			t.Fatalf("跨材料规则不应进入候选：%+v", candidate)
		}
	}
}

// TestDeterminedRules 验证只统计带证据的明确结论。
func TestDeterminedRules(t *testing.T) {
	doc := auditFixture(form, "备案表.doc", "单位名称：台州市统计局", "统一社会信用代码：91330000000000000A")
	unit := Unit{Name: "台州市统计局", Code: "91330000000000000B"}
	determined := DeterminedRules([]Document{doc}, unit, time.Date(2026, 12, 6, 0, 0, 0, 0, time.UTC))
	found := false
	for _, rule := range determined {
		if rule == UnitInformationRuleID {
			found = true
		}
	}
	if !found {
		t.Fatalf("单位信息应算本地结清：%v", determined)
	}
}

// TestDeterminedCandidatesKeepsStatus 验证观测清单带出结论状态与证据。
func TestDeterminedCandidatesKeepsStatus(t *testing.T) {
	doc := auditFixture(form, "备案表.doc", "单位名称：台州市统计局", "统一社会信用代码：91330000000000000A")
	unit := Unit{Name: "台州市统计局", Code: "91330000000000000B"}
	for _, candidate := range DeterminedCandidates([]Document{doc}, unit, time.Date(2026, 12, 6, 0, 0, 0, 0, time.UTC)) {
		if candidate.RuleID == UnitInformationRuleID {
			if candidate.Result.Status != "fail" || len(candidate.Result.Evidence) == 0 {
				t.Fatalf("候选应带明确状态与证据：%+v", candidate.Result)
			}
			return
		}
	}
	t.Fatal("单位信息应出现在结清清单")
}

// TestStrictlyPrunable 验证单边通过不达门槛、双边通过与有证据缺陷可达门槛。
func TestStrictlyPrunable(t *testing.T) {
	form := Evidence{AttachmentID: "form", Location: "第 1 段", Quote: "系统名称：甲"}
	report := Evidence{AttachmentID: "report", Location: "第 9 段", Quote: "定级对象名称：甲"}
	cases := []struct {
		name string
		in   Result
		want bool
	}{
		{"双边通过", Result{RuleID: "system_information", Status: "pass", Evidence: []Evidence{form, report}}, true},
		{"单边通过", Result{RuleID: "system_information", Status: "pass", Evidence: []Evidence{form}}, false},
		{"有证据缺陷", Result{RuleID: "responsible_person", Status: "fail", Evidence: []Evidence{form}}, true},
		{"无证据缺陷", Result{RuleID: "responsible_person", Status: "fail"}, false},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			if got := strictlyPrunable(test.in); got != test.want {
				t.Fatalf("strictlyPrunable = %v，期望 %v", got, test.want)
			}
		})
	}
}
