package filingaudit

import (
	"strings"
	"testing"
)

// TestCrossMaterialIssueRequiresBothSides 用途 验证跨材料确定性缺陷缺少另一侧原件时降为待核。
// 参数 t 为合成双边材料测试上下文。
// 返回值 无。
func TestCrossMaterialIssueRequiresBothSides(t *testing.T) {
	formDoc := auditFixture(form, "甲备案表.docx", "定级对象名称：甲系统")
	reportDoc := auditFixture(report, "甲定级报告.docx", "定级对象名称：甲系统")
	formRef := formDoc.evidenceAt(formDoc.Lines[0].Location, "定级对象名称：甲系统")
	reportRef := reportDoc.evidenceAt(reportDoc.Lines[0].Location, "定级对象名称：甲系统")
	finding := reviewFinding{Kind: "cross_defect", Field: "final_level", Code: "R14",
		Text: "备案表与报告最终等级不一致", Evidence: []Evidence{formRef}}

	single := []Result{{RuleID: "protection_level", Status: "fail", CrossMaterial: true, findings: []reviewFinding{finding}}}
	issues := PublishTerminalAuditIssues(single, &Coverage{Status: "complete"}, []Document{formDoc, reportDoc})
	if len(issues) != 1 || issues[0].Kind != "pending" || issues[0].Status != "pending" ||
		!strings.Contains(issues[0].Message, "缺少另一侧材料") {
		t.Fatalf("单边跨材料缺陷应降为待核：%+v", issues)
	}

	finding.Evidence = []Evidence{formRef, reportRef}
	both := []Result{{RuleID: "protection_level", Status: "fail", CrossMaterial: true, findings: []reviewFinding{finding}}}
	issues = PublishTerminalAuditIssues(both, &Coverage{Status: "complete"}, []Document{formDoc, reportDoc})
	if len(issues) != 1 || issues[0].Kind != "cross_defect" || issues[0].Status != "confirmed" {
		t.Fatalf("双方证据齐全的跨材料缺陷应保持确认：%+v", issues)
	}

	// 由终审摘要行生成的问题同样受双边证据约束。
	summary := []Result{{RuleID: "protection_level", Status: "fail", CrossMaterial: true,
		Message: "备案表与定级报告的最终等级不一致", Evidence: []Evidence{formRef}}}
	issues = PublishTerminalAuditIssues(summary, &Coverage{Status: "complete"}, []Document{formDoc, reportDoc})
	if len(issues) != 1 || issues[0].Kind != "pending" || issues[0].Status != "pending" {
		t.Fatalf("单边终审摘要应降为待核：%+v", issues)
	}
	summary[0].Evidence = []Evidence{formRef, reportRef}
	issues = PublishTerminalAuditIssues(summary, &Coverage{Status: "complete"}, []Document{formDoc, reportDoc})
	if len(issues) != 1 || issues[0].Kind != "cross_defect" || issues[0].Status != "confirmed" {
		t.Fatalf("双方证据齐全的终审摘要应保持确认：%+v", issues)
	}
}
