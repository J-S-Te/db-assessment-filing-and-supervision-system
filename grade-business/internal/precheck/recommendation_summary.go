package precheck

import (
	"slices"
	"strconv"
	"strings"

	"grade-business/internal/filingaudit"
	"grade-business/internal/privacy"
)

type auditIssueSummary struct {
	defects, pending             []string
	confirmedRules, pendingRules map[string]bool
}

// summarizeAuditIssues 用途 从批次快照提炼独立缺陷和待核事项，兼容旧版规则结果。
// 参数 job 为已保存的预审批次及其证据。
// 返回值 按问题编号去重后的两类描述及已具备明细的规则。
func summarizeAuditIssues(job Job) auditIssueSummary {
	result := auditIssueSummary{confirmedRules: make(map[string]bool), pendingRules: make(map[string]bool)}
	issues := job.Issues
	if issues == nil {
		issues = filingaudit.AuditIssues(job.Checks, nil)
	}
	seen := make(map[string]bool, len(issues))
	for _, issue := range issues {
		if issue.Kind == "coverage" || seen[issue.ID] ||
			issue.Status == "pending" && filingaudit.IsIncompleteRuleMessage(issue.Message) {
			continue
		}
		detail := shortConclusion(issue.Message)
		if detail == "" {
			continue
		}
		seen[issue.ID] = true
		switch issue.Status {
		case "confirmed":
			result.defects = append(result.defects, detail)
			result.confirmedRules[issue.RuleID] = true
		case "pending":
			result.pending = append(result.pending, detail)
			result.pendingRules[issue.RuleID] = true
		}
	}
	return result
}

// recommendationSummary 用途 将当前建议的实际依据汇总为一句话。
// 参数 rec、job 为当前审核建议和任务，coverageUncertain 表示覆盖范围待确认，
// defects、pending 为已确认问题和待核事项。
// 返回值 可直接显示的审核结论。
func recommendationSummary(rec *Recommendation, job Job, coverageUncertain bool, defects, pending []string) string {
	if rec.Action == "pass" {
		return "必传材料齐全，适用的审核项均通过。"
	}
	var parts []string
	if len(rec.MissingMaterials) > 0 {
		parts = append(parts, "缺少"+conclusionList(rec.MissingMaterials, 3, "份必传材料"))
	}
	if len(defects) > 0 {
		parts = append(parts, "已确认"+conclusionList(defects, 3, "项需补正问题"))
	}
	if len(pending) > 0 {
		parts = append(parts, "需人工核实"+conclusionList(pending, 2, "项"))
	}
	switch {
	case coverageUncertain:
		parts = append(parts, "材料审核覆盖情况待核实")
	case rec.Incomplete || job.MaterialReviewTotal > 0 && job.Source != "deepseek":
		parts = append(parts, "部分材料或审核项尚待核验")
	}
	return privacy.MaskIdentityNumbers(strings.Join(parts, "，")) + "。"
}

// conclusionDetail 用途 提取与该项最终状态一致的简短事实。
// 参数 check 为已核验的规则结论，fallback 为没有可概括内容时的审核项说明。
// 返回值 优先使用带对应标签的问题，兼容历史无标签说明。
func conclusionDetail(check filingaudit.Result, fallback string) string {
	prefixes := []string{"【待核实】", "【新增待核实】", "【待比对】"}
	if check.Status == "fail" {
		prefixes = []string{"【明确缺陷】", "【跨材料缺陷】", "【前后不一致】"}
	}
	var plain string
	for line := range strings.SplitSeq(check.Message, "\n") {
		line = strings.TrimSpace(line)
		for _, prefix := range prefixes {
			if detail, ok := strings.CutPrefix(line, prefix); ok {
				if summary := shortConclusion(detail); summary != "" {
					return summary
				}
			}
		}
		if plain == "" && !strings.HasPrefix(line, "【") && !strings.HasPrefix(line, "建议") {
			plain = shortConclusion(line)
		}
	}
	if plain == "" || filingaudit.IsIncompleteRuleMessage(plain) {
		return fallback
	}
	return plain
}

// shortConclusion 用途 从审核说明取第一句并限制面板中单项的长度。
// 参数 text 为已有的缺陷或待核说明。
// 返回值 可拼入汇总结论的文字短语。
func shortConclusion(text string) string {
	text, _, _ = strings.Cut(privacy.MaskIdentityNumbers(text), "。")
	text = strings.Trim(text, " \t，；;.!！？")
	text = strings.NewReplacer("；", "，", ";", "，").Replace(text)
	if chars := []rune(text); len(chars) > 72 {
		text = string(chars[:72]) + "…"
	}
	return text
}

// conclusionList 用途 列出主要问题并注明简报所概括的数量。
// 参数 details 为已确认同一类别的说明，limit 为显示上限，unit 为数量后缀。
// 返回值 供一句话结论使用的短语。
func conclusionList(details []string, limit int, unit string) string {
	var unique []string
	for _, detail := range details {
		if !slices.Contains(unique, detail) {
			unique = append(unique, detail)
		}
	}
	if len(unique) <= limit && len(unique) == len(details) {
		return strings.Join(unique, "、")
	}
	return strings.Join(unique[:min(len(unique), limit)], "、") +
		"等 " + strconv.Itoa(len(details)) + " " + unit
}
