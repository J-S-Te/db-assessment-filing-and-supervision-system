package filingaudit

import (
	"context"
	"encoding/json"
	"os"
	"sort"
	"testing"
	"time"
)

// TestRealCaseBenchmark 用途 用本地配置对合成单案跑真实模型，记录耗时、调用数与 token。
func TestRealCaseBenchmark(t *testing.T) {
	if os.Getenv("REAL_BENCH") != "1" {
		t.Skip("set REAL_BENCH=1")
	}
	raw, err := os.ReadFile("../../config/filing-audit.deepseek.local.json")
	if err != nil {
		t.Fatal(err)
	}
	var cfg struct {
		APIKey         string `json:"api_key"`
		Model          string `json:"model"`
		TimeoutSeconds int    `json:"timeout_seconds"`
	}
	if err := json.Unmarshal(raw, &cfg); err != nil || cfg.APIKey == "" {
		t.Fatalf("配置不可用：%v", err)
	}
	docs := []Document{
		goldenForm("26001", "甲业务系统", "第二级", [4]string{"1个", "0个", "0个", "0个"}),
		goldenReport("26001", "甲业务系统", "第二级", "", false),
	}
	unit := Unit{Name: "合成测试单位", Code: "TEST-CREDIT-1", District: "测试区"}
	var elapsed []time.Duration
	for run := 1; run <= 3; run++ {
		config := defaultDeepSeekConfig()
		config.Model = cfg.Model
		if cfg.TimeoutSeconds > 0 {
			config.TimeoutSeconds = cfg.TimeoutSeconds
		}
		config.CaseModelConcurrency = 2
		model := newDeepSeek(config, cfg.APIKey)
		var usages []Usage
		ctx := WithUsageObserver(t.Context(), func(_ context.Context, usage Usage) {
			usages = append(usages, usage)
		})
		store := memoryReviewCheckpoints{results: make(map[string]BatchResult)}
		start := time.Now()
		result, err := model.AssessWithCheckpoints(ctx, docs, unit, nil, store)
		took := time.Since(start)
		var prompt, completion, reasoning int64
		for _, usage := range usages {
			prompt += usage.PromptTokens
			completion += usage.CompletionTokens
			reasoning += usage.ReasoningTokens
		}
		t.Logf("run=%d elapsed=%s calls=%d prompt=%d completion=%d reasoning=%d checks=%d err=%v",
			run, took, len(usages), prompt, completion, reasoning, len(result.Checks), err)
		elapsed = append(elapsed, took)
	}
	sort.Slice(elapsed, func(i, j int) bool { return elapsed[i] < elapsed[j] })
	t.Logf("p50=%s p95=%s min=%s max=%s", elapsed[len(elapsed)/2], elapsed[len(elapsed)-1], elapsed[0], elapsed[len(elapsed)-1])
}
