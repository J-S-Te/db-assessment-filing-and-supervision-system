package precheck

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"grade-business/internal/filingaudit"
)

// TestRecommendationMatchesVerifiedIssues 用途 核对公开摘要、计数和明细都使用证据核验后的清单。
// 参数 t 为含 25 条已确认问题、两类待核内容和额外规则文字的测试上下文。
// 返回值 无。
func TestRecommendationMatchesVerifiedIssues(t *testing.T) {
	job := Job{Status: "succeeded", Source: "deepseek", Checks: []filingaudit.Result{
		{RuleID: "assets", Status: "fail", Message: "模型汇总把已确认问题写成 26 项"},
		{RuleID: "seals", Status: "fail", Message: "模型额外声称公章有问题"},
	}, Coverage: &filingaudit.Coverage{Status: "partial"}}
	for i := 1; i <= 25; i++ {
		job.Issues = append(job.Issues, filingaudit.Issue{ID: fmt.Sprintf("%064x", i),
			RuleID: "assets", Kind: "defect", Status: "confirmed", Message: fmt.Sprintf("原件问题 %d", i)})
	}
	job.Issues = append(job.Issues, job.Issues[0],
		filingaudit.Issue{ID: "manual", RuleID: "seals", Kind: "pending", Status: "pending", Message: "核对公章原件"},
		filingaudit.Issue{ID: "gap", Kind: "coverage", Status: "pending", Message: "材料扫描缺页"})
	response := httptest.NewRecorder()
	reply(response, 200, job, nil)
	var body struct {
		Advice struct {
			Summary        string              `json:"summary"`
			ConfirmedCount int                 `json:"confirmedIssueCount"`
			PendingCount   int                 `json:"pendingIssueCount"`
			Confirmed      []filingaudit.Issue `json:"confirmedIssues"`
			Pending        []filingaudit.Issue `json:"pendingIssues"`
		} `json:"recommendation"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	rec := body.Advice
	if !strings.Contains(rec.Summary, "等 25 项需补正问题") || strings.Contains(rec.Summary, "26") ||
		strings.Contains(rec.Summary, "模型额外声称") {
		t.Fatalf("摘要必须以证据核验后清单为准：%s", rec.Summary)
	}
	if rec.ConfirmedCount != 25 || len(rec.Confirmed) != 25 || rec.Confirmed[24].ID != job.Issues[24].ID ||
		rec.PendingCount != 1 || len(rec.Pending) != 1 || rec.Pending[0].ID != "manual" {
		t.Fatalf("计数、明细、问题标识必须来自原快照：%+v", rec)
	}
}

// TestLegacyRecommendationKeepsRuleHints 用途 验证没有逐条快照的旧审核仍有规则提示且不会生成问题。
// 参数 t 为旧版带引文的规则级结论及公开响应验证上下文。
// 返回值 无。
func TestLegacyRecommendationKeepsRuleHints(t *testing.T) {
	job := Job{Status: "succeeded", Checks: []filingaudit.Result{
		{RuleID: "assets", Status: "fail", Message: "模型声称共有 26 项问题，资产编号不一致",
			Evidence: []filingaudit.Evidence{{Quote: "资产编号不一致"}}},
		{RuleID: "seals", Status: "manual", Message: "报告现场用章待核实"},
	}}
	got := recommendReview(job)
	if got.ConfirmedIssueCount != 0 || got.PendingIssueCount != 0 {
		t.Fatalf("旧批次没有逐条快照，不应生成逐条记录：%+v", got)
	}
	if len(got.FailedChecks) != 1 || len(got.ManualChecks) != 1 ||
		!strings.Contains(got.Summary, "规则级补正提示为被测对象资产") ||
		!strings.Contains(got.Summary, "规则级人工复核提示为报告用章") ||
		strings.Contains(got.Summary, "26 项问题") {
		t.Fatalf("旧批次应保留规则级审核提示：%+v", got)
	}
}

// TestLegacyIdentityRecommendationKeepsCombinedResult 用途 验证历史合并规则仍按原审核目录计数。
// 参数 t 为带合并规则的历史预审结果测试上下文。
// 返回值 无。
func TestLegacyIdentityRecommendationKeepsCombinedResult(t *testing.T) {
	ids := []string{
		"object_number", "system_and_unit", "classification_date", "seals", "responsible_person",
		"protection_level", "assets", "business_description", "carried_data", "responsible_entity",
		"filing_certificate",
	}
	job := Job{Status: "succeeded", Source: "deepseek", Coverage: &filingaudit.Coverage{Status: "complete"}}
	for _, id := range ids {
		status := "pass"
		if id == "system_and_unit" {
			status = "fail"
		}
		job.Checks = append(job.Checks, filingaudit.Result{RuleID: id, Status: status})
	}
	got := recommendReview(job)
	if got == nil || got.Action != "correct" || got.Incomplete ||
		got.RuleCounts.Verified != len(ids) || got.RuleCounts.WithoutResult != 0 ||
		!slices.Equal(got.FailedChecks, []string{"系统信息和单位信息"}) {
		t.Fatalf("历史结果应在合并规则中计一次，保留原判定：%+v", got)
	}
}

// TestRecommendationUsesRuleExecution 用途 防止证据未核实的规则被计为通过。
// 参数 t 为当前规则目录及执行状态的测试上下文。
// 返回值 无。
func TestRecommendationUsesRuleExecution(t *testing.T) {
	coverage := &filingaudit.Coverage{Status: "complete"}
	var results []filingaudit.Result
	for _, rule := range filingaudit.Rules() {
		results = append(results, filingaudit.Result{RuleID: rule.ID, Status: "pass"})
		state := "checked"
		if rule.ID == "classification_date" {
			state = "insufficient_evidence"
		}
		coverage.RuleExecutions = append(coverage.RuleExecutions, filingaudit.RuleExecution{
			RuleID: rule.ID, Title: rule.Title, Status: state,
		})
	}
	got := recommendReview(Job{Status: "succeeded", Source: "deepseek", Coverage: coverage, Checks: results})
	if got == nil || got.Action != "manual_review" ||
		got.RuleCounts.Verified != len(results)-1 || got.RuleCounts.Pending != 1 {
		t.Fatalf("证据不足应列为待复核，实际 %+v", got)
	}
}

// TestCompletedPrecheckRecommendation 核对建议优先级、依据及过期状态。
// 参数 t 为合成材料结果及响应断言的上下文。
// 返回值 无。
func TestCompletedPrecheckRecommendation(t *testing.T) {
	var all []filingaudit.Result
	for _, rule := range filingaudit.Rules() {
		all = append(all, filingaudit.Result{RuleID: rule.ID, Status: "pass"})
	}
	doubt := slices.Clone(all)
	seal := slices.IndexFunc(doubt, func(result filingaudit.Result) bool { return result.RuleID == "seals" })
	person := slices.IndexFunc(doubt, func(result filingaudit.Result) bool { return result.RuleID == "responsible_person" })
	doubt[seal].Status = "fail"
	doubt[person].Status = "manual"
	cases := []struct {
		name   string
		job    Job
		action string
		reason string
	}{
		{"缺件优先补正", Job{Status: "succeeded", Checks: all,
			Findings: []Finding{{RuleID: "configured.1.missing", Message: "缺少补充说明"}}}, "correct", "补充说明"},
		{"不通过优先补正", Job{Status: "succeeded", Checks: doubt}, "correct", "报告用章"},
		{"证据不足人工复核", Job{Status: "succeeded", Checks: slices.Delete(slices.Clone(doubt), seal, seal+1)},
			"manual_review", "主管人员"},
		{"材料齐全且全部通过", Job{Status: "succeeded", Checks: all,
			Coverage: &filingaudit.Coverage{Status: "complete"}}, "pass", ""},
		{"部分原件不可读", Job{Status: "succeeded", Source: "deepseek", Checks: all,
			MaterialReviews: []filingaudit.MaterialReview{{Status: "unreadable"}}}, "manual_review", ""},
		{"旧任务数据不全", Job{Status: "succeeded"}, "manual_review", ""},
		{"过期任务不展示", Job{Status: "succeeded", Stale: true, Checks: all}, "", ""},
		{"执行中不产生建议", Job{Status: "running", Checks: all}, "", ""},
	}
	for _, fixture := range cases {
		t.Run(fixture.name, func(t *testing.T) {
			response := httptest.NewRecorder()
			reply(response, 200, fixture.job, nil)
			var body struct {
				Recommendation *struct {
					Action       string   `json:"action"`
					Missing      []string `json:"missingMaterials"`
					Failed       []string `json:"failedChecks"`
					ManualReview []string `json:"manualChecks"`
				} `json:"recommendation"`
			}
			if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
				t.Fatal(err)
			}
			rec := body.Recommendation
			if fixture.action == "" {
				if rec != nil {
					t.Fatal("只应为当前版本已完成的任务展示建议")
				}
				return
			}
			if rec == nil || rec.Action != fixture.action {
				t.Fatalf("预期建议 %s，实际 %+v", fixture.action, rec)
			}
			if fixture.reason != "" && !slices.Contains(slices.Concat(rec.Missing, rec.Failed, rec.ManualReview), fixture.reason) {
				t.Fatalf("缺少建议依据 %q", fixture.reason)
			}
		})
	}
}

// TestRecommendationReportsDistinctIssues 用途 覆盖同一规则包含多条缺陷和待核事项的结果。
// 参数 t 为合成终审记录和响应断言的测试上下文。
// 返回值 无。
func TestRecommendationReportsDistinctIssues(t *testing.T) {
	checks := []filingaudit.Result{
		{RuleID: "protection_level", Status: "fail", Message: "等级需补正"},
		{RuleID: "classification_date", Status: "manual", Message: "日期待核实"},
		{RuleID: "filing_certificate", Status: "not_applicable"},
	}
	issues := []filingaudit.Issue{
		{ID: "a", RuleID: "protection_level", Kind: "defect", Status: "confirmed", Message: "报告业务信息等级填写有误"},
		{ID: "b", RuleID: "protection_level", Kind: "cross_defect", Status: "confirmed", Message: "备案表与报告最终等级不一致"},
		{ID: "c", RuleID: "protection_level", Kind: "pending", Status: "pending", Message: "表二底纹需核实"},
		{ID: "d", RuleID: "classification_date", Kind: "pending", Status: "pending", Message: "报告定级日期待核实"},
		{ID: "e", Kind: "coverage", Status: "pending", Message: "扫描页未覆盖"},
	}
	issues = append(issues, issues[0])
	response := httptest.NewRecorder()
	job := Job{Status: "succeeded", Checks: checks, Issues: issues,
		Coverage: &filingaudit.Coverage{Status: "partial",
			Gaps: []filingaudit.CoverageGap{{Reason: "扫描页未覆盖"}}}}
	reply(response, 200, job, nil)
	var body struct {
		Recommendation struct {
			Summary         string         `json:"summary"`
			ConfirmedIssues int            `json:"confirmedIssueCount"`
			PendingIssues   int            `json:"pendingIssueCount"`
			RuleCounts      map[string]int `json:"ruleCounts"`
		} `json:"recommendation"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	got := body.Recommendation
	for _, want := range []string{"报告业务信息等级填写有误", "备案表与报告最终等级不一致", "表二底纹需核实"} {
		if !strings.Contains(got.Summary, want) {
			t.Errorf("摘要未显示 %q：%s", want, got.Summary)
		}
	}
	if got.ConfirmedIssues != 2 || got.PendingIssues != 2 {
		t.Errorf("独立问题统计不正确：%+v", got)
	}
	wantUnreported := len(filingaudit.Rules()) - 3
	if got.RuleCounts["verified"] != 1 || got.RuleCounts["pending"] != 1 ||
		got.RuleCounts["notApplicable"] != 1 || got.RuleCounts["withoutResult"] != wantUnreported {
		t.Errorf("独立规则状态统计不正确：%+v", got.RuleCounts)
	}
}

// TestRecommendationCountsDistinctLocations 用途 区分说明相同但原件位置不同的明确缺陷。
// 参数 t 为合成问题快照和摘要断言的测试上下文。
// 返回值 无。
func TestRecommendationCountsDistinctLocations(t *testing.T) {
	job := Job{Status: "succeeded", Checks: []filingaudit.Result{{RuleID: "assets", Status: "fail"}},
		Issues: []filingaudit.Issue{
			{ID: "row1", RuleID: "assets", Status: "confirmed", Message: "资产编号重复", Place: "表一第 2 行"},
			{ID: "row2", RuleID: "assets", Status: "confirmed", Message: "资产编号重复", Place: "表一第 8 行"},
		}}
	got := recommendReview(job)
	if got.ConfirmedIssueCount != 2 || !strings.Contains(got.Summary, "等 2 项需补正问题") {
		t.Fatalf("不同位置的同名缺陷应分别计数：%+v", got)
	}
}

// TestRecommendationSeparatesMissingConclusions 用途 区分未完成或证据无效的占位与实际待核事项。
// 参数 t 为旧批次与新批次展示的测试上下文。
// 返回值 无。
func TestRecommendationSeparatesMissingConclusions(t *testing.T) {
	checks := []filingaudit.Result{
		{RuleID: "assets", Status: "manual", Message: "该项汇总终审未完成，需人工复核。"},
		{RuleID: "seals", Status: "manual", Message: "模型结论缺少可核对的原件依据，请人工核实。"},
		{RuleID: "classification_date", Status: "manual", Message: "报告定级日期待核实"},
	}
	for _, issues := range [][]filingaudit.Issue{nil, {
		{ID: "a", RuleID: "assets", Status: "pending", Message: checks[0].Message},
		{ID: "b", RuleID: "seals", Status: "pending", Message: checks[1].Message},
		{ID: "c", RuleID: "classification_date", Status: "pending", Message: checks[2].Message},
	}} {
		got := recommendReview(Job{Status: "succeeded", Checks: checks, Issues: issues})
		wantPendingIssues := 0
		if issues != nil {
			wantPendingIssues = 1
		}
		if got.RuleCounts.WithoutResult != len(filingaudit.Rules())-1 || got.RuleCounts.Pending != 1 ||
			got.PendingIssueCount != wantPendingIssues {
			t.Fatalf("未出结论占位不能计为具体待核事项：%+v", got)
		}
		wantHint := checks[2].Message
		if issues == nil {
			wantHint = "规则级人工复核提示为定级时间"
		}
		if !strings.Contains(got.Summary, wantHint) || strings.Contains(got.Summary, "汇总终审未完成") {
			t.Fatalf("只展示实际待核事项：%s", got.Summary)
		}
	}
}

// TestRecommendationKeepsInvalidModelEvidenceOutOfHumanCount 用途 验证旧覆盖记录不会把技术缺项记成人工待核规则。
// 参数 t 为两种证据不足类型的测试上下文。
// 返回值 无。
func TestRecommendationKeepsInvalidModelEvidenceOutOfHumanCount(t *testing.T) {
	job := Job{Status: "succeeded", Source: "deepseek", Coverage: &filingaudit.Coverage{
		Status: "partial", RuleExecutions: []filingaudit.RuleExecution{
			{RuleID: "seals", Status: "insufficient_evidence"},
			{RuleID: "classification_date", Status: "insufficient_evidence"},
			{RuleID: "object_number", Status: "insufficient_evidence"},
		}}, Checks: []filingaudit.Result{
		{RuleID: "seals", Status: "manual", Message: "模型结论缺少可核对的原件依据，请人工核实。"},
		{RuleID: "classification_date", Status: "manual", Message: "报告定级日期待核实"},
	}}
	got := recommendReview(job)
	if got.RuleCounts.WithoutResult != len(filingaudit.Rules())-1 || got.RuleCounts.Pending != 1 ||
		len(got.ManualChecks) != 1 {
		t.Fatalf("技术缺项与人工证据待核应分别统计：%+v", got)
	}
}
