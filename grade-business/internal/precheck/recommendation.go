package precheck

import (
	"slices"
	"strings"

	"grade-business/internal/filingaudit"
)

// Recommendation 汇总当前预审的审核建议及可核对的待办项。
type Recommendation struct {
	Action              string     `json:"action"`
	Summary             string     `json:"summary"`
	MissingMaterials    []string   `json:"missingMaterials,omitempty"`
	FailedChecks        []string   `json:"failedChecks,omitempty"`
	ManualChecks        []string   `json:"manualChecks,omitempty"`
	Incomplete          bool       `json:"incomplete,omitempty"`
	RuleCounts          RuleCounts `json:"ruleCounts"`
	ConfirmedIssueCount int        `json:"confirmedIssueCount"`
	PendingIssueCount   int        `json:"pendingIssueCount"`
}

// RuleCounts 分别记录有确定结论、待复核、不适用及缺少结论的规则数量。
type RuleCounts struct {
	Verified      int `json:"verified"`
	Pending       int `json:"pending"`
	NotApplicable int `json:"notApplicable"`
	WithoutResult int `json:"withoutResult"`
}

// recommendReview 从当前已完成任务的缺件与内容检查得出建议。
// 参数 job 为携带结果和过期状态的预审任务。
// 返回值 当前任务的审核建议及简明结论，未完成或已过期时为空。
func recommendReview(job Job) *Recommendation {
	if job.Status != "succeeded" || job.Stale {
		return nil
	}
	recommendation := &Recommendation{Action: "pass"}
	coverageUncertain := job.Coverage == nil ||
		job.Coverage.Status != "complete" || len(job.Coverage.Gaps) != 0
	recommendation.Incomplete = coverageUncertain || (job.Source == "deepseek" && job.Fallback != "") ||
		slices.ContainsFunc(job.MaterialReviews, func(material filingaudit.MaterialReview) bool {
			return material.Status == "unreadable" || material.Status == "failed"
		})
	for _, finding := range job.Findings {
		if strings.HasSuffix(finding.RuleID, ".missing") {
			material := strings.TrimSpace(strings.TrimPrefix(finding.Message, "缺少"))
			recommendation.MissingMaterials = append(recommendation.MissingMaterials, material)
		}
	}
	issues := summarizeAuditIssues(job)
	recommendation.ConfirmedIssueCount = len(issues.defects)
	recommendation.PendingIssueCount = len(issues.pending)
	var executions []filingaudit.RuleExecution
	if job.Coverage != nil {
		executions = job.Coverage.RuleExecutions
	}
	otherDefects, otherPending := recommendation.countRules(job.Checks, executions, issues)
	switch {
	case len(recommendation.MissingMaterials) > 0 || len(recommendation.FailedChecks) > 0 ||
		recommendation.ConfirmedIssueCount > 0:
		recommendation.Action = "correct"
	case recommendation.Incomplete || len(recommendation.ManualChecks) > 0 ||
		recommendation.PendingIssueCount > 0 ||
		job.MaterialReviewTotal > 0 && job.Source != "deepseek":
		recommendation.Action = "manual_review"
	}
	recommendation.Summary = recommendationSummary(recommendation, job, coverageUncertain,
		append(issues.defects, otherDefects...), append(issues.pending, otherPending...))
	return recommendation
}

// countRules 用途 按规则目录统计结论并补充仅有规则级信息的旧结果。
// 参数 results 为批次规则结果，executions 为服务端核验后的执行状态，issues 为已按状态展开的逐条发现。
// 返回值 两类缺少独立问题明细的规则说明，按补正、待核顺序返回。
func (recommendation *Recommendation) countRules(results []filingaudit.Result, executions []filingaudit.RuleExecution,
	issues auditIssueSummary,
) ([]string, []string) {
	checks := make(map[string]filingaudit.Result, len(results))
	for _, check := range results {
		if previous, exists := checks[check.RuleID]; exists {
			recommendation.Incomplete = true
			if previous.Status == "fail" {
				continue
			}
		}
		checks[check.RuleID] = check
	}
	states := make(map[string]string, len(executions))
	for _, execution := range executions {
		states[execution.RuleID] = execution.Status
	}
	var otherDefects, otherPending []string
	for _, rule := range filingaudit.Rules() {
		check := checks[rule.ID]
		switch states[rule.ID] {
		case "execution_failed":
			check.Status = ""
		case "insufficient_evidence":
			if check.Status != "manual" {
				check.Status, check.Message = "manual", ""
			}
		case "":
			if check.Status == "manual" && filingaudit.IsIncompleteRuleMessage(check.Message) {
				check.Status = ""
			}
		}
		switch check.Status {
		case "pass":
			recommendation.RuleCounts.Verified++
		case "not_applicable":
			recommendation.RuleCounts.NotApplicable++
		case "fail":
			recommendation.RuleCounts.Verified++
			recommendation.FailedChecks = append(recommendation.FailedChecks, rule.Title)
			if !issues.confirmedRules[rule.ID] {
				otherDefects = append(otherDefects, conclusionDetail(check, rule.Title+"存在不符合项"))
			}
		case "manual":
			recommendation.RuleCounts.Pending++
			recommendation.ManualChecks = append(recommendation.ManualChecks, rule.Title)
			if !issues.pendingRules[rule.ID] {
				otherPending = append(otherPending, conclusionDetail(check, rule.Title))
			}
		default:
			recommendation.RuleCounts.WithoutResult++
			recommendation.Incomplete = true
		}
	}
	return otherDefects, otherPending
}
