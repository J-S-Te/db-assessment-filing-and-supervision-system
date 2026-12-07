package filingaudit

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"testing"
	"time"
)

// TestStablePruneTokenRound 用途 用最小稳定材料跑剪枝开启/关闭的真实 token 对照。
func TestStablePruneTokenRound(t *testing.T) {
	if os.Getenv("REAL_STABLE_TOKEN") != "1" {
		t.Skip("set REAL_STABLE_TOKEN=1")
	}
	raw, err := os.ReadFile("../../config/filing-audit.deepseek.local.json")
	if err != nil {
		t.Fatal(err)
	}
	var cfg struct {
		APIKey string `json:"api_key"`
		Model  string `json:"model"`
	}
	if err := json.Unmarshal(raw, &cfg); err != nil || cfg.APIKey == "" {
		t.Fatal(err)
	}
	form := auditFixture(form, "稳定备案表.docx", "定级对象编号：26001", "定级对象名称：甲业务系统",
		"单位名称：错误单位", "统一社会信用代码：WRONG-CODE-0001")
	report := auditFixture(report, "稳定报告.docx", "定级对象编号：26001", "定级对象名称：甲业务系统")
	docs := []Document{form, report}
	unit := Unit{Name: "正确单位", Code: "RIGHT-CODE-0001"}
	run := func(prune bool) (time.Duration, int, int64, int64) {
		config := defaultDeepSeekConfig()
		config.Model = cfg.Model
		config.ReasoningEffort, config.DocumentReasoningEffort = "low", "low"
		config.TimeoutSeconds = 120
		config.MaxBatchModelCalls = 16
		config.CaseModelConcurrency = 2
		config.PruneLocalRules = prune
		model := newDeepSeek(config, cfg.APIKey)
		if prune {
			if _, ok := model.prunedCandidateResults(docs, unit)[UnitInformationRuleID]; !ok {
				t.Fatal("稳定样本未形成单位信息剪枝候选")
			}
		}
		var usages []Usage
		ctx := WithUsageObserver(t.Context(), func(_ context.Context, usage Usage) {
			usages = append(usages, usage)
			fmt.Printf("CALL prune=%t stage=%s outcome=%s ms=%d prompt=%d completion=%d\n",
				prune, usage.Stage, usage.Outcome, usage.DurationMS, usage.PromptTokens, usage.CompletionTokens)
		})
		start := time.Now()
		result, err := model.AssessWithCheckpoints(ctx, docs, unit, func(stage string, reviews []MaterialReview, total int) error {
			fmt.Printf("STAGE %s reviews=%d total=%d\n", stage, len(reviews), total)
			return nil
		}, memoryReviewCheckpoints{results: make(map[string]BatchResult)})
		took := time.Since(start)
		var prompt, completion int64
		for _, usage := range usages {
			prompt += usage.PromptTokens
			completion += usage.CompletionTokens
		}
		fmt.Printf("RESULT prune=%t elapsed=%s calls=%d prompt=%d completion=%d checks=%d err=%v\n",
			prune, took, len(usages), prompt, completion, len(result.Checks), err)
		return took, len(usages), prompt, completion
	}
	onTook, onCalls, onPrompt, onCompletion := run(true)
	offTook, offCalls, offPrompt, offCompletion := run(false)
	fmt.Printf("COMPARE on=%s/%d/%d/%d off=%s/%d/%d/%d\n", onTook, onCalls, onPrompt, onCompletion, offTook, offCalls, offPrompt, offCompletion)
}
