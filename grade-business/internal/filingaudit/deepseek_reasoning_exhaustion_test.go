package filingaudit

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

// TestDeepSeekResumesReasoningOnlyTruncatedReportGroups 用途 验证报告首轮耗尽额度后按规则分组并可续审。
// 参数 t 为合成报告、备案表和本机模型替身的测试上下文。
// 返回值 无。
func TestDeepSeekResumesReasoningOnlyTruncatedReportGroups(t *testing.T) {
	docs := checkpointDocuments()[:2]
	var wholeCalls, groupCalls, businessCalls, failSummary atomic.Int32
	wantEffort := map[string]string{
		"identity": "low", "business": "high", "protection": "max",
		"assets_data": "high", "filing_materials": "high",
	}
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
		group, scoped := readGroupFixture(t, raw)
		independent := len(request.Messages) == 2 && !bytes.Contains(raw, []byte("fileReviews"))
		if independent && scoped && group.Stage == "" {
			groupCalls.Add(1)
			if len(group.Rules) == 0 || len(group.Rules) >= len(Rules()) || len(group.Sources) == 0 ||
				wantEffort[group.RuleGroup] != request.ReasoningEffort || request.MaxTokens != 16384 {
				t.Errorf("分组请求范围、档位或额度不符：%s / %d / %s / %d",
					group.RuleGroup, len(group.Rules), request.ReasoningEffort, request.MaxTokens)
			}
			for _, source := range group.Sources {
				if source.Category != report || source.File != docs[1].FileName {
					t.Error("定级报告分组收到非本件来源")
				}
			}
			if group.RuleGroup == "business" && businessCalls.Add(1) == 1 {
				w.WriteHeader(http.StatusGatewayTimeout)
				return
			}
			writeScopedFixture(w, group.Rules, false)
			return
		}
		if independent && bytes.Contains(raw, []byte(docs[1].FileName)) {
			if wholeCalls.Add(1) == 1 {
				if len(group.Rules) != len(Rules()) || request.ReasoningEffort != "high" ||
					request.MaxTokens != 16384 {
					t.Error("报告首轮应沿用整件规则、推理档位和输出额度")
				}
				_, _ = io.WriteString(w, "{\"choices\":[{\"finish_reason\":\"length\","+
					"\"message\":{\"content\":\"\"}}],\"usage\":{\"prompt_tokens\":100,"+
					"\"completion_tokens\":16384,\"completion_tokens_details\":{\"reasoning_tokens\":16384}}}")
				return
			}
			w.WriteHeader(http.StatusGatewayTimeout)
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(raw))
		if err := writeCheckpointFixture(w, r, &failSummary); err != nil {
			t.Error(err)
		}
	}))
	defer server.Close()

	cfg := defaultDeepSeekConfig()
	cfg.DocumentReasoningEffort = "max"
	model := newDeepSeek(cfg, "fixture-key")
	model.endpoint = server.URL
	store := memoryReviewCheckpoints{results: make(map[string]BatchResult)}
	var tracedGroups atomic.Int32
	ctx := WithUsageObserver(t.Context(), func(_ context.Context, usage Usage) {
		if usage.Trace != nil && usage.Trace.RetryReason == "reasoning_only_limit" {
			tracedGroups.Add(1)
		}
	})
	failed, err := model.AssessWithCheckpoints(ctx, docs, Unit{}, nil, store)
	if tracedGroups.Load() != int32(len(auditRuleGroups)) {
		t.Fatalf("按组恢复的用量应注明触发原因，已标记 %d 组", tracedGroups.Load())
	}
	if wholeCalls.Load() != 1 || groupCalls.Load() != int32(len(auditRuleGroups)) {
		t.Fatalf("空截断后应直接分组，整报告请求 %d 次，分组请求 %d 次", wholeCalls.Load(), groupCalls.Load())
	}
	if !errors.Is(err, modelTimeout) || len(failed.Materials) != 2 ||
		failed.Materials[0].Status != "reviewed" || failed.Materials[1].Status != "failed" ||
		failed.Materials[1].CompletedRules != len(Rules())-1 {
		t.Fatalf("应保存已审材料和报告已完成规则，材料 %+v，错误 %v", failed.Materials, err)
	}

	resumed, err := model.AssessWithCheckpoints(t.Context(), docs, Unit{}, nil, store)
	if err != nil || wholeCalls.Load() != 1 || groupCalls.Load() != int32(len(auditRuleGroups)+1) ||
		businessCalls.Load() != 2 || len(resumed.Checks) != len(Rules()) {
		t.Fatalf("续审只应重跑超时组，整报告 %d 次，分组 %d 次，规则 %d 项，错误 %v",
			wholeCalls.Load(), groupCalls.Load(), len(resumed.Checks), err)
	}
	for i, rule := range Rules() {
		if resumed.Checks[i].RuleID != rule.ID {
			t.Fatalf("续审改变规则范围或顺序，期望 %s，实际 %s", rule.ID, resumed.Checks[i].RuleID)
		}
	}
}

// TestReasoningOnlyOutputLimitPreservesOrdinaryTruncation 用途 验证仅逐件审核的空截断与可信计量触发区分。
// 参数 t 为合成供应商计量和响应阶段的测试上下文。
// 返回值 无。
func TestReasoningOnlyOutputLimitPreservesOrdinaryTruncation(t *testing.T) {
	const allReasoning = ",\"usage\":{\"prompt_tokens\":100,\"completion_tokens\":10," +
		"\"completion_tokens_details\":{\"reasoning_tokens\":10}}"
	for _, tc := range []struct {
		name, stage, content, usage string
		wrapped                     bool
	}{
		{name: "全部输出耗在推理", stage: ReviewingMaterials, usage: allReasoning, wrapped: true},
		{name: "仍有可见片段", stage: ReviewingMaterials, content: "片段", usage: allReasoning},
		{name: "供应商未报告计量", stage: ReviewingMaterials},
		{name: "推理少于总输出", stage: ReviewingMaterials,
			usage: strings.Replace(allReasoning, "\"reasoning_tokens\":10", "\"reasoning_tokens\":9", 1)},
		{name: "推理细分无效", stage: ReviewingMaterials,
			usage: strings.Replace(allReasoning, "\"reasoning_tokens\":10", "\"reasoning_tokens\":11", 1)},
		{name: "汇总阶段", stage: SummarizingReview, usage: allReasoning},
		{name: "跨文件核对", stage: ComparingMaterials, usage: allReasoning},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const response = "{\"choices\":[{\"finish_reason\":\"length\",\"message\":{\"content\":%q}}]%s}"
			body := fmt.Sprintf(response, tc.content, tc.usage)
			usage := Usage{Stage: tc.stage}
			_, err := readDeepSeekCompletion(strings.NewReader(body), &usage, "")
			if !errors.Is(err, modelOutputLimit) || ModelFailureMessage(err) != modelOutputLimit.Error() ||
				(errors.Unwrap(err) != nil) != tc.wrapped {
				t.Fatalf("未保留通用截断说明或识别错误：%v", err)
			}
		})
	}
}
