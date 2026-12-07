package filingaudit

import "testing"

// TestCoverageWithoutRuleChecksIsNotComplete 用途 验证没有任何规则结论时覆盖不得标为完整，避免未覆盖按通过发布。
// 参数 t 为合成材料测试上下文。
// 返回值 无。
func TestCoverageWithoutRuleChecksIsNotComplete(t *testing.T) {
	docs := []Document{
		goldenForm("26001", "甲业务系统", "第二级", [4]string{"1个", "0个", "0个", "0个"}),
		goldenReport("26001", "甲业务系统", "第二级", "", false),
	}
	plan := PlanAuditSubchecks(docs, Unit{})
	batch := BatchResult{SubcheckPlan: plan}
	coverage := AuditCoverage(docs, batch, nil, true)
	if coverage == nil || coverage.Status == "complete" {
		t.Fatalf("没有规则结论时覆盖不得为完整：%+v", coverage)
	}
	unchecked := 0
	for _, subcheck := range coverage.Subchecks {
		if subcheck.Status == "checked" && len(subcheck.Evidence) == 0 {
			t.Fatalf("已检查子项必须有原件证据：%+v", subcheck)
		}
		if subcheck.Status != "checked" {
			unchecked++
		}
	}
	if unchecked == 0 {
		t.Fatalf("没有规则结论时不应把所有子项标为已检查：%+v", coverage.Subchecks)
	}
}
