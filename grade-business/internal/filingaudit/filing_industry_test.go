package filingaudit

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// TestFilingIndustryUsesOnlyTableOneSelection 用途 验证行业来源、位置和多选处理。
// 参数 t 为备案表行与真实段落位置的测试上下文。
// 返回值 无。
func TestFilingIndustryUsesOnlyTableOneSelection(t *testing.T) {
	doc := auditFixture(form, "备案表.docx", "13 行业类别", "□ 22 银行", "☑ 45 卫生", "☑ 26 电力")
	doc.AttachmentID = "form-id"
	doc.Lines[0].FormRow = &filingFormRow{Table: 1, Cells: []filingFormCell{
		{Text: "13 行业类别", Line: 0, End: 1},
		{Text: "□ 22 银行 ☑ 45 卫生", Line: 1, End: 3},
	}}
	checks := []Result{{RuleID: UnitInformationRuleID, Status: "fail"}}
	AttachFilingIndustry(checks, []Document{doc}, "")
	industry := checks[0].Industry
	if industry == nil || industry.Status != "verified" || industry.Label != "卫生" ||
		industry.Evidence == nil || industry.Evidence.Location != doc.Lines[2].Location {
		t.Fatalf("行业未绑定实际勾选段落：%+v", industry)
	}
	doc.Lines[1].Text = "☑ 22 银行"
	doc.Lines[0].FormRow.Cells[1].Text = "☑ 22 银行 ☑ 45 卫生"
	AttachFilingIndustry(checks, []Document{doc}, "")
	if checks[0].Industry.Status != "manual" || checks[0].Industry.Label != "" {
		t.Fatalf("多个勾选应交人工核实：%+v", checks[0].Industry)
	}
}

// TestFilingIndustryRecordsOtherWithoutReview 用途 验证其他说明原样记录且与审核来源隔离。
// 参数 t 为三种材料版式及实际勾选证据的测试上下文。
// 返回值 无。
func TestFilingIndustryRecordsOtherWithoutReview(t *testing.T) {
	const inline = "公益  档案整理"
	const continuing = "单位名称：只留本地"
	const checkboxInRemark = "示例 ☑ 45 卫生"
	for _, scenario := range []struct {
		name, filename, first, other        string
		structured, multiple, selectedOther bool
	}{
		{"Word同行及换行", "备案表.docx", "□ 22 银行", "☑ 99 其他：" + inline, true, false, true},
		{"含其他的多选", "备案表.docx", "☑ 22 银行", "☑99其他 " + inline, true, true, true},
		{"未选其他", "备案表.docx", "☑ 22 银行", "□99其他 " + inline, true, false, false},
		{"旧版Word纯文本", "备案表.doc", "□ 22 银行", "☑99其他：" + inline, false, false, true},
		{"PDF文字层", "备案表.pdf", "□ 22 银行", "☑99其他：" + inline, false, false, true},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			doc := auditFixture(form, scenario.filename, "表一 单位基本情况", "13 行业类别",
				scenario.first, scenario.other, continuing, checkboxInRemark,
				"14 本次备案对象数量：1个", "单位名称：真实登记单位",
				"表二 定级对象情况", "备注：□99其他 这里可以核对")
			if scenario.structured {
				doc.Lines[1].FormRow = &filingFormRow{Table: 1, Cells: []filingFormCell{
					{Text: "13 行业类别", Line: 1, End: 2},
					{Text: scenario.first, Line: 2, End: 3},
					{Text: scenario.other + " " + continuing, Line: 3, End: 5},
					{Text: checkboxInRemark, Line: 5, End: 6},
				}}
			}
			results := Evaluate([]Document{doc}, Unit{Name: "真实登记单位"}, time.Time{})
			if unitCheck := filingRuleResult(t, results, UnitInformationRuleID); (unitCheck.Status == "fail") != scenario.multiple {
				t.Errorf("单位信息的确定性多选结论不符：%+v", unitCheck)
			}
			AttachFilingIndustry(results, []Document{doc}, "")
			industry := filingRuleResult(t, results, UnitInformationRuleID).Industry
			encoded, err := json.Marshal(industry)
			if err != nil {
				t.Fatal(err)
			}
			var stored struct{ OtherText string }
			if err := json.Unmarshal(encoded, &stored); err != nil {
				t.Fatal(err)
			}
			wantText := inline + "\n" + continuing + "\n" + checkboxInRemark
			if stored.OtherText != wantText {
				t.Errorf("其他说明实际 %q，预期 %q", stored.OtherText, wantText)
			}
			if scenario.multiple && (industry.Status != "manual" || industry.Label != "") {
				t.Errorf("多选不应产出唯一行业：%+v", industry)
			}
			if scenario.selectedOther && !scenario.multiple && (industry.Label != "其他" || industry.Code != "99") {
				t.Errorf("行业字段应为标准选项：%+v", industry)
			}
			if !scenario.selectedOther && (industry.Label != "银行" || industry.Code != "22") {
				t.Errorf("备注不能改变原有勾选值：%+v", industry)
			}
			sources, _ := prepareAISources(doc)
			var promptText strings.Builder
			for _, entry := range sources {
				promptText.WriteString(entry.Prompt.Text + "\n")
			}
			for _, remark := range []string{inline, continuing, checkboxInRemark} {
				if strings.Contains(promptText.String(), remark) {
					t.Errorf("未审说明进入模型来源：%q", remark)
				}
			}
			for _, visible := range []string{"22", "其他", "真实登记单位", "这里可以核对"} {
				if !strings.Contains(promptText.String(), visible) {
					t.Errorf("可审字段被误删：%q", visible)
				}
			}
			if doc.Lines[3].Text != scenario.other || doc.Lines[4].Text != continuing {
				t.Error("模型筛选修改了持久化所用原始材料")
			}
		})
	}
}

