package precheck

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"grade-business/internal/filingaudit"
)

type passingReview struct {
	assessmentStub
	checks []filingaudit.Result
}

// Assess 用途 模拟模型漏掉本地可证实的缺陷。
// 参数 ctx、docs、unit 分别为执行上下文、材料及单位名录。
// 返回值 各项均通过的模型结论。
func (review *passingReview) Assess(context.Context, []filingaudit.Document, filingaudit.Unit) ([]filingaudit.Result, error) {
	if review.checks != nil {
		return review.checks, nil
	}
	var result []filingaudit.Result
	for _, rule := range filingaudit.Rules() {
		result = append(result, filingaudit.Result{RuleID: rule.ID, Status: "pass"})
	}
	return result, nil
}

// TestModelGapsKeepVerifiedResultsWithoutLocalFallback 用途 验证模型缺项保留独立回执和已有结论，不触发整项本地正文兜底。
// 参数 t 为测试上下文，材料、名录、模型结论均为合成数据。
// 返回值 无。
func TestModelGapsKeepVerifiedResultsWithoutLocalFallback(t *testing.T) {
	const credit = "统一社会信用代码：91330000000000000A"
	const location = "第 1 段"
	proof := filingaudit.Evidence{AttachmentID: "form", Location: location, Quote: credit}
	for _, test := range []struct {
		name         string
		missingRule  string
		locationOnly bool
		pending      bool
		wantStatus   string
	}{
		{name: "全量有证据时保留原结论", wantStatus: "pass"},
		{name: "独立缺项保留已有模型判断", missingRule: "classification_date", wantStatus: "pass"},
		{name: "名录缺项保留技术待核", missingRule: filingaudit.UnitInformationRuleID, wantStatus: "manual"},
		{name: "只有图像位置不构成结论", missingRule: filingaudit.UnitInformationRuleID, locationOnly: true, wantStatus: "manual"},
		{name: "明确待核原因是有效模型结论", pending: true, wantStatus: "manual"},
	} {
		t.Run(test.name, func(t *testing.T) {
			service := New(nil, func(context.Context, string) (Snapshot, error) {
				return Snapshot{Revision: 1}, nil
			}, func(context.Context, string, []Material) ([]filingaudit.Document, filingaudit.Unit, error) {
				return []filingaudit.Document{{AttachmentID: "form", Kind: "filing_form",
						Lines: []filingaudit.Line{{Location: location, Text: credit}}}},
					filingaudit.Unit{Code: "91330000000000000B"}, nil
			})
			var checks []filingaudit.Result
			for _, rule := range filingaudit.Rules() {
				item := filingaudit.Result{RuleID: rule.ID, Status: "pass",
					Message: "已核验的模型结论", Evidence: []filingaudit.Evidence{proof}}
				if rule.ID == test.missingRule {
					if !test.locationOnly {
						continue
					}
					item.Evidence[0].Kind = "image_location"
				}
				if test.pending && rule.ID == filingaudit.UnitInformationRuleID {
					item.Status, item.Message, item.Evidence = "manual", "该材料的单位角色需明确后比对", nil
				}
				checks = append(checks, item)
			}
			service.WithAssessor(&passingReview{checks: checks})
			var stages []string
			result, err := service.checkContents(t.Context(), "fixture", 1, nil, nil,
				func(stage string, _ []filingaudit.MaterialReview, _ int) error {
					stages = append(stages, stage)
					return nil
				})
			if err != nil || result.source != "deepseek" {
				t.Fatalf("混合批次应保留 AI 来源：%+v，%v", result, err)
			}
			index := slices.IndexFunc(result.checks, func(check filingaudit.Result) bool {
				return check.RuleID == filingaudit.UnitInformationRuleID
			})
			if index < 0 || result.checks[index].Status != test.wantStatus {
				t.Fatalf("名录结果应为 %s：%+v", test.wantStatus, result.checks)
			}
			wantedStages := []string{filingaudit.ReviewingMaterials}
			if test.missingRule != "" {
				if result.coverage == nil || result.coverage.Status != "partial" ||
					!slices.ContainsFunc(result.coverage.Gaps, func(gap filingaudit.CoverageGap) bool {
						return strings.HasPrefix(gap.Reason, "AI 未完成规则核验：")
					}) || !slices.ContainsFunc(result.coverage.RuleExecutions, func(rule filingaudit.RuleExecution) bool {
					return rule.RuleID == test.missingRule && rule.Status == "execution_failed"
				}) {
					t.Fatalf("应单独记录模型缺项及执行状态：%+v", result.coverage)
				}
			}
			if !slices.Equal(stages, wantedStages) {
				t.Fatalf("检查阶段应为 %v，实际 %v", wantedStages, stages)
			}
		})
	}
}

