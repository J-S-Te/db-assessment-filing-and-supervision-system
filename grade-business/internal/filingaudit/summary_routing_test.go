package filingaudit

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// TestSummaryRoutesLargeInputBeforeModelCall 验证长输入直接按待核规则组发出请求。
// 参数 t 为模拟模型及长证据批次的测试上下文。
// 返回值 无。
func TestSummaryRoutesLargeInputBeforeModelCall(t *testing.T) {
	model := newDeepSeek(defaultDeepSeekConfig(), "fixture-key")
	var requests atomic.Int32
	firstPair := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch requests.Add(1) {
		case 1:
			select {
			case <-firstPair:
			case <-time.After(time.Second):
				t.Error("两组独立的终审请求应在现有并发额度内同时执行")
			}
		case 2:
			close(firstPair)
		}
		var wire completionInput
		if err := json.NewDecoder(r.Body).Decode(&wire); err != nil {
			t.Error(err)
			return
		}
		var input summaryInput
		content, _ := wire.Messages[1].Content.(string)
		if err := json.Unmarshal([]byte(content), &input); err != nil {
			t.Error(err)
			return
		}
		if input.Group == "" || len(input.Rules) >= len(Rules()) {
			t.Errorf("长输入应直接分组，实际收到 %d 条、组别 %q", len(input.Rules), input.Group)
		}
		var items []aiItem
		for _, rule := range input.Rules {
			items = append(items, aiItem{RuleID: rule.ID, Status: "manual", Message: "请核实原件"})
		}
		raw, _ := json.Marshal(map[string][]aiItem{"items": items})
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{
			"finish_reason": "stop", "message": map[string]string{"content": string(raw)},
		}}})
	}))
	defer server.Close()
	model.endpoint = server.URL
	sources := []preparedSource{{Prompt: promptSource{ID: "s1", RuleID: "assets",
		Text: strings.Repeat("网络设备范围", 5500)}}}
	store := memoryReviewCheckpoints{results: make(map[string]BatchResult)}
	result, err := model.requestSummary(t.Context(), nil, sources, Rules(), nil, Unit{}, store)
	if err != nil || len(result) != len(Rules()) {
		t.Fatalf("应返回完整规则结论，实际 %d 项，错误 %v", len(result), err)
	}
	initialRequests := requests.Load()
	if _, err := model.requestSummary(t.Context(), nil, sources, Rules(), nil, Unit{}, store); err != nil ||
		requests.Load() != initialRequests {
		t.Fatalf("已完成分组应从检查点复用，错误 %v", err)
	}
}

// TestSummaryBudgetStopsFurtherProviderRequests 用途 验证续审预算耗尽后保留前序结果并停止调用。
// 参数 t 为已核对主材料及请求计数的测试上下文。
// 返回值 无。
func TestSummaryBudgetStopsFurtherProviderRequests(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer server.Close()
	config := defaultDeepSeekConfig()
	config.SummaryTimeoutSeconds = 150
	model := newDeepSeek(config, "fixture-key")
	model.endpoint = server.URL
	ctx := WithPriorSummaryDuration(t.Context(), 15*time.Minute)
	results, err := model.summarizeWithBudget(ctx, summaryFindingFixtures(), Unit{}, nil)
	date := filingRuleResult(t, results, "classification_date")
	if !errors.Is(err, ErrSummaryBudgetExhausted) || !errors.Is(err, ErrSummaryIncomplete) ||
		IsReviewTimeout(err) || requests.Load() != 0 ||
		len(results) != len(Rules()) || date.Status != "fail" || len(date.Evidence) != 2 {
		t.Fatalf("预算耗尽应停止续跑并保留日期发现，实际 %d 项、%d 次请求、错误 %v",
			len(results), requests.Load(), err)
	}
}

// TestSummaryWithoutStageLimitUsesBatchDeadline 用途 验证取消终审单独上限后可续审超过旧上限的批次。
// 参数 t 提供已累计终审耗时和隔离模型替身。
// 返回值 无。
func TestSummaryWithoutStageLimitUsesBatchDeadline(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer server.Close()
	model := newDeepSeek(defaultDeepSeekConfig(), "fixture-key")
	model.endpoint = server.URL
	ctx := WithPriorSummaryDuration(t.Context(), 151*time.Second)
	_, err := model.summarizeWithBudget(ctx, summaryFindingFixtures(), Unit{}, nil)
	if requests.Load() == 0 || errors.Is(err, ErrSummaryBudgetExhausted) {
		t.Fatalf("旧终审耗时不应在本地默认设置下拦截模型请求：%d 次，%v", requests.Load(), err)
	}
}

// TestSummaryDatesReuseRequiresBothDocuments 验证程序仅在同一对象日期齐全时接管整条日期审核。
// 参数 t 为含单对象及不完整材料的测试上下文。
// 返回值 无。
func TestSummaryDatesReuseRequiresBothDocuments(t *testing.T) {
	files := summaryFindingFixtures()
	files[0].doc.Lines = append(files[0].doc.Lines,
		Line{Text: "投入运行日期：2024年4月2日", Location: "表二 08"})
	if _, ok := resolvedSummaryDates(files); ok {
		t.Fatal("报告未提供同口径日期，仍应保留疑点")
	}
	files[1].doc.Lines = append(files[1].doc.Lines,
		Line{Text: "定级时间：2026年10月22日", Location: "报告定级时间"},
		Line{Text: "投入运行日期：2024年4月2日", Location: "报告投入运行日期"})
	item, ok := resolvedSummaryDates(files)
	if !ok || item.Status != "fail" || len(item.Evidence) < 4 || !strings.Contains(item.Message, "不一致") {
		t.Fatalf("日期应复用已证实的倒序结论：%+v", item)
	}
}
