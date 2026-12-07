package filingaudit

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"
)

// TestModelRequestBudgetConfiguration 用途 验证备案整案预算支持独立开关而且拒绝负值。
// 参数 t 为配置校验测试上下文。
// 返回值 无。预算默认观测，运营可按场景打开上限。
func TestModelRequestBudgetConfiguration(t *testing.T) {
	for _, scenario := range []struct {
		input   string
		invalid bool
	}{
		{`{"max_batch_model_calls":0,"max_batch_tokens":0}`, false},
		{`{"max_batch_model_calls":32,"max_batch_tokens":120000}`, false},
		{`{"max_batch_model_calls":-1}`, true},
		{`{"max_batch_tokens":-50}`, true},
	} {
		if _, err := readDeepSeekConfig(strings.NewReader(scenario.input)); (err != nil) != scenario.invalid {
			t.Fatalf("配置 %s 的校验结果不正确：%v", scenario.input, err)
		}
	}
	config := defaultDeepSeekConfig()
	profile := newDeepSeek(config, "local-test").Profile()
	config.MaxBatchModelCalls, config.MaxBatchTokens = 32, 120000
	if newDeepSeek(config, "local-test").Profile() != profile {
		t.Fatal("修改整案预算不应使已核验的历史结果过期")
	}
}

// TestSummaryBudgetPreservesPrecedingProof 用途 核对整案额度不足后的部分终审仍保留单件已证事实。
// 参数 t 为合成报告、单项终审回包和本机预算门禁的测试上下文。
// 返回值 无。已返回的终审和未再次审到的单件缺陷同时保留。
func TestSummaryBudgetPreservesPrecedingProof(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `{"choices":[{"finish_reason":"stop","message":{"content":"{\"items\":[{\"ruleId\":\"unit_information\",\"status\":\"manual\",\"message\":\"主体名称待人工核实\",\"evidence\":[]}]}"}}]}`)
	}))
	defer server.Close()
	model := newDeepSeek(defaultDeepSeekConfig(), "local-test")
	model.endpoint = server.URL
	var attempts atomic.Int64
	ctx := WithModelRequestGate(t.Context(), func(context.Context, int64) error {
		if attempts.Add(1) == 1 {
			return nil
		}
		return ErrModelBatchBudget
	})
	const quote = "未指定本系统的运维责任主体"
	doc := Document{AttachmentID: "report", FileName: "报告.docx", Kind: report}
	prior := Result{RuleID: "responsible_entity", Status: "fail", Message: quote,
		Evidence: []Evidence{doc.evidenceAt("第 8 段", quote)}}
	checks, err := model.summarizeReviews(ctx, []reviewedDocument{{doc: doc, checks: []Result{prior}}}, Unit{}, nil)
	if !errors.Is(err, ErrModelBatchBudget) || len(checks) != len(catalog) {
		t.Fatalf("预算终止仍应归并历史结果和未核规则：%v，%v", checks, err)
	}
	if !slices.ContainsFunc(checks, func(check Result) bool {
		return check.RuleID == prior.RuleID && check.Status == "fail" && slices.Contains(check.Evidence, prior.Evidence[0])
	}) || !slices.ContainsFunc(checks, func(check Result) bool {
		return check.RuleID == UnitInformationRuleID && check.Message == "主体名称待人工核实"
	}) {
		t.Fatalf("中断后丢失既有缺陷或已返回终审：%+v", checks)
	}
}

