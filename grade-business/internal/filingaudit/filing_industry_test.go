package filingaudit

import "testing"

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
	checks := []Result{{RuleID: "system_and_unit", Status: "fail"}}
	AttachFilingIndustry(checks, []Document{doc}, "")
	industry := checks[0].Industry
	if industry == nil || industry.Status != "verified" || industry.Label != "卫生" ||
		industry.Evidence == nil || industry.Evidence.Location != doc.Lines[2].Location {
		t.Fatalf("行业未绑定实际勾选段落：%+v", industry)
	}
	doc.Lines[0].FormRow.Cells[1].Text = "☑ 22 银行 ☑ 45 卫生"
	AttachFilingIndustry(checks, []Document{doc}, "")
	if checks[0].Industry.Status != "manual" || checks[0].Industry.Label != "" {
		t.Fatalf("多个勾选应交人工核实：%+v", checks[0].Industry)
	}
}
