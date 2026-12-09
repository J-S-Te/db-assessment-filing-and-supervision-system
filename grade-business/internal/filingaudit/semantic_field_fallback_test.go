package filingaudit

import "testing"

// TestFallbackFieldEvidence 用途 验证模型无坐标时仍能定位字段所在原件行。
func TestFallbackFieldEvidence(t *testing.T) {
	report := auditFixture(report, "报告.docx", "定级对象名称：甲系统", "定级日期：2026年1月1日")
	ref := fallbackFieldEvidence("report_system_name", []Document{report})
	if ref.AttachmentID == "" || ref.Location == "" || !containsOne(ref.Quote, []string{"定级对象名称"}) {
		t.Fatalf("应定位系统名称行：%+v", ref)
	}
	if ref := fallbackFieldEvidence("report_data_classification", []Document{report}); ref.AttachmentID != "" {
		t.Fatalf("无匹配关键字时不应返回候选：%+v", ref)
	}
}
