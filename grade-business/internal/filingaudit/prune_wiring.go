package filingaudit

import (
	"context"
	"slices"
	"time"
)

// prunedRulesKey 承载本批次已由本地确定性规则结清、无需再送模型的规则结论。
type prunedRulesKey struct{}

// withPrunedRules 用途 把本地剪枝结论绑定到本次审核上下文。
func withPrunedRules(ctx context.Context, results map[string]Result) context.Context {
	if len(results) == 0 {
		return ctx
	}
	return context.WithValue(ctx, prunedRulesKey{}, results)
}

// prunedRuleResults 用途 读取本批次已本地结清的规则结论。
func prunedRuleResults(ctx context.Context) map[string]Result {
	results, _ := ctx.Value(prunedRulesKey{}).(map[string]Result)
	return results
}

// requestedDocumentRules 用途 返回仍需送模型的规则；未启用剪枝时保持完整目录。
func requestedDocumentRules(ctx context.Context, kind string) []Rule {
	pruned := prunedRuleResults(ctx)
	if len(pruned) == 0 {
		return documentRules(kind)
	}
	return slices.DeleteFunc(documentRules(kind), func(rule Rule) bool {
		_, settled := pruned[rule.ID]
		return settled
	})
}

// prunedCandidateResults 用途 在开启开关且本批全部为短文本主材料时，计算可安全跳过模型的本地结论。
// 参数 docs、unit 为原件与名录，d 提供分组判定。
// 返回值 规则到本地结论的映射；任一材料含图像、不可读、长文或需分组时返回空。
func (d *DeepSeek) prunedCandidateResults(docs []Document, unit Unit) map[string]Result {
	if !d.config.PruneLocalRules || len(docs) == 0 {
		return nil
	}
	for _, doc := range docs {
		if (doc.Kind != form && doc.Kind != report) || doc.UnreadableReason != "" {
			return nil
		}
	}
	results := make(map[string]Result)
	for _, candidate := range StrictPruneCandidates(docs, unit, time.Now()) {
		if candidate.Result.Status == "manual" || !callSitePrunable(candidate.Result) {
			continue
		}
		results[candidate.RuleID] = candidate.Result
	}
	return results
}

// mergePrunedRuleChecks 用途 把本地剪枝结论补入逐件结果，恢复完整规则目录供后续终审与发布。
func mergePrunedRuleChecks(ctx context.Context, kind string, checks []Result) []Result {
	pruned := prunedRuleResults(ctx)
	if len(pruned) == 0 {
		return checks
	}
	present := make(map[string]bool, len(checks))
	for _, check := range checks {
		present[check.RuleID] = true
	}
	for _, rule := range documentRules(kind) {
		result, settled := pruned[rule.ID]
		if settled && !present[rule.ID] {
			checks = append(checks, result)
		}
	}
	return checks
}

// mergeSettledRuleChecks 用途 终审后把本地结清结论按“缺陷优先、模型缺陷保留”合并回完整结果。
// 参数 checks 为终审结果，settled 为本批本地结清的规则结论。
// 返回值 按规则目录排序的结果；本地缺陷可覆盖模型通过/待核，模型已证实缺陷不被本地通过掩盖。
func mergeSettledRuleChecks(checks []Result, settled map[string]Result) []Result {
	if len(settled) == 0 {
		return checks
	}
	items := make(map[string]Result, len(checks))
	putRuleResults(items, checks)
	for ruleID, local := range settled {
		existing, ok := items[ruleID]
		if !ok {
			items[ruleID] = local
			continue
		}
		if local.Status == "fail" && existing.Status == "fail" {
			// 两侧都证实缺陷时保留双方证据与说明，避免本地独立发现被模型结论覆盖。
			items[ruleID] = mergeProvenIssues(existing, local)
			continue
		}
		if local.Status == "fail" && existing.Status != "fail" {
			items[ruleID] = local
			continue
		}
		if existing.Status == "manual" && local.Status != "manual" {
			items[ruleID] = local
		}
	}
	return orderedRules(items, catalog)
}

// settledTerminalRules 用途 终审前移除已由本地确定性规则结清的规则，并把结论记入复用集合。
// 参数 ctx 携带本地结清结果，rules 为终审待审规则，reused 为本地确定性复用集合。
// 返回值 仍需终审模型的规则；无剪枝时原样返回。
func settledTerminalRules(ctx context.Context, rules []Rule, reused []Result) ([]Rule, []Result) {
	settled := prunedRuleResults(ctx)
	if len(settled) == 0 {
		return rules, reused
	}
	for ruleID, result := range settled {
		if !slices.ContainsFunc(reused, func(item Result) bool { return item.RuleID == ruleID }) {
			reused = append(reused, result)
		}
	}
	rules = slices.DeleteFunc(slices.Clone(rules), func(rule Rule) bool {
		_, pruned := settled[rule.ID]
		return pruned
	})
	return rules, reused
}
