package filingaudit

import "testing"

// TestCollectAdjacentCountValue 验证旧版 Word 中标签与取值分段的表格数量能被收集。
func TestCollectAdjacentCountValue(t *testing.T) {
	doc := Document{AttachmentID: "form", FileName: "备案表.doc", Kind: form, Lines: []Line{
		{Location: "第 173 段", Text: "〔合并单元格 1x2〕"},
		{Location: "第 174 段", Text: "本次备案的定级对象数量"},
		{Location: "第 175 段", Text: ""},
		{Location: "第 175 段", Text: "1 个"},
		{Location: "第 176 段", Text: "第二级定级对象数"},
		{Location: "第 177 段", Text: "1 个"},
		{Location: "第 178 段", Text: "第三级定级对象数"},
		{Location: "第 179 段", Text: "0 个"},
	}}
	entries := collect([]Document{doc})
	values := entries[form]["current_count"]
	if len(values) != 1 || values[0].text != "1 个" {
		t.Fatalf("相邻段落取值未收集：%+v", values)
	}
}
