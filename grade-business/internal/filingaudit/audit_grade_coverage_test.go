package filingaudit

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
)

// TestAuditGradeCoverageSeparatesBusinessAndExecution 用途 验证同名报告的等级回执按原件隔离并保留技术缺项。
// 参数 t 为双报告、回执及检查点恢复测试上下文。
// 返回值 无。
func TestAuditGradeCoverageSeparatesBusinessAndExecution(t *testing.T) {
	formDoc := auditFixture(form, "备案表.docx", "定级对象编号：26001")
	first := auditFixture(report, "报告.docx", "定级对象编号：26001")
	second := first
	second.AttachmentID = "another-synthetic-attachment"
	docs := []Document{formDoc, first, second}
	plan := gradeCoveragePlan(docs)
	checked := reviewFinding{Kind: "checked", Field: "compare_business_grade",
		AuditScope: fieldSubcheckScope(first, ""), Source: "grade_obligation", Text: "双方业务信息等级相同",
		Evidence: []Evidence{formDoc.evidenceAt("表三", "第二级"), first.evidenceAt("R14", "第二级")}}
	pending := reviewFinding{Kind: "pending", Field: "business_degree",
		AuditScope: fieldSubcheckScope(first, ""), Source: "grade_obligation", Text: "缺少侵害程度原文"}
	raw, err := json.Marshal(BatchResult{Checks: []Result{{RuleID: "protection_level", Status: "manual",
		findings: []reviewFinding{checked, pending}}}})
	if err != nil {
		t.Fatal(err)
	}
	var restored BatchResult
	if err := json.Unmarshal(raw, &restored); err != nil {
		t.Fatal(err)
	}
	gradeCoverageApply(plan, restored.Checks)
	for _, target := range []struct {
		scope, key, status string
	}{
		{fieldSubcheckScope(first, ""), checked.Field, "checked"},
		{fieldSubcheckScope(first, ""), pending.Field, "insufficient_evidence"},
		{fieldSubcheckScope(first, ""), "business_matrix", "execution_failed"},
		{fieldSubcheckScope(second, ""), checked.Field, "execution_failed"},
	} {
		if !slices.ContainsFunc(plan, func(item AuditSubcheck) bool {
			return item.ScopeKey == target.scope && item.Key == target.key && item.Status == target.status
		}) {
			t.Fatalf("没有按当前原件保存 %s 状态 %s：%+v", target.key, target.status, plan)
		}
	}
	restored.GradeSubchecks = plan
	coverage := AuditCoverage(docs, restored, restored.Checks, false)
	if len(coverage.Subchecks) < len(plan) || !slices.ContainsFunc(coverage.Subchecks, func(item AuditSubcheck) bool {
		return item.Key == pending.Field && strings.Contains(item.Message, "侵害程度")
	}) {
		t.Fatal("发布覆盖时应保留可定位的等级业务待核及其他等级执行结果")
	}
}

// TestGradeCoveragePublishesPartialLoopbackReceipts 用途 验证同批回包漏项时仍发布其他已校验的业务待核。
// 参数 t 为两份真实分组流程使用的合成原件和本地供应商替身。
// 返回值 无。单项执行失败和业务证据不足使用不同的覆盖状态。
func TestGradeCoveragePublishesPartialLoopbackReceipts(t *testing.T) {
	var failSummary atomic.Int32
	var sentGrade atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		response := httptest.NewRecorder()
		r.Body = io.NopCloser(bytes.NewReader(body))
		if err := writeCheckpointFixture(response, r, &failSummary); err != nil {
			t.Error(err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		raw := response.Body.Bytes()
		if bytes.Contains(body, []byte("gradeObligations")) {
			sentGrade.Store(true)
			raw = addPartialGradeFixture(t, raw)
		}
		w.WriteHeader(response.Code)
		_, _ = w.Write(raw)
	}))
	defer server.Close()
	config := defaultDeepSeekConfig()
	config.RequireGradeObligationReceipts = true
	model := newDeepSeek(config, "fixture-key")
	model.endpoint = server.URL
	docs := checkpointDocuments()[:2]
	batch, err := model.AssessBatch(t.Context(), docs, Unit{}, nil)
	if !errors.Is(err, ErrSummaryIncomplete) || !sentGrade.Load() {
		t.Fatalf("应发送等级回执并保留漏项错误，实际 %v", err)
	}
	public := AuditCoverage(docs, batch, batch.Checks, false)
	for field, want := range map[string]string{
		"business_degree": "insufficient_evidence", "business_matrix": "execution_failed",
	} {
		if !slices.ContainsFunc(public.Subchecks, func(item AuditSubcheck) bool {
			return item.Key == field && item.Status == want && item.ScopeKey == fieldSubcheckScope(docs[1], "")
		}) {
			t.Fatalf("实际发布的子项 %s 应标为 %s：%+v", field, want, public.Subchecks)
		}
	}
}

// addPartialGradeFixture 用途 模拟模型只返回一条已结构化的业务待核回执。
// 参数 t、raw 为测试上下文和现有回环模型的响应。
// 返回值 保留原响应外层和通用审核内容，加入明确的等级子项回执。
func addPartialGradeFixture(t *testing.T, raw []byte) []byte {
	var response struct {
		Choices []struct {
			FinishReason string `json:"finish_reason"`
			Message      struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(raw, &response); err != nil || len(response.Choices) != 1 {
		t.Errorf("等级回环响应不可读：%v", err)
		return raw
	}
	var content map[string]json.RawMessage
	choice := &response.Choices[0]
	if err := json.Unmarshal([]byte(choice.Message.Content), &content); err != nil {
		t.Error(err)
		return raw
	}
	content["gradeReceipts"] = json.RawMessage(`[{"id":"business_degree","status":"insufficient_evidence","message":"缺少侵害程度原文"}]`)
	data, err := json.Marshal(content)
	if err != nil {
		t.Error(err)
		return raw
	}
	choice.Message.Content = string(data)
	data, err = json.Marshal(response)
	if err != nil {
		t.Error(err)
		return raw
	}
	return data
}
