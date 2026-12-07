package filingaudit

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// terminalChecks 用途 为一份材料构造规则目录顺序的完整可复核结论。
// 参数 doc 为材料，status 为每条结论状态。
// 返回值 与 documentRules 一一对应的结论。
func terminalChecks(doc Document, status string) []Result {
	rules := documentRules(doc.Kind)
	checks := make([]Result, 0, len(rules))
	for _, rule := range rules {
		checks = append(checks, Result{RuleID: rule.ID, Status: status, Message: "已核对",
			Evidence: []Evidence{doc.evidenceAt(doc.Lines[0].Location, doc.Lines[0].Text)}})
	}
	return checks
}

// TestTerminalCodeMergeRequiresCompleteEvidence 用途 验证纯代码终审只在完整可复核时启用。
// 参数 t 为合成材料测试上下文。
// 返回值 无。
func TestTerminalCodeMergeRequiresCompleteEvidence(t *testing.T) {
	formDoc := auditFixture(form, "合成备案表.docx", "定级对象名称：合成系统")
	reportDoc := auditFixture(report, "合成报告.docx", "定级对象名称：合成系统")
	files := []reviewedDocument{
		{doc: formDoc, checks: terminalChecks(formDoc, "pass")},
		{doc: reportDoc, checks: terminalChecks(reportDoc, "pass")},
	}
	merged, ready := terminalCodeMergeSafe(files, nil)
	if !ready || len(merged) != len(catalog) {
		t.Fatalf("完整材料应允许纯代码终审：ready=%t 规则=%d", ready, len(merged))
	}

	missing := []reviewedDocument{files[0], {doc: reportDoc, checks: files[1].checks[:len(files[1].checks)-1]}}
	if _, ready := terminalCodeMergeSafe(missing, nil); ready {
		t.Fatal("缺少规则回执时不得跳过模型终审")
	}

	noProofChecks := terminalChecks(formDoc, "pass")
	noProofChecks[0].Evidence = nil
	noProof := []reviewedDocument{{doc: formDoc, checks: noProofChecks}, files[1]}
	if _, ready := terminalCodeMergeSafe(noProof, nil); ready {
		t.Fatal("无原件引文的通过结论不得跳过模型终审")
	}

	confirmed := map[string]Result{"object_number": {RuleID: "object_number", Status: "fail", CrossMaterial: true,
		Message:  "备案表与报告编号不一致",
		Evidence: []Evidence{formDoc.evidenceAt(formDoc.Lines[0].Location, formDoc.Lines[0].Text)}}}
	merged, ready = terminalCodeMergeSafe(files, confirmed)
	if !ready || merged[0].RuleID != "object_number" || merged[0].Status != "fail" {
		t.Fatalf("已证实缺陷应保留在纯代码终审结果中：%+v", merged)
	}
}

// TestSummarizeReviewsSkipsModelOnlyWhenSafe 用途 验证开关开启且结论完整时不请求终审，缺项时回退模型。
// 参数 t 为回环终审测试上下文。
// 返回值 无。
func TestSummarizeReviewsSkipsModelOnlyWhenSafe(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		writeScopedFixture(w, nil, false)
	}))
	t.Cleanup(server.Close)
	config, err := readDeepSeekConfig(strings.NewReader("{\"terminal_code_merge\":true}"))
	if err != nil {
		t.Fatal(err)
	}
	model := newDeepSeek(config.DeepSeekConfig, "fixture")
	model.endpoint = server.URL
	formDoc := auditFixture(form, "合成备案表.docx", "定级对象名称：合成系统")
	reportDoc := auditFixture(report, "合成报告.docx", "定级对象名称：合成系统")
	complete := []reviewedDocument{
		{doc: formDoc, checks: terminalChecks(formDoc, "pass")},
		{doc: reportDoc, checks: terminalChecks(reportDoc, "pass")},
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	results, err := model.summarizeReviews(ctx, complete, Unit{}, nil)
	if err != nil || len(results) != len(catalog) {
		t.Fatalf("完整材料应直接代码终审：%v 规则=%d", err, len(results))
	}
	if calls.Load() != 0 {
		t.Fatalf("完整材料不应请求模型终审，实际 %d", calls.Load())
	}

	incomplete := []reviewedDocument{complete[0], {doc: reportDoc, checks: complete[1].checks[:2]}}
	_, _ = model.summarizeReviews(ctx, incomplete, Unit{}, nil)
	if calls.Load() == 0 {
		t.Fatal("结论不完整时应回退模型终审")
	}
}
