package filingaudit

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

// TestDateRecoveryKeepsIndependentPendingAndOriginalValues 验证仅结清同对象同一日期，与表内及其他日期事项并存。
// 参数 t 为前序日期发现与新取得原件引证的测试上下文。
// 返回值 无。
func TestDateRecoveryKeepsIndependentPendingAndOriginalValues(t *testing.T) {
	const object = "合成发布系统甲"
	const other = "合成发布系统乙"
	const leftQuote = "定级时间：2025年3月5日"
	const rightQuote = "定级日期：2025-03-08"
	const filingQuote = "填表日期：2025-03-05"
	formDoc := auditFixture(form, "日期备案表.docx", "定级对象名称："+object, leftQuote, filingQuote)
	reportDoc := auditFixture(report, "定级报告.docx", "定级对象名称："+object, rightQuote, "投入运行日期：2025年2月3日")
	otherDoc := auditFixture(report, "另一份定级报告.docx", "定级对象名称："+other, "定级日期：待填")
	l, r := aiSource(1, formDoc, formDoc.Lines[1].Location), aiSource(2, reportDoc, reportDoc.Lines[1].Location)
	l.Prompt.Text, r.Prompt.Text = leftQuote, rightQuote
	item := aiItem{RuleID: "classification_date", Status: "conflict", Message: "核对双方的定级日期",
		Evidence: []aiCitation{{l.Prompt.ID, leftQuote}, {r.Prompt.ID, rightQuote}}}
	comparison, err := checkedComparison(item, map[string]preparedSource{l.Prompt.ID: l, r.Prompt.ID: r})
	if err != nil || comparison.Status != "fail" {
		t.Fatalf("合格的双边日期应证实差异：%+v，%v", comparison, err)
	}

	cleared := reviewFinding{Kind: "compare", Field: "form_report_classification_date", Subject: object,
		Text: "系统甲定级时间待比对。", Evidence: []Evidence{reportDoc.evidenceAt(reportDoc.Lines[1].Location, rightQuote)}}
	otherKind := reviewFinding{Kind: "pending", Field: "form_report_commission_date", Subject: object,
		Text: "系统甲投入运行日期待比对。", Evidence: []Evidence{reportDoc.evidenceAt(reportDoc.Lines[2].Location, reportDoc.Lines[2].Text)}}
	otherObject := reviewFinding{Kind: "compare", Field: cleared.Field, Subject: other,
		Text: "系统乙定级时间待比对。", Evidence: []Evidence{otherDoc.evidenceAt(otherDoc.Lines[1].Location, otherDoc.Lines[1].Text)}}
	table := formDoc.evidenceAt(formDoc.Lines[2].Location, filingQuote)
	earlier := Result{RuleID: item.RuleID, Status: "manual", Evidence: []Evidence{table},
		Message:  strings.Join([]string{cleared.Text, otherKind.Text, otherObject.Text}, "\n"),
		findings: []reviewFinding{cleared, otherKind, otherObject}}
	merged := mergeFollowupRule(earlier, comparison)
	merged = preserveInitialChecks([]Result{earlier}, []Result{merged})[0]
	stored, err := json.Marshal(BatchResult{Checks: []Result{merged}})
	var roundtrip BatchResult
	if err != nil || json.Unmarshal(stored, &roundtrip) != nil || len(roundtrip.Checks) != 1 {
		t.Fatalf("应能恢复原件日期及结构化核对：%v", err)
	}
	results := roundtrip.Checks
	preserveIndividualFindings(results, []reviewedDocument{{doc: reportDoc, checks: []Result{earlier}}})
	finalizeFilingResults(results, []preparedSource{l, r})
	merged = results[0]
	if !slices.Contains(merged.Evidence, table) || !slices.Contains(merged.Evidence, comparison.Evidence[0]) ||
		strings.Contains(merged.Message, cleared.Text) ||
		!strings.Contains(merged.Message, otherKind.Text) || !strings.Contains(merged.Message, otherObject.Text) ||
		!slices.ContainsFunc(merged.findings, func(f reviewFinding) bool { return f.Text == otherKind.Text }) ||
		!slices.ContainsFunc(merged.findings, func(f reviewFinding) bool { return f.Text == otherObject.Text }) ||
		slices.ContainsFunc(merged.findings, func(f reviewFinding) bool { return f.Text == cleared.Text }) {
		t.Fatalf("只应结清甲对象定级时间并保留原件实填日期和其余待核：%+v", merged)
	}
	issues := AuditIssues(results, nil)
	if !slices.ContainsFunc(issues, func(issue Issue) bool {
		return issue.Kind == "cross_defect" && issue.Status == "confirmed" &&
			strings.Contains(issue.Message, "2025-03-05") && strings.Contains(issue.Message, "2025-03-08") &&
			slices.Equal(issue.Evidence, comparison.Evidence)
	}) {
		t.Fatalf("终审应单列已有双方原件支持的确定日期差异：%+v", issues)
	}
}

