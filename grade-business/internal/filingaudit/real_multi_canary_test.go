package filingaudit

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"testing"
	"time"
)

// TestRealMultiObjectImageCanary 用途 多对象+含图像条目开启剪枝的真实模型 canary。
func TestRealMultiObjectImageCanary(t *testing.T) {
	if os.Getenv("REAL_MULTI_CANARY") != "1" {
		t.Skip("set REAL_MULTI_CANARY=1")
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
	formA := auditFixture(form, "甲备案表.docx", "定级对象编号：26001", "定级对象名称：甲系统",
		"单位名称：错误单位", "统一社会信用代码：WRONG-A")
	formA.Images = append(formA.Images, Image{Approved: false, RuleID: "seals", Location: "第 1 段"})
	reportA := auditFixture(report, "甲报告.docx", "定级对象编号：26001", "定级对象名称：甲系统")
	formB := auditFixture(form, "乙备案表.docx", "定级对象编号：26002", "定级对象名称：乙系统",
		"单位名称：错误单位", "统一社会信用代码：WRONG-B")
	reportB := auditFixture(report, "乙报告.docx", "定级对象编号：26002", "定级对象名称：乙系统")
	docs := []Document{formA, reportA, formB, reportB}
	unit := Unit{Name: "正确单位", Code: "RIGHT-CODE-0001"}
	config := defaultDeepSeekConfig()
	config.Model = cfg.Model
	config.ReasoningEffort, config.DocumentReasoningEffort = "low", "low"
	config.TimeoutSeconds = 150
	config.MaxBatchModelCalls = 20
	config.CaseModelConcurrency = 2
	config.PruneLocalRules = true
	config.ObjectScopedSources = true
	model := newDeepSeek(config, cfg.APIKey)
	if _, ok := model.prunedCandidateResults(docs, unit)[UnitInformationRuleID]; !ok {
		t.Fatal("多对象 canary 未形成单位信息候选")
	}
	var usages []Usage
	ctx := WithUsageObserver(t.Context(), func(_ context.Context, usage Usage) {
		usages = append(usages, usage)
		fmt.Printf("CANARY CALL stage=%s outcome=%s ms=%d prompt=%d completion=%d\n", usage.Stage, usage.Outcome, usage.DurationMS, usage.PromptTokens, usage.CompletionTokens)
	})
	start := time.Now()
	result, err := model.AssessWithCheckpoints(ctx, docs, unit, func(stage string, reviews []MaterialReview, total int) error {
		fmt.Printf("CANARY STAGE %s reviews=%d total=%d\n", stage, len(reviews), total)
		return nil
	}, memoryReviewCheckpoints{results: make(map[string]BatchResult)})
	var prompt, completion int64
	for _, usage := range usages {
		prompt += usage.PromptTokens
		completion += usage.CompletionTokens
	}
	fmt.Printf("CANARY RESULT elapsed=%s calls=%d prompt=%d completion=%d checks=%d err=%v\n", time.Since(start), len(usages), prompt, completion, len(result.Checks), err)
	if err != nil || len(result.Checks) != 12 {
		t.Fatalf("canary 结果异常：checks=%d err=%v", len(result.Checks), err)
	}
}
