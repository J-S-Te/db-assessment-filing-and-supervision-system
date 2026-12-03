package filingaudit

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"testing"
)

// TestSingleSummaryOutputRetryResumesWithoutTruncatingAgain 验证终审超时后续领直接使用已确认的扩额输入。
// 参数 t 提供合成终审规则、同批次检查点和模型替身。
// 返回值 无。
func TestSingleSummaryOutputRetryResumesWithoutTruncatingAgain(t *testing.T) {
	const baseBudget, retryBudget = 16384, 32768
	group := auditRuleGroups[2]
	rules := group.selectedRules()
	var lock sync.Mutex
	var budgets []int
	var expanded []completionInput
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request completionInput
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil || request.ReasoningEffort != "max" {
			t.Errorf("终审应保持原推理档并发送合法输入：%+v，%v", request, err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		lock.Lock()
		budgets = append(budgets, request.MaxTokens)
		if request.MaxTokens > baseBudget {
			expanded = append(expanded, request)
		}
		firstExpanded := len(expanded) == 1
		lock.Unlock()

		switch {
		case request.MaxTokens == baseBudget:
			_, _ = fmt.Fprint(w, `{"choices":[{"finish_reason":"length","message":{"content":""}}]}`)
		case request.MaxTokens != retryBudget:
			t.Errorf("不应凭续领再增加预算：%d", request.MaxTokens)
			w.WriteHeader(http.StatusBadRequest)
		case firstExpanded:
			w.WriteHeader(http.StatusGatewayTimeout)
		default:
			writeScopedFixture(w, rules, false)
		}
	}))
	defer server.Close()

	config := defaultDeepSeekConfig()
	config.ReasoningEffort, config.SummaryMaxTokens, config.RetryMaxTokens = "max", baseBudget, retryBudget
	store := memoryReviewCheckpoints{results: make(map[string]BatchResult)}
	review := boundedSummaryGroup{group: group, scope: "same-original-input", store: store}
	var traces []*ModelCallTrace
	observed := WithUsageObserver(t.Context(), func(_ context.Context, usage Usage) {
		traces = append(traces, usage.Trace)
	})
	job := WithSummaryOutputResumeJob(observed, "00000000-0000-4000-8000-100000000005")
	first := newDeepSeek(config, "fixture-key")
	first.endpoint = server.URL
	results, err := first.summarizeBoundedGroup(job, review, rules, make(map[string]Result))
	if !errors.Is(err, modelTimeout) || len(results) != 0 {
		t.Fatalf("本轮扩额超时需向上游报告且没有可采信结论：%v，%v", results, err)
	}

	resumed := newDeepSeek(config, "fixture-key")
	resumed.endpoint = server.URL
	results, err = resumed.summarizeBoundedGroup(job, review, rules, make(map[string]Result))
	if err != nil || len(results) != 1 || results[0].RuleID != "protection_level" {
		t.Fatalf("续领应完成原规则：%v，%v", results, err)
	}
	lock.Lock()
	firstBudgets := slices.Clone(budgets)
	sameWire := len(expanded) == 2 && slices.Equal(expanded[0].Messages, expanded[1].Messages)
	lock.Unlock()
	if want := []int{baseBudget, retryBudget, retryBudget}; !slices.Equal(firstBudgets, want) || !sameWire {
		t.Fatalf("续领应直接复用相同扩额请求：实际 %v，期望 %v；同一请求=%t", firstBudgets, want, sameWire)
	}

	if len(traces) != 3 || traces[0] == nil || traces[1] == nil || traces[2] == nil {
		t.Fatalf("终审的原请求、截断补审和续领分别应有用量记录：%+v", traces)
	}
	if traces[0].Attempt != 1 || traces[1].Attempt != 2 || traces[2].Attempt != 2 ||
		traces[1].RetryReason != "output_limit" || traces[2].RetryReason != "output_checkpoint" ||
		traces[0].ScopeKey != traces[1].ScopeKey || traces[1].ScopeKey != traces[2].ScopeKey ||
		traces[0].InputDigest == traces[1].InputDigest || traces[1].InputDigest != traces[2].InputDigest {
		t.Fatalf("三次请求应共享规则范围但记录实际输入与重试原因：%+v / %+v / %+v",
			traces[0], traces[1], traces[2])
	}

	otherJob := WithSummaryOutputResumeJob(t.Context(), "00000000-0000-4000-8000-100000000006")
	changedScope, changedPayload, withoutStore := review, review, review
	changedScope.scope = "new-original-scope"
	changedPayload.unit = Unit{Name: "使用新的单位名录证据"}
	withoutStore.store = nil
	for _, test := range []struct {
		ctx    context.Context
		review boundedSummaryGroup
	}{
		{otherJob, review}, {job, changedScope}, {job, changedPayload}, {job, withoutStore},
	} {
		results, err := resumed.summarizeBoundedGroup(test.ctx, test.review, rules, make(map[string]Result))
		if err != nil || len(results) != 1 {
			t.Fatalf("独立的终审输入应仍能正常扩额完成：%v，%v", results, err)
		}
	}
	lock.Lock()
	defer lock.Unlock()
	want := []int{baseBudget, retryBudget, retryBudget, baseBudget, retryBudget, baseBudget, retryBudget,
		baseBudget, retryBudget, baseBudget, retryBudget}
	if !slices.Equal(budgets, want) {
		t.Fatalf("新批次、新来源、新输入及无存储调用仍从原额度执行：实际 %v，期望 %v", budgets, want)
	}
}
