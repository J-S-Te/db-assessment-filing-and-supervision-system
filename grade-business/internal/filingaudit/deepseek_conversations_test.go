package filingaudit

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

// TestDeepSeekReportConversationUsesVerifiedForm 用途为验证定级报告的第二轮接收备案表原文依据及本会话历史。
// 参数 t 为合成材料与本地上游替身的测试上下文。
// 返回值 无。
func TestDeepSeekReportConversationUsesVerifiedForm(t *testing.T) {
	var followups atomic.Int32
	var failSummary atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
			return
		}
		if !bytes.Contains(raw, []byte(`\"stage\":\"cross_check\"`)) {
			r.Body = io.NopCloser(bytes.NewReader(raw))
			if err := writeCheckpointFixture(w, r, &failSummary); err != nil {
				t.Error(err)
			}
			return
		}
		if followups.Add(1) == 1 {
			fmt.Fprint(w, `{"choices":[{"finish_reason":"stop","message":{"content":"   "}}]}`)
			return
		}
		assertReportFollowup(t, w, raw)
	}))
	defer server.Close()
	model := newDeepSeek(defaultDeepSeekConfig(), "fixture-key")
	model.endpoint = server.URL
	result, err := model.AssessBatch(t.Context(), checkpointDocuments(), Unit{}, nil)
	if err != nil || followups.Load() != 2 || len(result.Checks) != len(Rules()) {
		t.Fatalf("跨材料会话调用 %d 次，最终规则 %d 项，错误 %v", followups.Load(), len(result.Checks), err)
	}
}

// assertReportFollowup 用途为核对报告续审请求并写入合成结果。
// 参数 t、w、raw 为测试上下文、模型响应和续审批次请求。
// 返回值 无。
func assertReportFollowup(t *testing.T, w http.ResponseWriter, raw []byte) {
	t.Helper()
	var input completionInput
	if err := json.Unmarshal(raw, &input); err != nil || len(input.Messages) != 4 {
		t.Errorf("续审历史不完整：%v", err)
		return
	}
	last, ok := input.Messages[3].Content.(string)
	if input.Messages[2].Role != "assistant" || !ok || !strings.Contains(last, "formReviews") ||
		!strings.Contains(last, "合成备案表.docx") || !strings.Contains(last, "formFacts") ||
		!strings.Contains(last, "定级对象编号") {
		t.Errorf("第二轮缺少已校验的表单核验和原文引用")
	}
	items := make([]aiItem, 0, len(Rules()))
	for _, rule := range Rules() {
		items = append(items, aiItem{RuleID: rule.ID, Status: "manual", Message: "仍需核对"})
	}
	body, _ := json.Marshal(map[string]any{"items": items, "comparisons": unresolvedComparisonFixtures(Rules())})
	fmt.Fprintf(w, `{"choices":[{"finish_reason":"stop","message":{"content":%q}}]}`, body)
}

// TestCrossMaterialConflictRequiresBothOriginals 用途为拒绝仅凭单件或图像观察生成的跨材料矛盾。
// 参数 t 提供双方有固定来源的合成证据。
// 返回值 无。
func TestCrossMaterialConflictRequiresBothOriginals(t *testing.T) {
	docs := checkpointDocuments()
	formSource := aiSource(1, docs[0], "第 1 段")
	formSource.Prompt.Text = "合成系统甲"
	reportSource := aiSource(2, docs[1], "第 1 段")
	reportSource.Prompt.Text = "合成系统乙"
	index := map[string]preparedSource{"FS1": formSource, "S2": reportSource}
	claim := aiItem{RuleID: SystemInformationRuleID, Status: "conflict", Message: "同一对象名称不一致",
		Evidence: []aiCitation{{"S2", "合成系统乙"}}}
	check, err := checkedComparison(claim, index)
	if err != nil || check.Status != "manual" || check.CrossMaterial {
		t.Fatalf("单边证据应为待复核：%+v，%v", check, err)
	}
	claim.Evidence = append(claim.Evidence, aiCitation{"FS1", "合成系统甲"})
	check, err = checkedComparison(claim, index)
	if err != nil || check.Status != "fail" || !check.CrossMaterial || len(check.Evidence) != 2 {
		t.Fatalf("需要保留两侧原文：%+v，%v", check, err)
	}
	formSource.Ref.Kind = "image"
	index["FS1"] = formSource
	check, err = checkedComparison(claim, index)
	if err != nil || check.Status != "manual" || check.CrossMaterial {
		t.Fatalf("图像观察不应充当跨材料文字依据：%+v，%v", check, err)
	}
}

// TestDeepSeekRetriesTruncatedReportOnly 用途为复现定级报告首轮输出截断并验证只补跑该请求。
// 参数 t 为本地模型和两份合成原件的测试上下文。
// 返回值 无。
func TestDeepSeekRetriesTruncatedReportOnly(t *testing.T) {
	var reportCalls, formCalls, failSummary atomic.Int32
	var firstLimit atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
			return
		}
		var request completionInput
		if err := json.Unmarshal(raw, &request); err != nil {
			t.Error(err)
			return
		}
		independent := len(request.Messages) == 2 && !bytes.Contains(raw, []byte("fileReviews"))
		if independent && bytes.Contains(raw, []byte("合成定级报告.docx")) {
			if reportCalls.Add(1) == 1 {
				firstLimit.Store(int32(request.MaxTokens))
				fmt.Fprint(w, `{"choices":[{"finish_reason":"length","message":{"content":""}}]}`)
				return
			}
			if request.MaxTokens <= int(firstLimit.Load()) {
				t.Error("定级报告重试应提高本阶段的输出额度")
			}
		}
		if independent && bytes.Contains(raw, []byte("合成备案表.docx")) {
			formCalls.Add(1)
		}
		r.Body = io.NopCloser(bytes.NewReader(raw))
		if err := writeCheckpointFixture(w, r, &failSummary); err != nil {
			t.Error(err)
		}
	}))
	defer server.Close()
	model := newDeepSeek(defaultDeepSeekConfig(), "fixture-key")
	model.endpoint = server.URL
	batch, err := model.AssessBatch(t.Context(), checkpointDocuments(), Unit{}, nil)
	if err != nil || reportCalls.Load() != 2 || formCalls.Load() != 1 || len(batch.Checks) != len(Rules()) {
		t.Fatalf("报告请求 %d 次，表单请求 %d 次，终审 %d 项，错误 %v",
			reportCalls.Load(), formCalls.Load(), len(batch.Checks), err)
	}
}
