package precheck

import (
	"slices"
	"testing"

	"grade-business/internal/filingaudit"
)

// cleanPrecheckJob 构造一份完全自洽的已发布批次，供校验测试按需破坏单项。
// 参数 无。
// 返回值 规则结论、执行记录、覆盖与建议计数彼此一致的审核快照。
func cleanPrecheckJob() Job {
	rules := filingaudit.Rules()
	checks := make([]filingaudit.Result, 0, len(rules))
	executions := make([]filingaudit.RuleExecution, 0, len(rules))
	for _, rule := range rules {
		checks = append(checks, filingaudit.Result{RuleID: rule.ID, Status: "pass",
			Evidence: []filingaudit.Evidence{{Quote: "定级对象为示例系统", Kind: "text"}}})
		executions = append(executions, filingaudit.RuleExecution{RuleID: rule.ID, Title: rule.Title, Status: "checked"})
	}
	job := Job{Status: "succeeded", Checks: checks,
		Coverage: &filingaudit.Coverage{Status: "complete", RuleExecutions: executions}}
	job.Advice = &Recommendation{Action: "pass", RuleCounts: RuleCounts{Verified: len(rules)}}
	return job
}

// verificationCodes 提取校验结果中的错误码集合。
// 参数 problems 为校验返回的不一致清单。
// 返回值 按顺序排列的问题码。
func verificationCodes(problems []PrecheckVerification) []string {
	codes := make([]string, 0, len(problems))
	for _, problem := range problems {
		codes = append(codes, problem.Code)
	}
	return codes
}

// TestVerifyPrecheckAcceptsConsistentJob 验证自洽批次不产生任何问题。
func TestVerifyPrecheckAcceptsConsistentJob(t *testing.T) {
	if problems := VerifyPrecheck(cleanPrecheckJob()); len(problems) != 0 {
		t.Fatalf("自洽批次不应报告问题，实际 = %v", verificationCodes(problems))
	}
}

// TestVerifyPrecheckReportsProjectionDrift 验证各处投影漂移都能被发现。
func TestVerifyPrecheckReportsProjectionDrift(t *testing.T) {
	tests := []struct {
		name    string
		prepare func(*Job)
		want    string
	}{
		{"缺少引文的确定性结论", func(job *Job) { job.Checks[0].Evidence = nil }, "conclusion_without_quote"},
		{"重复的规则结论", func(job *Job) { job.Checks = append(job.Checks, job.Checks[0]) }, "check_duplicate"},
		{"覆盖状态与缺口矛盾", func(job *Job) {
			job.Coverage.Gaps = []filingaudit.CoverageGap{{Reason: "某页无可读取文字"}}
		}, "coverage_complete_with_gaps"},
		{"非法问题标识", func(job *Job) {
			job.Issues = []filingaudit.Issue{{ID: "not-a-digest", Kind: "defect", Status: "confirmed", Message: "缺少签章",
				Evidence: []filingaudit.Evidence{{Quote: "签章页", Kind: "text"}}}}
		}, "issue_id_invalid"},
		{"已确认缺陷缺少引文", func(job *Job) {
			job.Issues = []filingaudit.Issue{{ID: issueDigest("a"), Kind: "defect", Status: "confirmed", Message: "缺少签章",
				Evidence: []filingaudit.Evidence{{Kind: "image_location"}}}}
		}, "confirmed_issue_without_quote"},
		{"执行记录数量与目录不符", func(job *Job) {
			job.Coverage.RuleExecutions = job.Coverage.RuleExecutions[1:]
		}, "rule_execution_count"},
		{"问题归属越界", func(job *Job) {
			job.ResultSHA256 = issueDigest("c")
			job.Issues = []filingaudit.Issue{{ID: issueDigest("b"), Kind: "pending", Status: "pending", RuleID: "assets",
				Message: "表五01附件名称空白", Evidence: []filingaudit.Evidence{{Quote: "表五", Kind: "text"}}}}
		}, "issue_rule_scope_mismatch"},
		{"执行记录出现未知规则", func(job *Job) {
			job.Coverage.RuleExecutions[0].RuleID = "not_a_rule"
		}, "rule_execution_unknown"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			job := cleanPrecheckJob()
			test.prepare(&job)
			codes := verificationCodes(VerifyPrecheck(job))
			if !slices.Contains(codes, test.want) {
				t.Fatalf("期望包含 %s，实际 = %v", test.want, codes)
			}
		})
	}
}

