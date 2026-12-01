package precheck

import (
	"context"
	"testing"

	"grade-business/internal/filingaudit"
)

type passingReview struct{ assessmentStub }

// Assess 用途 模拟模型漏掉本地可证实的缺陷。
// 参数 ctx、docs、unit 分别为执行上下文、材料及单位名录。
// 返回值 各项均通过的模型结论。
func (review *passingReview) Assess(context.Context, []filingaudit.Document, filingaudit.Unit) ([]filingaudit.Result, error) {
	var result []filingaudit.Result
	for _, rule := range filingaudit.Rules() {
		result = append(result, filingaudit.Result{RuleID: rule.ID, Status: "pass"})
	}
	return result, nil
}

// TestModelPassCannotCoverLocalDirectoryMismatch 用途 检查模型通过时保留名录差异。
// 参数 t 为合成备案材料和服务入口的测试上下文。
// 返回值 无。
func TestModelPassCannotCoverLocalDirectoryMismatch(t *testing.T) {
	service := New(nil, func(context.Context, string) (Snapshot, error) {
		return Snapshot{Revision: 1}, nil
	}, func(context.Context, string, []Material) ([]filingaudit.Document, filingaudit.Unit, error) {
		return []filingaudit.Document{{AttachmentID: "form", Kind: "filing_form",
				Lines: []filingaudit.Line{{Location: "第 1 段", Text: "统一社会信用代码：91330000000000000A"}}}},
			filingaudit.Unit{Code: "91330000000000000B"}, nil
	})
	service.WithAssessor(&passingReview{})
	result, err := service.checkContents(t.Context(), "fixture", 1, nil, nil,
		func(string, []filingaudit.MaterialReview, int) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	for _, check := range result.checks {
		if check.RuleID != "system_and_unit" {
			continue
		}
		if check.Status != "fail" || len(check.Evidence) == 0 || check.Evidence[0].AttachmentID != "form" {
			t.Fatalf("模型通过后没有保留名录差异及原件位置：%+v", check)
		}
		return
	}
	t.Fatal("缺少单位名录审核结果")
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
	for _, check := range localChecks(docs, filingaudit.Unit{}) {
		if check.RuleID == "protection_level" && check.Status == "fail" {
			t.Fatalf("不同已知对象的等级被当成明确缺陷：%+v", check)
		}
	}
}
