package filingaudit

import (
	"strconv"
	"strings"
	"testing"
	"time"
)

// TestLevelValueReadsSingleCheckedOption 验证旧版文字层一行勾选只取唯一等级。
func TestLevelValueReadsSingleCheckedOption(t *testing.T) {
	for _, tc := range []struct{ text, want string }{
		{"√第二级  □第三级  □第四级  □第五级", "2"},
		{"☑第三级", "3"},
		{"√第二级 √第三级", ""},
		{"第二级", "2"},
		{"", ""},
	} {
		if got := levelValue(tc.text); got != tc.want {
			t.Errorf("levelValue(%q)=%q，期望 %q", tc.text, got, tc.want)
		}
	}
}

// TestLegacyFilingProtectionLevelsReadsTemplateOrder 验证按表三模板顺序取两个唯一勾选等级。
func TestLegacyFilingProtectionLevelsReadsTemplateOrder(t *testing.T) {
	doc := Document{AttachmentID: "att-1", Kind: form, FileName: "备案表.doc", Lines: []Line{
		{Location: "第 1 段", Text: "表三（ / ）定级对象定级情况"},
		{Location: "第 2 段", Text: "业务信息安全保护等级"},
		{Location: "第 3 段", Text: "√第二级  □第三级  □第四级  □第五级"},
		{Location: "第 4 段", Text: "系统服务安全保护等级"},
		{Location: "第 5 段", Text: "☑第三级  □第四级  □第五级"},
		{Location: "第 6 段", Text: "定级对象安全保护等级"},
		{Location: "第 7 段", Text: "√第三级"},
	}}
	business, system, ok := legacyFilingProtectionLevels(doc)
	if !ok || business.text != "2" || system.text != "3" {
		t.Fatalf("表三 01/02 等级读取为 %q/%q ok=%v", business.text, system.text, ok)
	}
	if business.source.Quote == "" || system.source.Quote == "" {
		t.Fatal("表三 01/02 缺少原件引文")
	}
}

// TestCollectReadsTableTwoSystemName 验证表二 01 的结构化名称进入系统信息核对。
func TestCollectReadsTableTwoSystemName(t *testing.T) {
	doc := Document{AttachmentID: "att-1", Kind: form, FileName: "备案表.doc", Lines: []Line{{
		Location: "第 1 段", Text: "定级对象",
		FormRow: &filingFormRow{Table: 2, Cells: []filingFormCell{
			{Text: "定级对象", Location: "第 1 段"},
			{Text: "测试系统", Location: "第 1 段"},
		}},
	}}}
	got := collect([]Document{doc})[form]["system"]
	if len(got) != 1 || got[0].text != "测试系统" {
		t.Fatalf("表二 01 名称未进入系统信息：%+v", got)
	}
}

// TestResponsibleEntityReadsExplicitRoles 验证责任主体和运维主体按明确句式识别。
func TestResponsibleEntityReadsExplicitRoles(t *testing.T) {
	docs := []Document{
		auditFixture(form, "备案表.doc", "单位名称：台州市统计局"),
		auditFixture(report, "定级报告.docx", "（一）责任主体",
			"民意电话调查CATI系统，系统由台州市统计局建设，目前由北京启新纪元数智科技有限公司负责运行维护，"+
				"台州市统计局为该定级对象的定级责任单位，承担定级对象的网络安全和数据安全保护责任。"),
	}
	got := filingRuleResult(t, Evaluate(docs, Unit{}, time.Time{}), "responsible_entity")
	if got.Status != "pass" {
		t.Fatalf("明确角色的责任主体规则为 %s：%s", got.Status, got.Message)
	}
	if !strings.Contains(got.Message, "已识别运行维护主体") {
		t.Fatalf("结论未记录已识别的运维主体：%q", got.Message)
	}
}

