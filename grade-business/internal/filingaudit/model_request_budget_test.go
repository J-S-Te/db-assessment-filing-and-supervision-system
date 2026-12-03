package filingaudit

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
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
	wire := []byte(`{"model":"deepseek-flash","max_tokens":42,"messages":[]}`)
	attempts, observed, beforeNetwork := 0, 0, 0
	ctx := WithModelRequestGate(t.Context(), func(_ context.Context, tokens int64) error {
		attempts++
		if tokens != int64(len(wire)+42) {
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
		if !reserved || tokens != int64(len(wire)+42) || !usage.Reported ||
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