// TestSummaryDateReuseClearsOnlyVerifiedCrossDatePending 验证终审直接使用原件日期也会按口径关闭该对象待核。
// 参数 t 为材料齐全且备案表两个日期仍有明确差异的测试上下文。
// 返回值 无。
func TestSummaryDateReuseClearsOnlyVerifiedCrossDatePending(t *testing.T) {
	files := summaryFindingFixtures()
	formDoc, reportDoc := &files[0].doc, &files[1].doc
	formDoc.Lines = append(formDoc.Lines, Line{Text: "投入运行日期：2024年4月2日", Location: "表二 08"})
	reportDoc.Lines = append(reportDoc.Lines,
		Line{Text: "定级时间：2026年10月23日", Location: "报告定级时间"},
		Line{Text: "投入运行日期：2024年4月2日", Location: "报告投入运行日期"})

	resolved, ok := resolvedSummaryDates(files)
	if !ok || resolved.Status != "fail" {
		t.Fatalf("双边日期已齐全且实际有不一致，应能确定整项日期审核：%+v", resolved)
	}
	const staleText = "同一系统的投入运行日期还待核实"
	files[1].checks = append(files[1].checks, Result{RuleID: resolved.RuleID, Status: "manual",
		findings: []reviewFinding{{Kind: "pending", Field: "form_report_commission_date", Subject: "合成工单系统",
			Text: staleText, Evidence: []Evidence{reportDoc.evidenceAt("报告投入运行日期", "投入运行日期：2024年4月2日")}}}})
	results := []Result{resolved}
	preserveIndividualFindings(results, files)
	issues := AuditIssues(results, nil)
	if slices.ContainsFunc(results[0].findings, func(finding reviewFinding) bool { return finding.Text == staleText }) ||
		!slices.ContainsFunc(issues, func(issue Issue) bool {
			return issue.Kind == "cross_defect" && issue.Status == "confirmed" &&
				strings.Contains(issue.Message, "2026-10-22") && strings.Contains(issue.Message, "2026-10-23")
		}) || !slices.ContainsFunc(issues, func(issue Issue) bool {
		return issue.Field == "filing_form_dates" && issue.Status == "confirmed" &&
			strings.Contains(issue.Message, "2026-10-22") && strings.Contains(issue.Message, "2026-10-21")
	}) {
		t.Fatalf("终审直接核对仍应关掉已有同口径待核，且保留实际的双边日期差异：%+v", results[0])
	}
}

// TestDateSummaryKeepsTableValuesWithoutProviderCitations 验证模型未引用表三时仍给出已证实的实填日期。
// 参数 t 为只返回待核事项的回环终审和报告日期缺失的测试上下文。
// 返回值 无。
func TestDateSummaryKeepsTableValuesWithoutProviderCitations(t *testing.T) {
	const classification = "定级时间：2026年10月22日"
	const filled = "填表日期：2026年10月22日"
	const object = "定级对象名称：合成工单系统"
	formDoc := auditFixture(form, "备案表.docx", object, classification, filled)
	reportDoc := auditFixture(report, "定级报告.docx", object, "正文没有单列定级日期")
	files := []reviewedDocument{
		{doc: formDoc, checks: []Result{{RuleID: "classification_date", Status: "manual", Message: "待核日期"}}},
		{doc: reportDoc, checks: []Result{{RuleID: "classification_date", Status: "manual", Message: "待核报告原件"}}},
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		writeScopedFixture(w, Rules(), false)
	}))
	t.Cleanup(server.Close)
	model := newDeepSeek(defaultDeepSeekConfig(), "fixture-key")
	model.endpoint = server.URL
	results, err := model.summarizeReviews(t.Context(), files, Unit{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	dates := filingRuleResult(t, results, "classification_date")
	left, right := formDoc.evidenceAt(formDoc.Lines[1].Location, classification),
		formDoc.evidenceAt(formDoc.Lines[2].Location, filled)
	if dates.Status != "manual" || !slices.Contains(dates.Evidence, left) || !slices.Contains(dates.Evidence, right) ||
		!strings.Contains(dates.Message, "2026-10-22") || !strings.Contains(dates.Message, "待引用原件核对") {
		t.Fatalf("表三实填日期应保留为原件依据，报告侧仍待核对：%+v", dates)
	}
}
