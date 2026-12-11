package filingaudit

import "testing"

// TestPrefilterBusinessTextRoutesIdenticalSentences 用途 验证高度一致业务句在本地结清并估算节省 Token。
func TestPrefilterBusinessTextRoutesIdenticalSentences(t *testing.T) {
	form := Document{Kind: form, AttachmentID: "form", FileName: "备案表.docx", Lines: []Line{
		{Location: "F02 1", Text: "业务情况", FormRow: &filingFormRow{Table: 2}},
		{Location: "F02 2", Text: "本系统提供统一身份认证和业务办理服务。", FormRow: &filingFormRow{Table: 2}},
	}}
	report := Document{Kind: report, AttachmentID: "report", FileName: "报告.docx", Lines: []Line{
		{Location: "R03 标题", Text: "R03 承载业务情况"},
		{Location: "R03 1", Text: "本系统提供统一身份认证和业务办理服务。"},
	}}
	pass, saved := prefilterBusinessText([]Document{form, report})
	if !pass || saved <= 0 {
		t.Fatalf("高度一致业务句应本地结清并记录节省量，pass=%t saved=%d", pass, saved)
	}
}