// TestModelRequestGatePrecedesHTTP 用途 验证被预算拒绝的请求不出网、不写供应商用量。
// 参数 t 为隔离回环提供方及请求额度的测试上下文。
// 返回值 无。一次预算同意生成一次网络请求和实际回执。
func TestModelRequestGatePrecedesHTTP(t *testing.T) {
	var networkCalls atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		networkCalls.Add(1)
		fmt.Fprint(w, `{"choices":[{"finish_reason":"stop","message":{"content":"{}"}}],"usage":{"prompt_tokens":12,"completion_tokens":4}}`)
	}))
	defer server.Close()
	model := newDeepSeek(defaultDeepSeekConfig(), "local-test")
	model.endpoint = server.URL
	wire := []byte(`{"model":"deepseek-flash","max_tokens":42,"messages":[{"role":"user","content":"备案表"}]}`)
	attempts, observed, beforeNetwork := 0, 0, 0
	ctx := WithModelRequestGate(t.Context(), func(_ context.Context, tokens int64) error {
		attempts++
		if tokens != int64(utf8.RuneCount(wire)+42) {
			t.Fatalf("预留未基于实际请求：%d", tokens)
		}
		if attempts > 1 {
			return ErrModelBatchBudget
		}
		return nil
	})
	ctx = WithUsageObserver(ctx, func(receiptContext context.Context, usage Usage) {
		observed++
		tokens, reserved := ModelRequestReservation(receiptContext)
		if !reserved || tokens != int64(utf8.RuneCount(wire)+42) || !usage.Reported ||
			usage.PromptTokens+usage.CompletionTokens != 16 {
			t.Fatalf("实报回执未保留本次预留与实际用量：%d，%+v", tokens, usage)
		}
	})
	ctx = withModelBeforeSend(ctx, func() error {
		beforeNetwork++
		return nil
	})
	if _, err := model.complete(ctx, wire, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := model.complete(ctx, wire, nil); !errors.Is(err, ErrModelBatchBudget) {
		t.Fatalf("预算耗尽未终止请求：%v", err)
	}
	if _, err := model.complete(ctx, wire, nil); !errors.Is(err, ErrModelBatchBudget) {
		t.Fatalf("遍历后续缓存时不能再次尝试预留：%v", err)
	}
	if networkCalls.Load() != 1 || observed != 1 || beforeNetwork != 1 || attempts != 2 {
		t.Fatalf("被拒请求不应保存发送标记、出网或形成供应商用量：%d，%d，%d",
			beforeNetwork, networkCalls.Load(), observed)
	}
}

// TestModelRequestWaitsForTokenSettlement 用途 验证并发请求结算释放额度后继续审核。
// 参数 t 为回环模型和可控制结算顺序的测试上下文。
// 返回值 无。第二次调用必须等第一条用量落定后重新取得额度。
func TestModelRequestWaitsForTokenSettlement(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	firstReserved, temporarilyBlocked := make(chan struct{}), make(chan struct{})
	allowSettlement := make(chan struct{})
	var settled atomic.Bool
	var reservations, sent atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if sent.Add(1) == 1 {
			select {
			case <-allowSettlement:
			case <-r.Context().Done():
				return
			}
		}
		fmt.Fprint(w, `{"choices":[{"finish_reason":"stop","message":{"content":"{}"}}],"usage":{"prompt_tokens":4,"completion_tokens":2}}`)
	}))
	defer server.Close()
	model := newDeepSeek(defaultDeepSeekConfig(), "local-test")
	model.endpoint = server.URL
	ctx = WithUsageObserver(ctx, func(_ context.Context, usage Usage) {
		settled.Store(usage.Reported)
	})
	ctx = WithModelRequestGate(ctx, func(context.Context, int64) error {
		switch reservations.Add(1) {
		case 1:
			close(firstReserved)
		case 2:
			close(temporarilyBlocked)
			return ErrModelTokenBudget
		default:
			if !settled.Load() {
				return ErrModelTokenBudget
			}
		}
		return nil
	})
	results := make(chan error, 2)
	go finishSyntheticBudgetRequest(ctx, model, results)
	select {
	case <-firstReserved:
	case <-ctx.Done():
		t.Fatal("首个请求未预留额度")
	}
	go finishSyntheticBudgetRequest(ctx, model, results)
	select {
	case <-temporarilyBlocked:
	case <-ctx.Done():
		t.Fatal("第二个请求未遇到在途预留")
	}
	close(allowSettlement)
	for range 2 {
		select {
		case err := <-results:
			if err != nil {
				t.Fatalf("结算后未完成并发请求：%v", err)
			}
		case <-ctx.Done():
			t.Fatal("等待结算的请求没有恢复")
		}
	}
	if sent.Load() != 2 || reservations.Load() != 3 {
		t.Fatalf("期望两次实发及一次等待后的重试，发送 %d，预留 %d", sent.Load(), reservations.Load())
	}
}

