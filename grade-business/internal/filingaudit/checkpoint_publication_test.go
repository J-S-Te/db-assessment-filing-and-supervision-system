package filingaudit

import (
	"slices"
	"testing"
)

// TestCheckpointPublicationSettlesSameRowOnly 用途 核对同检查点的四种状态只保留优先结果。
// 参数 t 为同附件不同表行和同编号不同附件的测试上下文。
// 返回值 无。
func TestCheckpointPublicationSettlesSameRowOnly(t *testing.T) {
	const rule, field = UnitInformationRuleID, unitCreditField
	const firstRow, secondRow = "第 2 段", "第 6 段"
	a := Document{AttachmentID: "a", FileName: "a.docx", Kind: form}
	b := Document{AttachmentID: "b", FileName: "b.docx", Kind: form}
	first := a.evidenceAt(firstRow, "可核值甲")
	second := a.evidenceAt(secondRow, "可核值乙")
	other := b.evidenceAt(firstRow, "可核值丙")
	coverage := &Coverage{Status: "partial", Subchecks: []AuditSubcheck{
		{RuleID: rule, Key: field, ScopeKey: "row1", Status: "insufficient_evidence", Message: "等待名录", Evidence: []Evidence{first}},
		{RuleID: rule, Key: field, ScopeKey: "row1", Status: "not_applicable", Message: "此项不适用", Evidence: []Evidence{first}},
		{RuleID: rule, Key: field, ScopeKey: "row1", Status: "checked", Message: "明确通过", Evidence: []Evidence{first}},
		{RuleID: rule, Key: field, ScopeKey: "row1", Status: "issue_found", Message: "实填和名录不同", Evidence: []Evidence{first}},
		{RuleID: rule, Key: field, ScopeKey: "row2", Status: "insufficient_evidence", Message: "另一行待核", Evidence: []Evidence{second}},
		{RuleID: rule, Key: field, ScopeKey: "row1", Status: "insufficient_evidence", Message: "另一对象待核", Evidence: []Evidence{other}},
	}, Gaps: []CoverageGap{
		{AttachmentID: a.AttachmentID, FileName: a.FileName, SubcheckRuleID: rule, SubcheckKey: field, SubcheckScopeKey: "row1", Reason: "第一行无需再次待核"},
		{AttachmentID: a.AttachmentID, FileName: a.FileName, SubcheckRuleID: rule, SubcheckKey: field, SubcheckScopeKey: "row2", Reason: "第二行待核"},
	}}
	checks := []Result{{RuleID: rule, Status: "fail", findings: []reviewFinding{
		{Field: field, Kind: "defect", Text: "实填和名录不同", Evidence: []Evidence{first}},
		{Field: field, Kind: "defect", Text: "实填还有独立格式错误", Evidence: []Evidence{first}},
		{Field: field, Kind: "pending", Text: "第一行已经定位不应另外待核", Evidence: []Evidence{first}},
	}}}
	issues := PublishTerminalAuditIssues(checks, coverage, []Document{a, b})
	if len(coverage.Subchecks) != 3 || coverage.Subchecks[0].Status != "issue_found" || len(coverage.Gaps) != 1 ||
		coverage.Gaps[0].SubcheckScopeKey != "row2" {
		t.Fatalf("应保留已证实的首行缺陷和其他范围待核: %+v", coverage)
	}
	if got := slices.DeleteFunc(issues, func(issue Issue) bool { return issue.Source == "coverage" }); len(got) != 2 ||
		got[0].Status != "confirmed" || got[1].Status != "confirmed" {
		t.Fatalf("同格独立缺陷都应保留，不能重复发布待核: %+v", got)
	}
}

// TestCheckpointPublicationKeepsIndependentManualRows 用途 覆盖通过、不适用、待核及同主题异行的隔离。
// 参数 t 为有三个登记位置的报告和历史摘要测试上下文。
// 返回值 无。
func TestCheckpointPublicationKeepsIndependentManualRows(t *testing.T) {
	const rule, field = "protection_level", "final_level"
	doc := Document{AttachmentID: "report", FileName: "定级报告.docx", Kind: report}
	first := doc.evidenceAt("第 2 段", "最终安全保护等级：第二级")
	second := doc.evidenceAt("第 6 段", "最终安全保护等级待查")
	third := doc.evidenceAt("第 10 段", "独立等级适用审批")
	coverage := &Coverage{Status: "partial", Subchecks: []AuditSubcheck{
		{RuleID: rule, Key: field, ScopeKey: "row1", Status: "not_applicable", Evidence: []Evidence{first}},
		{RuleID: rule, Key: field, ScopeKey: "row1", Status: "checked",
			Title: "最终安全保护等级", Evidence: []Evidence{first}},
		{RuleID: rule, Key: field, ScopeKey: "row3", Status: "insufficient_evidence", Evidence: []Evidence{third}},
		{RuleID: rule, Key: field, ScopeKey: "row3", Status: "not_applicable", Evidence: []Evidence{third}},
	}}
	checks := []Result{{RuleID: rule, Status: "manual", findings: []reviewFinding{
		{Kind: "pending", Field: field, Text: "首行重复查验", Evidence: []Evidence{first}},
		{Kind: "pending", Text: "第 6 段未见最终安全保护等级，需要再次核对。", Evidence: []Evidence{second}},
		{Kind: "pending", Field: field, Text: "同一不适用位置无需再查", Evidence: []Evidence{third}},
		{Kind: "pending", Field: field, CheckKey: "independent_grade", Text: "同一原文用于其他等级职责", Evidence: []Evidence{first}},
	}}}
	issues := PublishTerminalAuditIssues(checks, coverage, []Document{doc})
	if len(coverage.Subchecks) != 2 || coverage.Subchecks[0].Status != "checked" ||
		coverage.Subchecks[1].Status != "not_applicable" || len(issues) != 2 ||
		issues[0].Evidence[0] != second || issues[1].CheckKey != "independent_grade" {
		t.Fatalf("应分别保留独立位置与检查点，结清首行和第三行: issues=%+v coverage=%+v", issues, coverage)
	}
}
