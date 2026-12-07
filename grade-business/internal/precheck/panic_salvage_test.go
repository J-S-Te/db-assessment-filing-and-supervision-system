package precheck

import (
	"strings"
	"testing"

	"grade-business/internal/filingaudit"
)

// TestSalvageReviewAfterPanicKeepsCompletedChecks 验证后处理异常不会清空已完成的核验结果。
func TestSalvageReviewAfterPanicKeepsCompletedChecks(t *testing.T) {
	kept := []filingaudit.Result{{RuleID: "seals", Status: "pass", Message: "已核对"}}
	got := salvageReviewAfterPanic(contentResult{checks: kept, source: "deepseek"})
	if len(got.checks) != 1 || got.checks[0].RuleID != "seals" || got.source != "deepseek" {
		t.Fatalf("异常处理丢失了已完成的核验结果：%+v", got)
	}
	if !strings.Contains(got.failure, "已保留") {
		t.Fatalf("异常原因未说明结果已保留：%q", got.failure)
	}
	if got.coverage == nil || got.coverage.Status != "partial" || len(got.coverage.Gaps) != 1 {
		t.Fatalf("异常处理未登记覆盖缺口：%+v", got.coverage)
	}
}

// TestSalvageReviewAfterPanicWithoutChecks 验证没有可保留结果时仍给出明确失败原因。
func TestSalvageReviewAfterPanicWithoutChecks(t *testing.T) {
	got := salvageReviewAfterPanic(contentResult{})
	if got.checks == nil || len(got.checks) != 0 {
		t.Fatalf("空结果应返回非 nil 空数组：%+v", got.checks)
	}
	if !strings.Contains(got.failure, "材料正文") {
		t.Fatalf("没有已完成结果时应提示重新发起预审：%q", got.failure)
	}
}
