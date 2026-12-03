package precheck

import (
	"slices"
	"strconv"
	"strings"

	"grade-business/internal/filingaudit"
	"grade-business/internal/privacy"
)

// recommendationIssues 用途 按存档标识去重并区分明确缺陷与人工待核。
// 参数 issues 为已持久化的逐条快照。
// 返回值 保留原证据和顺序的已确认问题及待核事项，覆盖缺口独立展示。
func recommendationIssues(issues []filingaudit.Issue) (confirmed, pending []filingaudit.Issue) {
	seen := make(map[string]bool, len(issues))
	for _, issue := range issues {
		if issue.ID == "" || issue.Kind == "coverage" || seen[issue.ID] ||
			issue.Status == "pending" && filingaudit.IsIncompleteRuleMessage(issue.Message) {
			continue
		}
		if shortConclusion(issue.Message) == "" {
			continue
		}
		seen[issue.ID] = true
		switch issue.Status {
		case "confirmed":
			confirmed = append(confirmed, issue)
		case "pending":
			pending = append(pending, issue)
		}
	}
	return confirmed, pending
}

// recommendationSummary 用途 将当前建议的实际依据汇总为一句话。
// 参数 rec、job 为当前审核建议和任务，coverageUncertain 表示覆盖范围待确认，
// legacy 表示此批次仅有规则级结果。
// 返回值 可直接显示的审核结论。
func recommendationSummary(rec *Recommendation, job Job, coverageUncertain, legacy bool) string {
	if rec.Action == "pass" {
		return "必传材料齐全，适用的审核项均通过。"
	}
	var parts []string
	if len(rec.MissingMaterials) > 0 {
		parts = append(parts, "缺少"+conclusionList(rec.MissingMaterials, 3, "份必传材料"))
	}
	if len(rec.ConfirmedIssues) > 0 {
		parts = append(parts, "已确认"+issueConclusionList(rec.ConfirmedIssues, 3, "项需补正问题"))
	}
	if len(rec.PendingIssues) > 0 {
		parts = append(parts, "需人工核实"+issueConclusionList(rec.PendingIssues, 2, "项"))
	}
	if legacy && len(rec.FailedChecks) > 0 {
		parts = append(parts, "规则级补正提示为"+conclusionList(rec.FailedChecks, 3, "项规则"))
	}
	if legacy && len(rec.ManualChecks) > 0 {
		parts = append(parts, "规则级人工复核提示为"+conclusionList(rec.ManualChecks, 2, "项规则"))
	}
	switch {
	case coverageUncertain:
		parts = append(parts, "材料审核覆盖情况待核实")
	case rec.Incomplete || job.MaterialReviewTotal > 0 && job.Source != "deepseek":
		parts = append(parts, "部分材料或审核项尚待核验")
	case len(parts) == 0:
		parts = append(parts, "请查阅规则级记录并人工复核")
	}
	return privacy.MaskIdentityNumbers(strings.Join(parts, "，")) + "。"
}

// issueConclusionList 用途 使用和公开明细相同的逐条快照概括问题。
// 参数 issues 为相同状态的明细，limit 为展示数量，suffix 为计数单位和说明。
// 返回值 保留明细总数的简短结论。
func issueConclusionList(issues []filingaudit.Issue, limit int, suffix string) string {
	details := make([]string, 0, len(issues))
	for _, issue := range issues {
		details = append(details, shortConclusion(issue.Message))
	}
	return conclusionList(details, limit, suffix)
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
