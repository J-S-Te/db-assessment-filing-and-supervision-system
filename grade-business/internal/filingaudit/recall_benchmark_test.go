package filingaudit

import (
	"slices"
	"testing"
)

// TestEvaluateConclusionBenchmark 用途 验证绝对召回、精确率和漏报/误报明细。
func TestEvaluateConclusionBenchmark(t *testing.T) {
	ref := Evidence{AttachmentID: "form", Location: "第 1 段", Quote: "原文"}
	expected := []AuditConclusion{
		{ID: "d", Domain: "unit", CheckKey: "unit_code", ScopeKey: "s1", Conclusion: "defect", Evidence: []Evidence{ref}},
		{ID: "p", Domain: "unit", CheckKey: "unit_name", ScopeKey: "s1", Conclusion: "pending", Evidence: []Evidence{ref}},
		{ID: "q", Domain: "other", Quality: true, Title: "文字质量", Conclusion: "attention", Evidence: []Evidence{ref}},
	}
	actual := []AuditConclusion{
		{ID: "d2", Domain: "unit", CheckKey: "unit_code", ScopeKey: "s1", Conclusion: "defect", Reason: "改写", Evidence: []Evidence{ref}},
		{ID: "q2", Domain: "other", Quality: true, Title: "文字质量", Conclusion: "attention", Reason: "改写", Evidence: []Evidence{ref}},
		{ID: "x", Domain: "unit", CheckKey: "extra", Conclusion: "defect", Evidence: []Evidence{ref}},
	}
	report := EvaluateConclusionBenchmark(expected, actual)
	if report.Matched != 2 || report.Correct != 2 || report.Detected != 3 || len(report.Missing) != 0 ||
		len(report.FalsePositive) != 0 || report.DetectionRecall != 1 {
		t.Fatalf("召回/误报统计错误：%+v", report)
	}
	if report.Recall < 0.66 || report.Recall > 0.67 || report.Precision < 0.66 || report.Precision > 0.67 {
		t.Fatalf("比例错误：recall=%v precision=%v", report.Recall, report.Precision)
	}
	if report.ByType["defect"].Expected != 1 || report.ByType["defect"].Actual != 2 || report.ByType["defect"].Precision != 0.5 {
		t.Fatalf("分类型统计错误：%+v", report.ByType["defect"])
	}
}

// TestApplyConclusionReviews 用途 验证人工确认升级缺陷、不采纳和已核对从有效问题集移除。
func TestApplyConclusionReviews(t *testing.T) {
	actual := []AuditConclusion{{ID: "a", Conclusion: "pending"}, {ID: "b", Conclusion: "defect"}, {ID: "c", Conclusion: "pending"}}
	got := ApplyConclusionReviews(actual, []ReviewDecision{
		{ConclusionID: "a", Decision: "confirmed"},
		{ConclusionID: "b", Decision: "dismissed"},
		{ConclusionID: "c", Decision: "checked"},
	})
	if len(got) != 1 || got[0].Conclusion != "defect" || !slices.Contains(got[0].Sources, "人工确认") {
		t.Fatalf("人工复核叠加错误：%+v", got)
	}
}
