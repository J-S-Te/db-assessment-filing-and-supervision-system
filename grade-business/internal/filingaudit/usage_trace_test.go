package filingaudit

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync/atomic"
	"testing"
)

// TestUsageTraceLinksActualFormatRetry 验证同一审核范围的格式纠正有独立计量且保留规则范围。
// 参数 t 提供只在回环地址运行的模型替身。
// 返回值 无。
func TestUsageTraceLinksActualFormatRetry(t *testing.T) {
	var requests atomic.Int32
	rules := Rules()[:2]
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		if requests.Add(1) == 1 {
			_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{
				"finish_reason": "stop", "message": map[string]string{"content": "{}"},
			}}})
			return
		}
		writeSummaryRepairReply(t, w, rules)
	}))
	defer server.Close()
	model := newDeepSeek(defaultDeepSeekConfig(), "fixture-key")
	model.endpoint = server.URL

	var usages []Usage
	ctx := WithUsageObserver(t.Context(), func(_ context.Context, used Usage) {
		usages = append(usages, used)
	})
	source := preparedSource{Prompt: promptSource{
		ID: "a", RuleID: rules[0].ID, Text: "合成证据原文，禁止写入计量日志",
	}}
	if _, err := model.requestSummary(ctx, nil, []preparedSource{source}, rules, nil, Unit{}, nil); err != nil {
		t.Fatal(err)
	}
	if len(usages) != 2 {
		t.Fatalf("两次实际调用应各有一条记录，实际 %d 条", len(usages))
	}
	var traces [2]struct {
		Trace struct {
			CallID, ScopeKey, InputDigest, RetryReason string
			RuleIDs                                    []string
			Attempt, MaxTokens                         int
		}
	}
	for i, usage := range usages {
		raw, err := json.Marshal(usage)
		if err != nil || bytes.Contains(raw, []byte(source.Prompt.Text)) {
			t.Fatalf("计量只能存元数据，编码错误 %v", err)
		}
		if err := json.Unmarshal(raw, &traces[i]); err != nil {
			t.Fatal(err)
		}
	}
	a, b := traces[0].Trace, traces[1].Trace
	if a.CallID == "" || b.CallID == "" || a.CallID == b.CallID ||
		a.ScopeKey == "" || a.ScopeKey != b.ScopeKey || a.InputDigest == b.InputDigest ||
		a.Attempt != 1 || b.Attempt != 2 || b.RetryReason != "format" ||
		a.MaxTokens != model.config.MaxTokens || !slices.Equal(b.RuleIDs, []string{rules[0].ID, rules[1].ID}) {
		t.Fatalf("调用标识、重试关联或实际规则范围错误：%+v，%+v", a, b)
	}
}
