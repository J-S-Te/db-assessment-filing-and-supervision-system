package filingaudit

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
)

// TestLongDocumentWithoutInitialCheckStillGetsWindowReview 用途 验证首轮无有效结果的可读长报告仍会补审。
// 参数 t 为短表、长报告和回环模型的测试上下文。
// 返回值 无。
func TestLongDocumentWithoutInitialCheckStillGetsWindowReview(t *testing.T) {
	long := auditFixture(report, "合成长报告.docx", "合成长报告原件")
	for n := range 25 {
		long.Lines = append(long.Lines, Line{Location: fmt.Sprintf("正文第%d段", n+1),
			Text: strings.Repeat("业务说明", 65)})
	}
	long.Lines = append(long.Lines, Line{Location: "正文末段", Text: "承载业务：尾部证据仍须复核"})
	var sawTail atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			Messages []struct{ Content json.RawMessage }
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil || len(request.Messages) < 2 {
			t.Error("模型收到不可解析的请求")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if len(request.Messages) > 2 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		payload := readWindowCoverageFixture(t, request.Messages[1].Content)
		if payload.Window == nil && slices.ContainsFunc(payload.Sources, func(source promptSource) bool {
			return source.Category == report
		}) {
			_, _ = fmt.Fprint(w, `{"choices":[{"finish_reason":"stop","message":{"content":"{\"items\":[]}"}}]}`)
			return
		}
		if payload.Window != nil && slices.ContainsFunc(payload.Sources, func(source promptSource) bool {
			return strings.Contains(source.Text, "尾部证据仍须复核")
		}) {
			sawTail.Store(true)
		}
		writeWindowCoverageFixture(w, payload)
	}))
	defer server.Close()
	model := newDeepSeek(defaultDeepSeekConfig(), "fixture-key")
	model.endpoint = server.URL
	batch := BatchResult{Materials: []MaterialReview{materialOutcome(long, nil, modelIncomplete)}}
	files := []reviewedDocument{{}}
	err := model.reviewDocumentWindows(t.Context(), files, []Document{long}, Unit{},
		func(string, []MaterialReview, int) error { return nil }, &batch, nil)
	if !sawTail.Load() || !slices.ContainsFunc(batch.WindowLedger, func(window WindowReviewCoverage) bool {
		return window.FileName == long.FileName && window.Last == "正文末段"
	}) {
		t.Fatalf("可读取的长报告末段必须进入分段送审和台账，得到 %d 个窗口，错误 %v", len(batch.WindowLedger), err)
	}
}

// TestTerminalPublicationRequiresCoverageForEachWindowDuty 用途 验证缺失的子项不能借另一范围通过。
// 参数 t 为六层对账回执、两份独立原件以及终审输出的测试上下文。
// 返回值 无。
func TestTerminalPublicationRequiresCoverageForEachWindowDuty(t *testing.T) {
	const rule = "protection_level"
	for _, scenario := range []struct {
		name string
		gap  string
		item WindowReviewObligation
	}{
		{"未计划", "尚未进入审核计划", WindowReviewObligation{}},
		{"未发送", "完整原文尚未送审", WindowReviewObligation{Planned: true, PartialContexts: 1}},
		{"未返回", "模型未返回有效条目", WindowReviewObligation{Planned: true, ContextSent: true}},
		{"未验证", "返回条目未通过证据核验", WindowReviewObligation{Planned: true, ContextSent: true, Parsed: true}},
		{"已验证", "", WindowReviewObligation{Planned: true, ContextSent: true, Parsed: true, Verified: true, Outcome: "checked"}},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			ref := Evidence{AttachmentID: "a", ScopeID: "report", Location: "表一", Quote: "第二级"}
			checks := []Result{{RuleID: rule, Status: "pass", Message: "等级一致", Evidence: []Evidence{ref}}}
			item := scenario.item
			item.RuleID, item.SubcheckID, item.ScopeDigest = rule, "business_matrix", "b-business"
			verified := item
			verified.ScopeDigest = "a-business"
			verified.Planned, verified.ContextSent, verified.Parsed, verified.Verified = true, true, true, true
			verified.Outcome = "checked"
			batch := BatchResult{WindowLedger: []WindowReviewCoverage{
				{AttachmentID: "a", ScopeID: "report", First: "表一", Obligations: []WindowReviewObligation{verified}},
				{AttachmentID: "b", ScopeID: "report", First: "表二", Obligations: []WindowReviewObligation{item}},
			}}
			coverage := AuditCoverage(nil, batch, checks, true)
			ReconcileTerminalAuditSummary(checks, coverage, nil)
			gap := slices.ContainsFunc(coverage.Gaps, func(gap CoverageGap) bool {
				return gap.AttachmentID == "b" && gap.Location == "表二" && gap.Kind == GapKindModelIncomplete &&
					gap.SubcheckRuleID == rule && gap.SubcheckKey == "business_matrix" &&
					strings.Contains(gap.Reason, scenario.gap)
			})
			if scenario.gap == "" {
				if gap || checks[0].Status != "pass" {
					t.Fatalf("已完整核验的两个范围仍应通过：%+v，%+v", checks, coverage.Gaps)
				}
				return
			}
			if !gap || checks[0].Status != "manual" ||
				!slices.ContainsFunc(coverage.RuleExecutions, func(result RuleExecution) bool {
					return result.RuleID == rule && result.Status == "execution_failed"
				}) {
				t.Fatalf("首个缺口必须定位到原件或子项，且不得发布通过：%+v，%+v", checks, coverage)
			}
		})
	}
}

// TestWindowPlansMatrixOutsideFinalGradeLocation 用途 验证最终等级位于另一段时仍计划当前等级矩阵。
// 参数 t 为同份报告的矩阵和独立最终等级结论的测试上下文。
// 返回值 无。
func TestWindowPlansMatrixOutsideFinalGradeLocation(t *testing.T) {
	doc := auditFixture(report, "合成矩阵报告.docx", "合法权益", "严重损害", "第二级", "最终安全保护等级：第二级")
	for i, position := range [][2]int{{0, 2}, {2, 0}, {2, 2}} {
		line := &doc.Lines[i]
		line.Location = fmt.Sprintf("矩阵位置%d", i+1)
		line.Matrix = &matrixCell{Table: 1, X: position[0], Y: position[1],
			ActualText: line.Text, DirectFill: "FF0000", physicalTable: 1}
	}
	doc.Lines[3].Location = "结论区表尾"
	model := newDeepSeek(defaultDeepSeekConfig(), "fixture-key")
	model.auditSubcheckPlan = []AuditSubcheck{{RuleID: "protection_level", Key: finalProtectionComparisonField,
		Evidence: []Evidence{doc.evidenceAt("结论区表尾", "最终安全保护等级：第二级")}}}
	meta := reviewWindow{Number: 1, Total: 2, First: doc.Lines[0].Location, Last: doc.Lines[2].Location}
	plan, err := model.planDocumentWindow(t.Context(), doc, doc.Lines[:3], meta, Unit{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.grades) == 0 || !slices.ContainsFunc(plan.tracker.receipts(nil)[0].Obligations,
		func(item WindowReviewObligation) bool {
			return item.RuleID == "protection_level" && item.SubcheckID == "business_matrix" && item.Planned
		}) {
		t.Fatalf("已定位的业务矩阵必须独立进入计划，当前矩阵数 %d", len(plan.grades))
	}
}