// TestResponsibleEntityFlagsDifferentUnit 验证真正不同的责任主体仍判缺陷。
func TestResponsibleEntityFlagsDifferentUnit(t *testing.T) {
	docs := []Document{
		auditFixture(form, "备案表.doc", "单位名称：台州市统计局"),
		auditFixture(report, "定级报告.docx", "（一）责任主体",
			"民意电话调查CATI系统，目前由北京启新纪元数智科技有限公司负责运行维护，"+
				"另一个单位为该定级对象的定级责任单位。"),
	}
	got := filingRuleResult(t, Evaluate(docs, Unit{}, time.Time{}), "responsible_entity")
	if got.Status != "fail" || !strings.Contains(got.Message, "责任主体与备案单位存在明确差异") {
		t.Fatalf("不同责任主体未判缺陷：%s %s", got.Status, got.Message)
	}
}

// TestResponsibleEntityDoesNotInventMaintenance 验证短责任主体不会被当成运维主体。
func TestResponsibleEntityDoesNotInventMaintenance(t *testing.T) {
	docs := []Document{
		auditFixture(form, "备案表.doc", "单位名称：台州市统计局"),
		auditFixture(report, "定级报告.docx", "责任主体：台州市统计局"),
	}
	got := filingRuleResult(t, Evaluate(docs, Unit{}, time.Time{}), "responsible_entity")
	if got.Status != "manual" || !strings.Contains(got.Message, "未提取到可核对的运维主体") {
		t.Fatalf("短责任主体被误当成运维主体：%s %s", got.Status, got.Message)
	}
}

// TestFilingDataCaptionsAcceptsTotalCountConvention 验证按同批总张数标注且序号连续时不判缺陷。
func TestFilingDataCaptionsAcceptsTotalCountConvention(t *testing.T) {
	doc := formWithTableSixCaptions(t, []string{"（1/2）", "（2/2）"})
	var out evaluation
	if refs := checkFilingDataCaptions(doc, &out); len(refs) != 2 {
		t.Fatalf("表六标题回执数 %d", len(refs))
	}
	if len(out.Failed) != 0 {
		t.Fatalf("连续的（1/2）（2/2）不应判缺陷：%v", out.Failed)
	}
	if len(out.Notes) != 2 {
		t.Fatalf("应记录总张数标注口径：%v", out.Notes)
	}
}

// TestFilingDataCaptionsKeepsFixedOneConvention 验证原有（1/1）（2/1）口径继续通过。
func TestFilingDataCaptionsKeepsFixedOneConvention(t *testing.T) {
	doc := formWithTableSixCaptions(t, []string{"（1/1）", "（2/1）"})
	var out evaluation
	checkFilingDataCaptions(doc, &out)
	if len(out.Failed) != 0 || len(out.Notes) != 0 {
		t.Fatalf("固定分母口径不应产生缺陷或注记：%v %v", out.Failed, out.Notes)
	}
}

// TestFilingDataCaptionsRejectsBrokenSequence 验证序号不连续仍判缺陷。
func TestFilingDataCaptionsRejectsBrokenSequence(t *testing.T) {
	doc := formWithTableSixCaptions(t, []string{"（1/2）", "（3/2）"})
	var out evaluation
	checkFilingDataCaptions(doc, &out)
	if len(out.Failed) != 1 {
		t.Fatalf("不连续序号应判缺陷：%v", out.Failed)
	}
}

// formWithTableSixCaptions 构造带物理表六张数的备案表。
func formWithTableSixCaptions(t *testing.T, captions []string) Document {
	t.Helper()
	doc := Document{AttachmentID: "att-1", Kind: form, FileName: "备案表.doc"}
	for index, caption := range captions {
		location := "第 " + strconv.Itoa(index+1) + " 段"
		doc.Lines = append(doc.Lines, Line{Location: location,
			Text: "表六" + caption + "数据摸底调查表",
			FormRow: &filingFormRow{Table: 6, Page: index + 1, Cells: []filingFormCell{
				{Text: "数据名称", Location: location},
			}}})
	}
	return doc
}
