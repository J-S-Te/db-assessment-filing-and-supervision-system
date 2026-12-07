package cases

import (
	"strings"
	"testing"

	"grade-business/internal/filingaudit"
)

// TestRetainedAuditDocumentKeepsOfficialTitle 验证带正式模板标题的文稿无法分类时留下覆盖缺口。
func TestRetainedAuditDocumentKeepsOfficialTitle(t *testing.T) {
	doc := filingaudit.Document{AttachmentID: "att-1", FileName: "说明.docx",
		Lines: []filingaudit.Line{{Location: "第 1 段", Text: "网络安全等级保护定级报告"}}}
	got := retainedAuditDocument(doc)
	if len(got) != 1 {
		t.Fatalf("带正式标题的文稿被静默丢弃：%+v", got)
	}
	if !strings.Contains(got[0].UnreadableReason, "类别无法识别") {
		t.Fatalf("未登记无法分类的原因：%q", got[0].UnreadableReason)
	}
}

// TestRetainedAuditDocumentDropsUnrelatedAttachment 验证与备案审核无关的辅助附件不产生缺口。
func TestRetainedAuditDocumentDropsUnrelatedAttachment(t *testing.T) {
	doc := filingaudit.Document{AttachmentID: "att-2", FileName: "营业执照.docx",
		Lines: []filingaudit.Line{{Location: "第 1 段", Text: "统一社会信用代码证"}}}
	if got := retainedAuditDocument(doc); len(got) != 0 {
		t.Fatalf("无关附件不应进入内容审核：%+v", got)
	}
}

// TestHasOfficialFilingTitleChecksBoundedPrefix 验证只检查前 12 个标题样式段落。
func TestHasOfficialFilingTitleChecksBoundedPrefix(t *testing.T) {
	lines := make([]filingaudit.Line, 0, 13)
	for i := 0; i < 12; i++ {
		lines = append(lines, filingaudit.Line{Location: "段落", Text: "无关正文"})
	}
	lines = append(lines, filingaudit.Line{Location: "段落", Text: "网络安全等级保护定级报告"})
	if hasOfficialFilingTitle(lines) {
		t.Error("第 13 个非空段落不应参与判断")
	}
	lines[11].Text = "网络安全等级保护定级报告"
	if !hasOfficialFilingTitle(lines) {
		t.Error("前 12 个非空段落中的备案标题应被识别")
	}
	if hasOfficialFilingTitle([]filingaudit.Line{{Text: "正文提到网络安全等级保护定级报告，但不是标题。"}}) {
		t.Error("带标点的正文不应被当成标题")
	}
}
