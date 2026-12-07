package filingaudit

import (
	"slices"
	"testing"
)

// TestNormalizeIssueAttribution 验证越界问题按规则关系约定改挂。
func TestNormalizeIssueAttribution(t *testing.T) {
	tests := []struct {
		name string
		in   Issue
		want string
	}{
		{"资产规则的表五问题", Issue{RuleID: "assets", Message: "表五03与04均未勾选"}, "filing_certificate"},
		{"资产规则的表六问题", Issue{RuleID: "assets", Message: "表六存储位置未填"}, "carried_data"},
		{"等级规则的表六问题", Issue{RuleID: "protection_level", Message: "表六数据级别与矩阵不一致"}, "carried_data"},
		{"责任主体下的信用代码矛盾", Issue{RuleID: "responsible_entity",
			Message: "表一02统一社会信用代码与名录不一致"}, UnitInformationRuleID},
		{"责任主体下的单位名称矛盾", Issue{RuleID: "responsible_entity",
			Message: "单位名称与系统绑定名录不一致"}, UnitInformationRuleID},
		{"责任主体下的日期矛盾", Issue{RuleID: "responsible_entity",
			Message: "投入运行日期与报告落款日期矛盾"}, "classification_date"},
		{"责任主体正常结论不动", Issue{RuleID: "responsible_entity",
			Message: "建设主体与运维主体均可从报告识别"}, "responsible_entity"},
		{"资产规则正常结论不动", Issue{RuleID: "assets", Message: "拓扑图与表二03资产数量一致"}, "assets"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := NormalizeIssueAttribution(test.in).RuleID; got != test.want {
				t.Fatalf("归属 = %q，期望 %q", got, test.want)
			}
		})
	}
}

// TestApplyTableApplicability 验证按等级过滤不适用的表五和表六问题。
func TestApplyTableApplicability(t *testing.T) {
	issues := []Issue{
		{RuleID: "filing_certificate", Message: "表五01附件名称空白", Status: "pending"},
		{RuleID: "filing_certificate", Message: "表五03未勾选且已确认", Status: "confirmed"},
		{RuleID: "carried_data", Message: "表六12未填写存储位置", Status: "pending"},
		{RuleID: "assets", Message: "拓扑图缺少图框", Status: "pending"},
	}
	got := ApplyTableApplicability(issues, 2)
	if len(got) != 3 {
		t.Fatalf("二级应过滤未确认的表五、保留已确认缺陷，实际 = %+v", got)
	}
	if !slices.ContainsFunc(got, func(issue Issue) bool { return issue.Status == "confirmed" }) {
		t.Fatal("已确认的表五缺陷不应被等级过滤丢弃")
	}
	if got := ApplyTableApplicability(issues, 3); len(got) != len(issues) {
		t.Fatalf("三级应保留全部，实际 = %d", len(got))
	}
	if got := ApplyTableApplicability(issues, 0); len(got) != len(issues) {
		t.Fatalf("等级未知时应原样返回，实际 = %d", len(got))
	}
}

// TestFilingLevel 验证等级文本的解析边界。
func TestFilingLevel(t *testing.T) {
	cases := map[string]int{"2": 2, "3": 3, " 4 ": 4, "": 0, "三级": 0, "9": 0}
	for raw, want := range cases {
		if got := FilingLevel(raw); got != want {
			t.Fatalf("FilingLevel(%q) = %d，期望 %d", raw, got, want)
		}
	}
}