// TestVerifyPrecheckSkipsScopeCheckForLegacyBatch 验证没有结果摘要的历史批次不报归属越界。
func TestVerifyPrecheckSkipsScopeCheckForLegacyBatch(t *testing.T) {
	job := cleanPrecheckJob()
	job.Issues = []filingaudit.Issue{{ID: issueDigest("d"), Kind: "pending", Status: "pending", RuleID: "assets",
		Message: "表五01附件名称空白", Evidence: []filingaudit.Evidence{{Quote: "表五", Kind: "text"}}}}
	for _, problem := range VerifyPrecheck(job) {
		if problem.Code == "issue_rule_scope_mismatch" {
			t.Fatal("历史批次不应报问题归属越界")
		}
	}
}

// TestVerifyPrecheckSkipsUnfinishedJob 验证未完成或已过期的批次不做校验。
func TestVerifyPrecheckSkipsUnfinishedJob(t *testing.T) {
	for _, job := range []Job{{Status: "running"}, {Status: "failed"}, {Status: "succeeded", Stale: true}} {
		if problems := VerifyPrecheck(job); len(problems) != 0 {
			t.Fatalf("未完成批次 %s 不应校验，实际 = %v", job.Status, verificationCodes(problems))
		}
	}
}

// issueDigest 生成一个符合发布格式的 64 位小写十六进制问题标识。
// 参数 seed 为用于区分不同问题的单字符。
// 返回值 64 位十六进制摘要。
func issueDigest(seed string) string {
	id := ""
	for len(id) < 64 {
		id += seed
	}
	return id[:64]
}

// TestVerifyPrecheckReportsMissingCoverage 验证没有覆盖记录的批次只报一条缺口说明。
func TestVerifyPrecheckReportsMissingCoverage(t *testing.T) {
	job := cleanPrecheckJob()
	job.Coverage = nil
	if codes := verificationCodes(VerifyPrecheck(job)); !slices.Equal(codes, []string{"coverage_missing"}) {
		t.Fatalf("缺少覆盖记录时应只报 coverage_missing，实际 = %v", codes)
	}
	job.Coverage = &filingaudit.Coverage{Status: "unknown"}
	if codes := verificationCodes(VerifyPrecheck(job)); !slices.Equal(codes, []string{"coverage_missing"}) {
		t.Fatalf("覆盖状态未知时应只报 coverage_missing，实际 = %v", codes)
	}
}

// TestGapCodesDedupesAndSkipsUnclassified 验证缺口类别去重、保序并跳过未分类缺口。
func TestGapCodesDedupesAndSkipsUnclassified(t *testing.T) {
	gaps := []filingaudit.CoverageGap{
		{Kind: filingaudit.GapKindBudgetSkipped},
		{Kind: filingaudit.GapKindBudgetSkipped},
		{Kind: ""},
		{Kind: filingaudit.GapKindUnreadable},
	}
	want := []string{string(filingaudit.GapKindBudgetSkipped), string(filingaudit.GapKindUnreadable)}
	if got := gapCodes(gaps); !slices.Equal(got, want) {
		t.Fatalf("gapCodes = %v，期望 %v", got, want)
	}
	if got := gapCodes(nil); len(got) != 0 {
		t.Fatalf("无缺口时应为空，实际 = %v", got)
	}
}
