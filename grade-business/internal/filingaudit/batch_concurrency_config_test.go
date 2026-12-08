package filingaudit

import (
	"context"
	"strings"
	"testing"
	"time"
)

// TestMaxBatchConcurrencyConfig 用途 验证新配置进入生产严格通道的工作槽和全局准入。
// 参数 t 为无外部调用的配置和调度器测试。
// 返回值 无。
func TestMaxBatchConcurrencyConfig(t *testing.T) {
	for _, test := range []struct {
		name, config string
		limit        int
	}{
		{"default", `{"global_model_concurrency":3}`, 4},
		{"requested", `{"max_batch_concurrency":5,"global_model_concurrency":3}`, 5},
		{"lower", `{"max_batch_concurrency":3,"case_model_concurrency":3,"global_model_concurrency":3}`, 3},
		{"legacy", `{"case_model_concurrency":2,"global_model_concurrency":3}`, 2},
	} {
		t.Run(test.name, func(t *testing.T) {
			config, err := readDeepSeekConfig(strings.NewReader(test.config))
			if err != nil {
				t.Fatal(err)
			}
			prepared := newDeepSeek(config.DeepSeekConfig, "fixture").WithDefaultCaseConcurrency(2).WithDefaultSemanticBundles()
			if !prepared.productionSemantic || prepared.semanticSlots() != test.limit || prepared.provider.caseLimit != test.limit ||
				prepared.config.GlobalModelConcurrency != 3 || prepared.provider.limit != 3 {
				t.Fatalf("expected strict case limit %d under global 3, got workers %d and provider %+v",
					test.limit, prepared.semanticSlots(), prepared.provider)
			}
		})
	}
}

// TestMaxBatchConcurrencyRejectsAmbiguousConfig 用途 验证越界和互斥配置在读取时明确失败。
// 参数 t 为仅使用内存合成配置的测试。
// 返回值 无。
func TestMaxBatchConcurrencyRejectsAmbiguousConfig(t *testing.T) {
	for _, input := range []string{`{"max_batch_concurrency":6}`, `{"max_batch_concurrency":-1}`,
		`{"max_batch_concurrency":4,"case_model_concurrency":3}`} {
		if _, err := readDeepSeekConfig(strings.NewReader(input)); err == nil {
			t.Errorf("expected invalid batch concurrency: %s", input)
		}
	}
}

// TestMaxBatchConcurrencyGetsFiveSimultaneousSlots 用途 验证一个案件能同时领到五个请求名额。
// 参数 t 为不访问模型且使用真实准入队列的测试。
// 返回值 无。
func TestMaxBatchConcurrencyGetsFiveSimultaneousSlots(t *testing.T) {
	config, err := readDeepSeekConfig(strings.NewReader(`{"max_batch_concurrency":5,"global_model_concurrency":6}`))
	if err != nil {
		t.Fatal(err)
	}
	model := newDeepSeek(config.DeepSeekConfig, "fixture").WithDefaultSemanticBundles()
	ctx, cancel := context.WithTimeout(model.providerJobContext(t.Context()), 2*time.Second)
	defer cancel()
	started := make(chan func(), 5)
	for range model.semanticSlots() {
		go func() {
			_, release, err := model.providerAdmit(ctx, nil)
			if err != nil {
				return
			}
			started <- release
		}()
	}
	for range 5 {
		select {
		case release := <-started:
			defer release()
		case <-ctx.Done():
			t.Fatal("five requests could not acquire simultaneously within one case")
		}
	}
}
