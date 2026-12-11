package filingaudit

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"
)

// TestDeepSeekUsageSeparatesResponseAndVerification 用途 证明请求首个正文、响应结束及验证是不同的观测事件。
// 参数 t 为使用本地 HTTP 响应和真实业务校验回调的测试上下文。
// 返回值 无。
func TestDeepSeekUsageSeparatesResponseAndVerification(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(visualCompletionFixture(`{"items":[]}`)))
	}))
	defer server.Close()
	model := newDeepSeek(defaultDeepSeekConfig(), "fixture-key")
	model.endpoint = server.URL
	var got Usage
	ctx := WithUsageObserver(t.Context(), func(_ context.Context, usage Usage) { got = usage })
	if _, err := model.complete(withUsageStage(ctx, ComparingMaterials), []byte("{}"),
		func(_ []byte) (bool, error) { return false, nil }); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(got.Trace)
	var times map[string]any
	if err := json.Unmarshal(raw, &times); err != nil {
		t.Fatal(err)
	}
	var previous float64
	for _, name := range []string{"startedUnixMs", "requestSentUnixMs", "firstBodyUnixMs", "responseEndedUnixMs", "validationEndedUnixMs"} {
		stamp, ok := times[name].(float64)
		if !ok || stamp == 0 || stamp < previous {
			t.Fatalf("缺少按顺序记录的客户端事件 %s：%s", name, raw)
		}
		previous = stamp
	}
}