// TestModelGapsPreserveIndependentDirectoryDefect 用途 验证代码独立发现的名录差异与 AI 技术缺项可以同时发布。
// 参数 t 为合成备案材料和服务入口的测试上下文。
// 返回值 无。
func TestModelGapsPreserveIndependentDirectoryDefect(t *testing.T) {
	service := New(nil, func(context.Context, string) (Snapshot, error) {
		return Snapshot{Revision: 1}, nil
	}, func(context.Context, string, []Material) ([]filingaudit.Document, filingaudit.Unit, error) {
		return []filingaudit.Document{{AttachmentID: "form", FileName: "合成备案表.docx", Kind: "filing_form",
				Lines: []filingaudit.Line{{Location: "第 1 段", Text: "统一社会信用代码：91330000000000000A"}}}},
			filingaudit.Unit{Code: "91330000000000000B"}, nil
	})
	service.WithAssessor(&passingReview{})
	var stages []string
	result, err := service.checkContents(t.Context(), "fixture", 1, nil, nil,
		func(stage string, _ []filingaudit.MaterialReview, _ int) error {
			stages = append(stages, stage)
			return nil
		})
	if err != nil {
		t.Fatal(err)
	}
	if result.source != "deepseek" || !slices.Equal(stages, []string{filingaudit.ReviewingMaterials}) {
		t.Fatalf("模型结论无效仍应保留 AI 流程记录：%s，%v", result.source, stages)
	}
	if result.coverage == nil || !slices.ContainsFunc(result.coverage.RuleExecutions, func(rule filingaudit.RuleExecution) bool {
		return rule.RuleID == filingaudit.UnitInformationRuleID && rule.Status == "execution_failed"
	}) {
		t.Fatalf("确定性缺陷不能提升 AI 执行完成度：%+v", result.coverage)
	}
	for _, check := range result.checks {
		if check.RuleID != filingaudit.UnitInformationRuleID {
			continue
		}
		if check.Status != "fail" || len(check.Evidence) == 0 || check.Evidence[0].AttachmentID != "form" {
			t.Fatalf("模型通过后没有保留名录差异及原件位置：%+v", check)
		}
		return
	}
	t.Fatal("缺少单位名录审核结果")
}

