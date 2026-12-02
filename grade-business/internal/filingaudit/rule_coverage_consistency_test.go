package filingaudit

import (
	"slices"
	"testing"
)

// TestMainMaterialRulesAndGroupsMatchCatalog 用途 验证两类主材料和分组审核使用同一套正式规则。
// 参数 t 为规则目录一致性的测试上下文。
// 返回值 无。
func TestMainMaterialRulesAndGroupsMatchCatalog(t *testing.T) {
	rules := Rules()
	for _, kind := range []string{form, report} {
		if !slices.Equal(documentRules(kind), rules) {
			t.Fatalf("主材料 %s 应使用完整规则目录", kind)
		}
	}
	seen := make(map[string]int, len(rules))
	for _, group := range auditRuleGroups {
		for _, id := range group.rules {
			seen[id]++
		}
	}
	if len(seen) != len(rules) {
		t.Fatalf("分组的审核规则与正式目录不一致：%v", seen)
	}
	for _, rule := range rules {
		if seen[rule.ID] != 1 {
			t.Fatalf("规则 %s 应在固定分组中恰好出现一次", rule.ID)
		}
	}
}

// TestAuditCoverageRejectsMissingRuleHiddenByDuplicate 用途 验证重复结论不能补齐目录缺项。
// 参数 t 为规则覆盖计算的测试上下文。
// 返回值 无。
func TestAuditCoverageRejectsMissingRuleHiddenByDuplicate(t *testing.T) {
	rules := Rules()
	checks := make([]Result, 0, len(rules))
	for _, rule := range rules[:len(rules)-1] {
		checks = append(checks, Result{RuleID: rule.ID, Status: "manual", Message: "字段缺少原件依据"})
	}
	checks = append(checks, checks[0])
	missing := rules[len(rules)-1].ID
	coverage := AuditCoverage(nil, BatchResult{}, checks, true)
	if coverage.Status != "partial" || !slices.ContainsFunc(coverage.RuleExecutions, func(rule RuleExecution) bool {
		return rule.RuleID == missing && rule.Status == "execution_failed"
	}) {
		t.Fatalf("应按正式规则标识发现缺项：%+v", coverage)
	}
}

// TestBatchCheckpointIncludesComparisonContract 用途 验证旧整批结果不能跳过逐规则跨材料核对。
// 参数 t 为检查点键兼容性的测试上下文。
// 返回值 无。
func TestBatchCheckpointIncludesComparisonContract(t *testing.T) {
	model := newDeepSeek(defaultDeepSeekConfig(), "fixture-key")
	unit := Unit{Name: "合成单位"}
	batch, documents, err := model.checkpointKeys(checkpointDocuments(), unit)
	if err != nil {
		t.Fatal(err)
	}
	cfg := model.config
	common, err := fingerprint(checkpointProtocol, cfg.Model, cfg.MaxTokens, cfg.ReportMaxTokens,
		cfg.SummaryMaxTokens, cfg.RetryMaxTokens, auditSystemPrompt, Rules(), unit)
	if err != nil {
		t.Fatal(err)
	}
	legacy, err := fingerprint("batch", common, cfg.ReasoningEffort, summaryReviewPrompt, documents)
	if err != nil {
		t.Fatal(err)
	}
	if batch == legacy {
		t.Fatal("修改比较协议后不能命中旧整批结果")
	}
}
