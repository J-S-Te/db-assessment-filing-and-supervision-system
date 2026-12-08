package filingaudit

import "testing"

// TestAuditIssuesSuppressesOnlyUnanchoredSummaryPlaceholders 用途 复现玉环导出中拆出的空摘要。
// 参数 t 为与监管导出共用的 AuditIssues 发布入口测试上下文。
// 返回值 无。
func TestAuditIssuesSuppressesOnlyUnanchoredSummaryPlaceholders(t *testing.T) {
	const stub = "请核对原件是否明确记载本检查项所需内容。"
	checks := []Result{
		{RuleID: "carried_data", Status: "manual", Message: "请核对原件中本项的实填内容；目前无法确认引用位置或字段对应关系。\n" +
			"请核对原件中承担本系统数据安全管理职责的部门及分工。\n" + stub},
		{RuleID: "protection_level", Issues: []Issue{{
			RuleID: "protection_level", Kind: "pending", Status: "pending",
			Source: "summary", CheckKey: "business_impact_subject", Message: stub,
		}}},
		{RuleID: "system_information", Issues: []Issue{{
			RuleID: "system_information", Kind: "pending", Status: "pending",
			Source: "summary", Message: stub, ReviewLocations: []IssueReviewLocation{{
				Evidence: Evidence{AttachmentID: "report", Location: "第 29 段"}, Label: "查验原件",
			}},
		}}},
	}
	for _, issues := range [][]Issue{AuditIssues(checks, nil), PublishTerminalAuditIssues(checks, nil, nil)} {
		if len(issues) != 2 || issues[0].CheckKey != "business_impact_subject" ||
			len(issues[1].ReviewLocations) != 1 {
			t.Fatalf("应只保留有检查点或原件定位的待核事项: %+v", issues)
		}
	}
}
