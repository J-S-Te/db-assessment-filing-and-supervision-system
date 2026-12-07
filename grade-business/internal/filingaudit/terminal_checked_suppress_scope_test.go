package filingaudit

import "testing"

// TestSuppressCheckedPendingIssuesKeepsOtherObject 用途 验证已检查回执只能抑制同对象待核，不能吞掉另一对象的等级缺口。
// 参数 t 为合成双对象覆盖测试上下文。
// 返回值 无。
func TestSuppressCheckedPendingIssuesKeepsOtherObject(t *testing.T) {
	coverage := &Coverage{Subchecks: []AuditSubcheck{
		{RuleID: "protection_level", Key: "final", Title: "备案表与定级报告最终安全保护等级",
			Status:   "checked",
			Evidence: []Evidence{{AttachmentID: "att-甲", FileName: "甲备案表.docx", Location: "R14", Quote: "最终安全保护等级：第二级"}}},
	}}
	issues := []Issue{
		{RuleID: "protection_level", Status: "pending", Source: "deepseek",
			Message:  "乙对象未见最终等级，需核对表三03与报告R14。",
			Evidence: []Evidence{{AttachmentID: "att-乙", FileName: "乙定级报告.docx", Location: "R14", Quote: "定级对象编号：26002"}}},
		{RuleID: "protection_level", Status: "pending", Source: "deepseek",
			Message:  "甲对象未见最终等级，需核对表三03与报告R14。",
			Evidence: []Evidence{{AttachmentID: "att-甲", FileName: "甲备案表.docx", Location: "R14", Quote: "最终安全保护等级：第二级"}}},
		{RuleID: "protection_level", Status: "pending", Source: "deepseek",
			Message: "未见最终等级，需核对表三03与报告R14。"},
	}
	got := suppressCheckedPendingIssues(issues, coverage)
	if len(got) != 2 {
		t.Fatalf("另一对象与无材料线索的待核都必须保留，实际 %d：%+v", len(got), got)
	}
	var keptOtherObject bool
	for _, issue := range got {
		if len(issue.Evidence) != 0 && issue.Evidence[0].AttachmentID == "att-乙" {
			keptOtherObject = true
		}
	}
	if !keptOtherObject {
		t.Fatalf("另一对象的等级缺口必须保留：%+v", got)
	}
}

// TestSuppressCheckedPendingIssuesSameObject 用途 验证同对象、同主题的待核仍按原口径抑制。
// 参数 t 为合成覆盖测试上下文。
// 返回值 无。
func TestSuppressCheckedPendingIssuesSameObject(t *testing.T) {
	coverage := &Coverage{Subchecks: []AuditSubcheck{
		{RuleID: "responsible_person", Key: "person", Title: "表一 06、08、10 联系人与报告 R05 主管人员姓名",
			Status:   "checked",
			Evidence: []Evidence{{AttachmentID: "att-甲", Location: "R05", Quote: "主管人员：张三"}}},
	}}
	issues := []Issue{
		{RuleID: "responsible_person", Status: "pending", Source: "deepseek",
			Message:  "待调阅报告 R05 和表一联系人，核对主管人员姓名。",
			Evidence: []Evidence{{AttachmentID: "att-甲", Location: "R05", Quote: "主管人员：张三"}}},
		{RuleID: "responsible_person", Status: "pending", Source: "human",
			Message:  "待调阅报告 R05 姓名",
			Evidence: []Evidence{{AttachmentID: "att-甲", Location: "R05", Quote: "主管人员：张三"}}},
	}
	got := suppressCheckedPendingIssues(issues, coverage)
	if len(got) != 1 || got[0].Source != "human" {
		t.Fatalf("同对象自动待核应被抑制，人工意见保留：%+v", got)
	}
}

// TestSuppressCheckedPendingIssuesKeepsUnprovenObject 用途 验证回执有材料身份、待核只有对象标识时不得擅自按重复丢弃。
// 参数 t 为合成覆盖测试上下文。
// 返回值 无。
func TestSuppressCheckedPendingIssuesKeepsUnprovenObject(t *testing.T) {
	coverage := &Coverage{Subchecks: []AuditSubcheck{
		{RuleID: "protection_level", Key: "final", Title: "备案表与定级报告最终安全保护等级",
			Status:   "checked",
			Evidence: []Evidence{{AttachmentID: "att-甲", Location: "R14", Quote: "最终安全保护等级：第二级"}}},
	}}
	issues := []Issue{
		{RuleID: "protection_level", Status: "pending", Source: "deepseek", Subject: "26002",
			Message: "乙对象未见最终等级，需核对表三03与报告R14。"},
	}
	got := suppressCheckedPendingIssues(issues, coverage)
	if len(got) != 1 || got[0].Subject != "26002" {
		t.Fatalf("对象标识不足以证明同对象时必须保留待核：%+v", got)
	}
}