// TestDeepSeekUsageKeepsScopeOnCorrection 用途 在纠错消息后仍提取实际发送的原始规则与子项。
// 参数 t 为含多个用户消息的合成调用轨迹。
// 返回值 无。
func TestDeepSeekUsageKeepsScopeOnCorrection(t *testing.T) {
	first := `{"ruleGroup":"protection","rules":[{"ruleId":"protection_level"}],"sources":[{"id":"S1","text":"合成文字"}],"gradeObligations":[{"id":"business_matrix"},{"id":"compare_final_grade","serverChecked":true}]}`
	wire, err := json.Marshal(completionInput{Messages: []aiMessage{
		{"system", "合成测试指令"}, {"user", first}, {"assistant", "{}"}, {"user", "重新核对刚才的子项"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	trace := modelCallTrace(t.Context(), wire, ComparingMaterials, time.Now())
	if trace.RuleGroup != "protection" || !slices.Equal(trace.RuleIDs, []string{"protection_level"}) ||
		!slices.Equal(trace.SubcheckIDs, []string{"business_matrix"}) || trace.ReadContextDigest == "" {
		t.Fatalf("纠错后的日志仍应关联实际规则、待审子项和原文摘要：%+v", trace)
	}
}

// TestDeepSeekUsageRetryKeepsPhysicalPredecessor 用途 验证同一模型重试只引用实际的首发调用。
// 参数 t 为两个逻辑载荷相同的独立会话产生交错记录的测试上下文。
// 返回值 无。
func TestDeepSeekUsageRetryKeepsPhysicalPredecessor(t *testing.T) {
	ctx := WithUsageObserver(t.Context(), func(context.Context, Usage) {})
	ctx = withAuditDependencyCapture(ctx)
	first := withAuditConversationTrace(ctx)
	other := withAuditConversationTrace(ctx)
	body := []byte("{}")
	initial := modelCallTrace(first, body, ComparingMaterials, time.Now())
	parallel := modelCallTrace(other, body, ComparingMaterials, time.Now())
	retry := modelCallTrace(first, body, ComparingMaterials, time.Now())
	if retry.LogicalTaskID != parallel.LogicalTaskID || retry.LogicalTaskID != initial.LogicalTaskID ||
		!slices.Equal(retry.Dependencies, []string{initial.CallID}) || len(parallel.Dependencies) != 0 {
		t.Fatalf("同输入的独立会话不能替代实际重试的物理前驱：%+v", retry)
	}
}

// TestDeepSeekUsage 用途 验证计量只读取响应元数据，保留模型正文和完成校验。
// 参数 t 提供脱敏的请求、响应和用量观察器。
// 返回值 无。
func TestDeepSeekUsage(t *testing.T) {
	const choices = `"choices":[{"finish_reason":"stop","message":{"content":"审核结论",` +
		`"reasoning_content":"内部推理"}}]`
	const fullUsage = `"usage":{"prompt_tokens":120,"prompt_cache_hit_tokens":80,` +
		`"prompt_cache_miss_tokens":40,"completion_tokens":13,` +
		`"completion_tokens_details":{"reasoning_tokens":8}}`

	for _, row := range []struct {
		name string
		code int
		body string
		want Usage
	}{
		{
			name: "返回实际用量",
			code: http.StatusOK,
			body: `{"id":"synthetic-1",` + choices + "," + fullUsage + "}",
			want: Usage{RequestID: "synthetic-1", Outcome: "success", Reported: true,
				CacheReported: true, PromptTokens: 120, CacheHitTokens: 80,
				CacheMissTokens: 40, CompletionTokens: 13, ReasoningTokens: 8},
		},
		{
			name: "使用提示词细分兼容字段",
			code: http.StatusOK,
			body: "{" + choices + `,"usage":{"prompt_tokens":9,"completion_tokens":3,` +
				`"prompt_tokens_details":{"cached_tokens":5}}}`,
			want: Usage{RequestID: "synthetic-header", Outcome: "success", Reported: true,
				CacheReported: true, PromptTokens: 9, CacheHitTokens: 5,
				CacheMissTokens: 4, CompletionTokens: 3},
		},
		{
			name: "缓存细分缺失不可用于估价",
			code: http.StatusOK,
			body: "{" + choices + `,"usage":{"prompt_tokens":9,"completion_tokens":3}}`,
			want: Usage{RequestID: "synthetic-header", Outcome: "success", Reported: true,
				PromptTokens: 9, CompletionTokens: 3},
		},
		{
			name: "缓存数量失配保留可信总量",
			code: http.StatusOK,
			body: "{" + choices + `,"usage":{"prompt_tokens":9,"completion_tokens":3,` +
				`"prompt_cache_hit_tokens":7,"prompt_cache_miss_tokens":7,` +
				`"completion_tokens_details":{"reasoning_tokens":99}}}`,
			want: Usage{RequestID: "synthetic-header", Outcome: "success", Reported: true,
				PromptTokens: 9, CompletionTokens: 3},
		},
		{
			name: "可选细分字段类型异常仍记录总量",
			code: http.StatusOK,
			body: "{" + choices + `,"usage":{"prompt_tokens":9,"completion_tokens":3,` +
				`"prompt_cache_hit_tokens":"异常","prompt_cache_miss_tokens":7,` +
				`"completion_tokens_details":{"reasoning_tokens":"异常"}}}`,
			want: Usage{RequestID: "synthetic-header", Outcome: "success", Reported: true,
				PromptTokens: 9, CompletionTokens: 3},
		},
		{
			name: "无效统计不影响正文",
			code: http.StatusOK,
			body: `{"id":"有敏感内容的非标准ID",` + choices + `,"usage":{"prompt_tokens":-1,` +
				`"completion_tokens":99999999999999}}`,
			want: Usage{RequestID: "synthetic-header", Outcome: "success"},
		},
		{
			name: "非对象计量不影响正文",
			code: http.StatusOK,
			body: "{" + choices + `,"usage":"服务方异常计量值"}`,
			want: Usage{RequestID: "synthetic-header", Outcome: "success"},
		},
		{
			name: "过滤被供应商意外回显的密钥",
			code: http.StatusOK,
			body: `{"id":"trace-synthetic-key",` + choices + "}",
			want: Usage{Outcome: "success"},
		},
		{
			name: "截断响应仍记录已报告用量",
			code: http.StatusOK,
			body: `{"choices":[{"finish_reason":"length","message":{"content":"截断"}}],` +
				fullUsage + "}",
			want: Usage{RequestID: "synthetic-header", Outcome: "incomplete_response", Reported: true,
				CacheReported: true, PromptTokens: 120, CacheHitTokens: 80,
				CacheMissTokens: 40, CompletionTokens: 13, ReasoningTokens: 8},
		},
		{
			name: "正文结构异常保留已报告用量",
			code: http.StatusOK,
			body: `{"choices":null,` + fullUsage + "}",
			want: Usage{RequestID: "synthetic-header", Outcome: "invalid_response", Reported: true,
				CacheReported: true, PromptTokens: 120, CacheHitTokens: 80,
				CacheMissTokens: 40, CompletionTokens: 13, ReasoningTokens: 8},
		},
		{
			name: "HTTP错误无可核验用量",
			code: http.StatusTooManyRequests,
			body: `{"error":{"message":"服务方异常正文"}}`,
			want: Usage{RequestID: "synthetic-header", Outcome: "http_error"},
		},
		{
			name: "无效响应无用量",
			code: http.StatusOK,
			body: "服务方异常正文",
			want: Usage{RequestID: "synthetic-header", Outcome: "invalid_response"},
		},
	} {
		t.Run(row.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("X-Request-ID", "synthetic-header")
				w.WriteHeader(row.code)
				_, _ = w.Write([]byte(row.body))
			}))
			defer server.Close()
			model := newDeepSeek(defaultDeepSeekConfig(), "synthetic-key")
			model.endpoint = server.URL
			var got []Usage
			ctx := WithUsageObserver(t.Context(), func(_ context.Context, usage Usage) {
				got = append(got, usage)
			})
			result, err := model.complete(withUsageStage(ctx, "document"), []byte("{}"), nil)
			if row.want.Outcome == "success" {
				if err != nil || string(result) != "审核结论" {
					t.Fatalf("审核正文异常: %q, %v", result, err)
				}
			} else if err == nil {
				t.Fatal("不完整响应被当作成功")
			}
			row.want.Model = "deepseek-flash"
			row.want.Stage = "document"
			row.want.ReasoningEffort = "high"
			row.want.HTTPStatus = row.code
			if row.want.Outcome == "success" {
				row.want.FinishReason = "stop"
			} else if row.want.Outcome == "incomplete_response" {
				row.want.FinishReason = "length"
			}
			if len(got) > 0 {
				got[0].DurationMS = 0
				row.want.Trace = got[0].Trace
			}
			if len(got) != 1 || got[0] != row.want {
				t.Fatalf("计量不符合预期，实际 %+v，预期 %+v", got, row.want)
			}
		})
	}
}