// TestModelPassCannotCoverLocalDateMismatch 用途 检查有据的模型日期结论仍可补入另一日期口径的原件差异。
// 参数 t 为合订 Word 及合成模型回包的测试上下文。
// 返回值 无。终审结果需同时保留独立日期状态、双边范围、原段落和一项明确问题。
func TestModelPassCannotCoverLocalDateMismatch(t *testing.T) {
	const name = "合订件.docx"
	docs := []filingaudit.Document{
		{AttachmentID: "word", FileName: name, Kind: "filing_form", ScopeID: "filing_form", Lines: []filingaudit.Line{
			{Location: "第 1 段", Text: "定级对象名称：城市档案系统"},
			{Location: "第 2 段", Text: "定级时间：2026年10月22日"},
			{Location: "第 3 段", Text: "填表日期：2026年10月22日"},
			{Location: "第 4 段", Text: "投入运行日期：2026年9月1日"},
		}},
		{AttachmentID: "word", FileName: name, Kind: "classification_report", ScopeID: "classification_report",
			Lines: []filingaudit.Line{
				{Location: "第 8 段", Text: "定级对象名称：城市档案系统"},
				{Location: "第 9 段", Text: "定级日期：2026-10-23"},
				{Location: "第 10 段", Text: "投入运行日期：2026/9/1"},
			}},
	}
	service := New(nil, func(context.Context, string) (Snapshot, error) {
		return Snapshot{Revision: 1}, nil
	}, func(context.Context, string, []Material) ([]filingaudit.Document, filingaudit.Unit, error) {
		return docs, filingaudit.Unit{}, nil
	})
	const modelMessage = "已核对投运日期一致"
	service.WithAssessor(&passingReview{checks: []filingaudit.Result{{
		RuleID: "classification_date", Status: "pass", Message: modelMessage, Evidence: []filingaudit.Evidence{{
			AttachmentID: "word", FileName: name, ScopeID: "classification_report", Location: "第 10 段", Quote: "投入运行日期：2026/9/1",
		}},
	}}})
	result, err := service.checkContents(t.Context(), "fixture", 1, nil, nil,
		func(string, []filingaudit.MaterialReview, int) error { return nil })
	if err != nil || result.coverage == nil {
		t.Fatalf("预审未发布核验结果：%+v，%v", result, err)
	}
	var original []filingaudit.AuditSubcheck
	var tableCount int
	for _, check := range result.coverage.Subchecks {
		if strings.HasPrefix(check.Key, "filing_table_") && strings.HasSuffix(check.Key, "_count") {
			tableCount++
		} else {
			original = append(original, check)
		}
	}
	if len(original) != 4 || tableCount != 6 {
		t.Fatalf("预期三项日期、一项拓扑和六项整表回执：%+v", result.coverage.Subchecks)
	}
	table, classification, commission := original[0], original[1], original[2]
	if table.Status != "checked" || classification.Status != "issue_found" || commission.Status != "checked" {
		t.Fatalf("三个日期口径应有各自的核验状态：%+v", result.coverage.Subchecks)
	}
	if len(classification.Evidence) != 2 || classification.Evidence[0].WordAnchor.Paragraph != 2 ||
		classification.Evidence[1].WordAnchor.Paragraph != 9 ||
		classification.Evidence[0].ScopeID == classification.Evidence[1].ScopeID {
		t.Fatalf("同一合订文件的双方来源必须按范围与原段落区分：%+v", classification.Evidence)
	}
	if result.source != "deepseek" || !slices.ContainsFunc(result.checks, func(check filingaudit.Result) bool {
		return check.RuleID == "classification_date" && check.Status == "fail" && strings.Contains(check.Message, modelMessage) &&
			slices.ContainsFunc(check.Evidence, func(ref filingaudit.Evidence) bool { return ref.WordAnchor.Paragraph == 10 })
	}) {
		t.Fatalf("应保留模型已有的投运日期原判与证据：%+v", result.checks)
	}
	count := 0
	for _, issue := range result.issues {
		if issue.RuleID == "classification_date" && issue.Status == "confirmed" {
			count++
			if len(issue.Evidence) != 2 || issue.Evidence[1].WordAnchor.Paragraph != 9 {
				t.Fatalf("发布日期问题缺少双边定位：%+v", issue)
			}
		}
	}
	if count != 1 {
		t.Fatalf("可证实的日期差异应单列一次：%+v", result.issues)
	}
}

// TestLegacyReviewWithoutCoverageCannotRecommendPass 用途 验证历史摘要无覆盖时转人工。
// 参数 t 为旧格式结果的测试上下文。
// 返回值 无。
func TestLegacyReviewWithoutCoverageCannotRecommendPass(t *testing.T) {
	checks, _ := (&passingReview{}).Assess(t.Context(), nil, filingaudit.Unit{})
	got := recommendReview(Job{Status: "succeeded", Source: "deepseek", Checks: checks})
	if got == nil || got.Action != "manual_review" {
		t.Fatalf("缺少覆盖记录的任务应进入人工核实：%+v", got)
	}
}

// TestLocalLevelsDoNotCompareDifferentObjects 用途 验证本地规则不会把不同对象的等级当作同一字段冲突。
// 参数 t 为两份明确归属于不同对象的测试上下文。
// 返回值 无。
func TestLocalLevelsDoNotCompareDifferentObjects(t *testing.T) {
	docs := []filingaudit.Document{
		{AttachmentID: "A", Kind: "filing_form", Lines: []filingaudit.Line{
			{Text: "定级对象编号：A"}, {Text: "安全保护等级：第二级"},
		}},
		{AttachmentID: "B", Kind: "classification_report", Lines: []filingaudit.Line{
			{Text: "定级对象编号：B"}, {Text: "安全保护等级：第三级"},
		}},
	}
	for _, check := range filingaudit.Evaluate(docs, filingaudit.Unit{}, time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)) {
		if check.RuleID == "protection_level" && check.Status == "fail" {
			t.Fatalf("不同已知对象的等级被当成明确缺陷：%+v", check)
		}
	}
}
