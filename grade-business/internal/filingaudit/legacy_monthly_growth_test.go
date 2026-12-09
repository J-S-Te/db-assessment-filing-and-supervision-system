package filingaudit

import (
	"slices"
	"strings"
	"testing"
)

// TestLegacyBlankMonthlyGrowthIsIssueFound 用途 验证旧版 DOC 表六 08 只有 GB/TB 模板占位时直接判缺项。
func TestLegacyBlankMonthlyGrowthIsIssueFound(t *testing.T) {
	paragraphs := slices.Clone(legacyTextParagraphs())
	for i := 0; i+1 < len(paragraphs); i++ {
		if paragraphs[i] == "数据月增长量" {
			paragraphs[i+1] = "_ _GB/___________TB（根据数据量级在适合的量级处填写）"
			break
		}
	}
	doc := legacyTextFilingFixture(paragraphs)
	check := legacyTextReceipt(t, PlanAuditSubchecks([]Document{doc}, Unit{}), "filing_form_branch_monthly_growth")
	if check.Status != "issue_found" || !strings.Contains(check.Message, "未完整填写") {
		t.Fatalf("旧版空白月增长量应判缺项，实际 %+v", check)
	}
}