// finishSyntheticBudgetRequest 用途 执行一个由测试控制结算顺序的回环模型请求。
// 参数 ctx、model、results 为任务上下文、回环客户端和结果通道。
// 返回值 无。执行结果通过通道报告。
func finishSyntheticBudgetRequest(ctx context.Context, model *DeepSeek, results chan<- error) {
	_, err := model.complete(ctx, []byte(`{"max_tokens":40,"messages":[]}`), nil)
	results <- err
}

// TestReviewGroupSplitsOnlyForTokenShortage 用途 核对余额不足时缩小规则范围，调用次数用完时停止。
// 参数 t 为合成规则组及注入的预算结果。
// 返回值 无。组请求被拦后仅 Token 不足允许继续尝试单项。
func TestReviewGroupSplitsOnlyForTokenShortage(t *testing.T) {
	rules := []Rule{{ID: "object_number"}, {ID: SystemInformationRuleID}}
	group := selectedAuditRuleGroups(rules)[0]
	for _, scenario := range []struct {
		name       string
		limit      error
		wantCalls  []int
		wantChecks int
	}{
		{"Token 不足", ErrModelTokenBudget, []int{2, 1, 1}, 2},
		{"调用次数用尽", ErrModelCallBudget, []int{2}, 0},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			var calls []int
			checks, err := assessSplittableGroup(t.Context(), group, rules, "模型额度", nil, false,
				func(_ context.Context, _ ruleGroup, scope []Rule) ([]Result, error) {
					calls = append(calls, len(scope))
					if len(scope) > 1 {
						return nil, scenario.limit
					}
					return []Result{{RuleID: scope[0].ID, Status: "manual", Message: "归属关系待核"}}, nil
				})
			if len(checks) != scenario.wantChecks || !slices.Equal(calls, scenario.wantCalls) ||
				(scenario.wantChecks > 0 && err != nil) ||
				(scenario.wantChecks == 0 && !errors.Is(err, scenario.limit)) {
				t.Fatalf("限额后处理规则错误，请求=%v，结果=%v，错误=%v", calls, checks, err)
			}
		})
	}
}

// TestSummaryTokenBudgetKeepsNarrowRules 用途 验证整批和整组预留不足时，终审实际发出单项请求。
// 参数 t 为合成终审资料、预算门禁与回环模型上下文。
// 返回值 无。两个单项均需通过原有回包和证据校验链路。
func TestSummaryTokenBudgetKeepsNarrowRules(t *testing.T) {
	var planned, sent atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
			return
		}
		payload, grouped := readGroupFixture(t, raw)
		if !grouped || len(payload.Rules) != 1 {
			t.Errorf("额度不足后的终审请求范围错误：%v", payload.Rules)
		}
		sent.Add(1)
		writeScopedFixture(w, payload.Rules, false)
	}))
	defer server.Close()
	model := newDeepSeek(defaultDeepSeekConfig(), "local-test")
	model.endpoint = server.URL
	ctx := WithModelRequestGate(t.Context(), func(context.Context, int64) error {
		if planned.Add(1) <= 2 {
			return ErrModelTokenBudget
		}
		return nil
	})
	rules := []Rule{{ID: "object_number"}, {ID: SystemInformationRuleID}}
	results, err := model.requestSummary(ctx, nil, nil, rules, nil, Unit{}, nil)
	if err != nil || !reusableRuleChecks(results, rules) || planned.Load() != 4 || sent.Load() != 2 {
		t.Fatalf("单项终审未完成：预留检查 %d 次，实际调用 %d 次，结果 %v，错误 %v",
			planned.Load(), sent.Load(), results, err)
	}
}