// TestFilingIndustryMasksIncompleteFlatTable 用途 验证没有后续表题的旧文档也能隔离说明。
// 参数 t 为表一末尾截断的旧文档测试上下文。
// 返回值 无。
func TestFilingIndustryMasksIncompleteFlatTable(t *testing.T) {
	doc := auditFixture(form, "备案表.doc", "表一 单位基本情况",
		"13 行业类别 ☑99其他：仅存档案", "仅存第二行")
	got := suppressIndustryRemarkForModel(doc)
	if got.Lines[1].Text != "13 行业类别 ☑99其他" || got.Lines[2].Text != "" {
		t.Fatalf("说明未与可审字段隔离：%+v", got.Lines)
	}
	if industry := filingIndustryResult([]Document{doc}, ""); industry.OtherText != "仅存档案\n仅存第二行" {
		t.Fatalf("原始说明未保留：%+v", industry)
	}
}

// TestFilingIndustryOtherWithSeparateFieldNumber 用途 验证编号独立成格时仍能识别“其他”说明。
// 参数 t 为真实 Word 表格列顺序的合成测试上下文。
// 返回值 无。
func TestFilingIndustryOtherWithSeparateFieldNumber(t *testing.T) {
	doc := auditFixture(form, "备案表.docx", "13", "行业类别", "☑99其他：原样留存")
	doc.Lines[0].FormRow = &filingFormRow{Table: 1, Cells: []filingFormCell{
		{Text: "13", Line: 0, End: 1},
		{Text: "行业类别", Line: 1, End: 2},
		{Text: "☑99其他：原样留存", Line: 2, End: 3},
	}}
	sanitized := suppressIndustryRemarkForModel(doc)
	if sanitized.Lines[2].Text != "☑99其他" || sanitized.Lines[0].FormRow.Cells[2].Text != "☑99其他" {
		t.Fatalf("说明不得进入段落或单元格输入：%+v", sanitized.Lines)
	}
	industry := filingIndustryResult([]Document{doc}, "")
	if industry.Label != "其他" || industry.OtherText != "原样留存" {
		t.Fatalf("缺少实际选项和本地说明：%+v", industry)
	}
}
