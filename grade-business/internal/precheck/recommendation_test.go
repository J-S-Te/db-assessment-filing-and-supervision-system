package precheck

import (
	"encoding/json"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"grade-business/internal/filingaudit"
)

// TestRecommendationUsesRuleExecution 用途 防止证据未核实的规则被计为通过。
// 参数 t 为 11 条规则及执行状态的测试上下文。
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
	if got == nil || got.Action != "manual_review" || got.RuleCounts.Verified != 10 || got.RuleCounts.Pending != 1 {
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
	doubt[3].Status = "fail"
	doubt[4].Status = "manual"
	cases := []struct {
		name   string
		job    Job
		action string
		reason string
	}{
		{"缺件优先补正", Job{Status: "succeeded", Checks: all,
			Findings: []Finding{{RuleID: "configured.1.missing", Message: "缺少补充说明"}}}, "correct", "补充说明"},
		{"不通过优先补正", Job{Status: "succeeded", Checks: doubt}, "correct", "报告用章"},
		{"证据不足人工复核", Job{Status: "succeeded", Checks: slices.Delete(slices.Clone(doubt), 3, 4)},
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
	if got.RuleCounts["verified"] != 1 || got.RuleCounts["pending"] != 1 ||
		got.RuleCounts["notApplicable"] != 1 || got.RuleCounts["withoutResult"] != 8 {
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
		if got.RuleCounts.WithoutResult != 10 || got.RuleCounts.Pending != 1 || got.PendingIssueCount != 1 {
			t.Fatalf("未出结论占位不能计为具体待核事项：%+v", got)
		}
		if !strings.Contains(got.Summary, checks[2].Message) || strings.Contains(got.Summary, "汇总终审未完成") {
			t.Fatalf("只展示实际待核事项：%s", got.Summary)
		}
	}
}
