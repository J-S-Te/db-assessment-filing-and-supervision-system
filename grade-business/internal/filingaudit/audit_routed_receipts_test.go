package filingaudit

import (
	"slices"
	"testing"
)

// TestModelReceiptsRetainRoutedEvidenceOnOwnerInterruption 用途 验证归属规则缺回包时仍保留其他阶段已获证的问题。
// 参数 t 为非归属规则、已核双边证据及终审中断测试上下文。
// 返回值 无。发现只发布在权威规则，技术缺项单独保留。
func TestModelReceiptsRetainRoutedEvidenceOnOwnerInterruption(t *testing.T) {
	formDoc := auditFixture(form, "合成备案表.docx", "主库：甲")
	reportDoc := auditFixture(report, "合成报告.docx", "主库：乙")
	evidence := []Evidence{formDoc.evidenceAt("表六 12", "主库：甲"), reportDoc.evidenceAt("R04", "主库：乙")}
	finding := reviewFinding{ForRule: carriedDataRuleID, Field: "data_storage", Kind: "cross_defect",
		Text: "合成材料的同对象主库存储平台矛盾", Evidence: evidence}
	results, missing, hasEvidence := ModelRuleReceipts([]Result{{
		RuleID: "assets", Status: "manual", Message: incompleteReviewMessage, findings: []reviewFinding{finding},
	}})
	if !hasEvidence || !slices.ContainsFunc(missing, func(rule Rule) bool { return rule.ID == carriedDataRuleID }) {
		t.Fatal("归属规则技术缺项仍需保留，同时已有可用的双边证据")
	}
	coverage := AuditCoverage([]Document{formDoc, reportDoc}, BatchResult{}, results, false)
	RecordUnexecutedModelRules(coverage, missing)
	if !slices.ContainsFunc(coverage.RuleExecutions, func(rule RuleExecution) bool {
		return rule.RuleID == carriedDataRuleID && rule.Status == "execution_failed"
	}) {
		t.Fatal("局部已证实的发现不能代替承载数据整条规则的执行结果")
	}
	issues := AuditIssues(results, coverage)
	var storageIssues []Issue
	for _, issue := range issues {
		if issue.Field == finding.Field {
			storageIssues = append(storageIssues, issue)
		}
	}
	if len(storageIssues) != 1 || storageIssues[0].RuleID != carriedDataRuleID ||
		storageIssues[0].Status != "confirmed" || len(storageIssues[0].Evidence) != 2 {
		t.Fatalf("已核证的存储差异应只由承载数据发布，实际 %+v", storageIssues)
	}
}
