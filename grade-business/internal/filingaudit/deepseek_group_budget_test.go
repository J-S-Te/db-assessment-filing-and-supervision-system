package filingaudit

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// TestSummaryBudgetRetainsInFlightGroup 用途 验证预算拒绝只停止派发，已到达模型的终审组可完成。
// 参数 t 为本地回环提供方和人工预算守门的测试上下文。
// 返回值 无。
func TestSummaryBudgetRetainsInFlightGroup(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	started := make(chan struct{})
	rejected := make(chan struct{})
	var once sync.Once
	var reservations, calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		close(started)
		select {
		case <-rejected:
		case <-r.Context().Done():
			return
		}
		select {
		case <-time.After(40 * time.Millisecond):
		case <-r.Context().Done():
			return
		}
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
			return
		}
		group, _ := readGroupFixture(t, raw)
		writeScopedFixture(w, group.Rules, false)
	}))
	t.Cleanup(server.Close)
	ctx = WithModelRequestGate(ctx, func(ctx context.Context, _ int64) error {
		if reservations.Add(1) == 1 {
			return nil
		}
		select {
		case <-started:
		case <-ctx.Done():
			return ctx.Err()
		}
		once.Do(func() { close(rejected) })
		return ErrModelBatchBudget
	})
	model := newDeepSeek(defaultDeepSeekConfig(), "fixture-key")
	model.endpoint = server.URL
	rules := slices.DeleteFunc(Rules(), func(rule Rule) bool {
		return rule.ID != "object_number" && rule.ID != "business_description" && rule.ID != "assets"
	})
	checks, err := model.summarizeGroups(ctx, nil, nil, rules, nil, Unit{}, "预算终审", nil)
	if !errors.Is(err, ErrModelBatchBudget) || len(checks) != 1 ||
		calls.Load() != 1 || reservations.Load() != 2 {
		t.Fatalf("预算停止后应保留已出网组并停止派发第三组：结果 %d、请求 %d、预留 %d、错误 %v",
			len(checks), calls.Load(), reservations.Load(), err)
	}
}

// TestComparisonBudgetRetainsInFlightSibling 用途 验证比对组预算拒绝时已经执行的另一组结果仍被保留。
// 参数 t 为并行比对和人工预算拒绝的测试上下文。
// 返回值 无。
func TestComparisonBudgetRetainsInFlightSibling(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	started := make(chan struct{})
	rejected := make(chan struct{})
	pair := [2]ruleGroup{
		{id: "protection", rules: []string{"protection_level"}},
		{id: "assets_data", rules: []string{"assets"}},
	}
	checks, err := assessParallelComparisonPair(ctx, nil, "预算比对", pair,
		func(callCtx context.Context, _ ruleGroup, rules []Rule) ([]Result, error) {
			if rules[0].ID == "assets" {
				select {
				case <-started:
					close(rejected)
				case <-callCtx.Done():
					return nil, callCtx.Err()
				}
				return nil, ErrModelBatchBudget
			}
			close(started)
			<-rejected
			select {
			case <-time.After(40 * time.Millisecond):
				return []Result{{RuleID: "protection_level", Status: "manual", Message: "已有已验证的单组结果"}}, nil
			case <-callCtx.Done():
				return nil, callCtx.Err()
			}
		})
	if !errors.Is(err, ErrModelBatchBudget) || len(checks) != 1 || checks[0].RuleID != "protection_level" {
		t.Fatalf("预算用尽只应阻止新请求，已核组的结果和预算原因须保留：%v、%v", checks, err)
	}
}
