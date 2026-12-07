package filingaudit

import (
	"strings"
	"testing"
)

// TestPublishTerminalReceiptKeepsOtherScopes 用途 验证字段摘要复用同源引文并保留异范围和执行状态。
// 参数 t 为两个报告范围及可定位字段回执的测试上下文。
// 返回值 无。
func TestPublishTerminalReceiptKeepsOtherScopes(t *testing.T) {
	formRef := Evidence{AttachmentID: "form", FileName: "备案表.docx", ScopeID: form,
		Location: "第 12 段", Quote: "与内部业务系统互联"}
	reportRef := Evidence{AttachmentID: "report", FileName: "定级报告.docx", ScopeID: report,
		Location: "第 9 段", Quote: "本系统连接历史查询平台"}
	otherScope := reportRef
	otherScope.ScopeID = "other-report-member"
	const previous = "本对象的两处互联对端是否相同，待核。"
	check := Result{RuleID: "business_description", Status: "manual", Message: incompleteSummaryMessage,
		findings: []reviewFinding{
			{Kind: "pending", Field: interconnectionConsistencyField, Text: previous, Evidence: []Evidence{reportRef}},
			{Kind: "pending", Field: interconnectionConsistencyField, Text: "其他对象的独立连接待核。", Evidence: []Evidence{otherScope}},
		}}
	receipt := AuditSubcheck{RuleID: check.RuleID, Key: interconnectionConsistencyField, ScopeKey: "current-object",
		Status: "insufficient_evidence", Message: "同一对端仍待核对。", Evidence: []Evidence{formRef, reportRef}}
	publishTerminalReceipt(&check, receipt)
	publishTerminalReceipt(&check, receipt)
	if len(check.findings) != 2 || len(check.findings[0].Evidence) != 2 || len(check.findings[1].Evidence) != 1 ||
		check.findings[1].Evidence[0].ScopeID != otherScope.ScopeID {
		t.Fatalf("只补齐同范围事项的两侧原文：%+v", check.findings)
	}
	if !strings.Contains(check.Message, incompleteSummaryMessage) || strings.Count(check.Message, previous) != 1 {
		t.Fatalf("保留技术缺项及一条有据业务说明：%q", check.Message)
	}
}
