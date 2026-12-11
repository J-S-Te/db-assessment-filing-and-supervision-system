package filingaudit

import "testing"

// TestSingleObjectFallbackBindsUniqueReport 用途 验证唯一备案表和唯一报告在单位一致且核心名相似时自动绑定。
func TestSingleObjectFallbackBindsUniqueReport(t *testing.T) {
	form := Document{Kind: form, AttachmentID: "form", FileName: "柯城区档案馆备案表.docx", Lines: []Line{
		{Location: "封面", Text: "备案单位：柯城区档案馆"},
		{Location: "表二 01", Text: "定级对象名称：柯城区档案馆业务系统"},
		{Location: "表二 02", Text: "定级对象编号：260001"},
	}}
	report := Document{Kind: report, AttachmentID: "report", FileName: "柯城区档案馆定级报告.docx", Lines: []Line{
		{Location: "R01", Text: "责任单位：柯城区档案馆"},
		{Location: "R02", Text: "定级对象名称：《柯城区档案馆信息系统》"},
		{Location: "R02 编号", Text: "定级对象编号：260001"},
	}}
	matched := semanticPairedReport(form, []Document{form}, []Document{report})
	if matched.AttachmentID != report.AttachmentID {
		t.Fatalf("单对象批次应自动绑定唯一报告，实际 %+v", matched)
	}

	// 地名写错但核心系统名高度重合，且整个报告名称被括号包住的排版差异，仍应绑定。
	form.Lines[1].Text = "定级对象名称：衢州市柯城区馆室一体化系统"
	report.Lines[1].Text = "定级对象名称：（台州市柯城区馆室一体化系统）"
	matched = semanticPairedReport(form, []Document{form}, []Document{report})
	if matched.AttachmentID != report.AttachmentID {
		t.Fatalf("跨地名但核心名称高度重合的单对象应绑定，实际 %+v", matched)
	}
}

// TestMultiObjectBipartiteMatchingPairsByNumberAndName 用途 验证多对象批次按编号和名称一对一匹配而非抓取首份报告。
func TestMultiObjectBipartiteMatchingPairsByNumberAndName(t *testing.T) {
	form := func(id, number, name string) Document {
		return Document{Kind: form, AttachmentID: id, FileName: id + ".docx", Lines: wordLines([]string{
			"备案单位：合成单位", "定级对象名称：" + name, "定级对象编号：" + number,
		})}
	}
	report := func(id, number, name string) Document {
		return Document{Kind: report, AttachmentID: id, FileName: id + ".docx", Lines: wordLines([]string{
			"责任单位：合成单位", "定级对象名称：" + name, "定级对象编号：" + number,
		})}
	}
	forms := []Document{form("form-a", "260001", "合成甲系统"), form("form-b", "260002", "合成乙系统")}
	reports := []Document{report("report-b", "260002", "合成乙系统"), report("report-a", "260001", "合成甲系统")}
	pairs := semanticMaxObjectPairs(forms, reports)
	if len(pairs) != 2 || pairs[0] != 1 || pairs[1] != 0 {
		t.Fatalf("多对象应按编号名称正确配对：%+v", pairs)
	}
	objects := semanticObjects(append(forms, reports...))
	for _, object := range objects {
		if len(object.documents) != 2 {
			t.Fatalf("每个对象应绑定一份备案表和一份报告：%+v", objects)
		}
	}
}