// TestDeepSeekUsageTransportError 用途 验证无响应时也计入一次调用。
// 参数 t 提供已关闭的本地服务和计量断言。
// 返回值 无。
func TestDeepSeekUsageTransportError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(http.NotFound))
	server.Close()
	model := newDeepSeek(defaultDeepSeekConfig(), "synthetic-key")
	model.endpoint = server.URL
	var got []Usage
	ctx := WithUsageObserver(t.Context(), func(_ context.Context, usage Usage) {
		got = append(got, usage)
	})
	if _, err := model.complete(withUsageStage(ctx, "summary"), []byte("{}"), nil); err == nil {
		t.Fatal("应返回连接错误")
	}
	want := Usage{Model: "deepseek-flash", Stage: "summary", Outcome: "transport_error", ReasoningEffort: "high"}
	if len(got) == 1 {
		want.Trace = got[0].Trace
	}
	if len(got) != 1 || got[0] != want {
		t.Fatalf("传输错误计量不符合预期，实际 %+v，预期 %+v", got, want)
	}
}

// TestDeepSeekUsageResponseTimeout 用途 验证读取响应时超时可区别于模型格式错误。
// 参数 t 为回环 HTTP 服务和审核超时测试上下文。
// 返回值 无。
func TestDeepSeekUsageResponseTimeout(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	defer server.Close()
	model := newDeepSeek(defaultDeepSeekConfig(), "synthetic-key")
	model.endpoint = server.URL
	model.client.Timeout = 200 * time.Millisecond
	var got Usage
	ctx := WithUsageObserver(t.Context(), func(_ context.Context, usage Usage) { got = usage })
	_, err := model.complete(withUsageStage(ctx, ReviewingMaterials), []byte("{}"), nil)
	if ModelFailureMessage(err) != "模型请求超时" || got.Outcome != "timeout" ||
		got.HTTPStatus != http.StatusOK || got.DurationMS <= 0 {
		t.Fatalf("读响应超时应有独立原因、HTTP 状态和耗时：%+v, %v", got, err)
	}
}

// TestModelCallTracePreservesQualityKind 用途 验证质量调用可在流程详情中单独识别。
func TestModelCallTracePreservesQualityKind(t *testing.T) {
	trace := modelCallTrace(withUsageCallKind(t.Context(), "quality"), nil, "deepseek", time.Now())
	if trace.CallKind != "quality" {
		t.Fatalf("质量调用类型丢失：%+v", trace)
	}
}

// TestUsageImageRecordsDynamicRedaction 用途 验证 call_trace 只记录动态裁切和脱敏元数据。
// 参数 t 为图像用量跟踪单元测试上下文。
// 返回值 无。
func TestUsageImageRecordsDynamicRedaction(t *testing.T) {
	ctx := context.WithValue(t.Context(), usageTraceKey, ModelCallTrace{})
	ctx = withUsageImage(ctx, Image{Dynamic: true, PixelRedacted: true, MaskedRegions: 2,
		RuleID: "assets", Location: "第 2 段 · 内嵌图像 image1.png", OCRImageDigest: "abc"}, targetVisionGroup)
	trace, _ := ctx.Value(usageTraceKey).(ModelCallTrace)
	if len(trace.VisualSources) != 1 || !trace.VisualSources[0].Dynamic ||
		trace.VisualSources[0].MaskedRegions != 2 || trace.VisualSources[0].OriginalDigest != "abc" {
		t.Fatalf("动态视觉脱敏元数据未进入调用跟踪：%+v", trace.VisualSources)
	}
}
