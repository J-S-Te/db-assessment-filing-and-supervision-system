package filingaudit

import (
	"strings"
	"testing"
)

// TestFormFindingsPreserveFixedTextCountsAndPersonalQuantity 验证原文证据明晰时合并规则冲突。
// 参数 t 为合成备案表结构的测试上下文。
// 返回值 无。
func TestFormFindingsPreserveFixedTextCountsAndPersonalQuantity(t *testing.T) {
	const altered = "填表范围；表六为数据摸底调查表，由第三级及以上网络运营使用单位填写。"
	doc := auditFixture(form, "合成备案表.docx", altered, "表六（1/2）数据摸底调查表",
		"本次备案的定级对象数量", "1个", "第二级定级对象数", "0个", "第三级定级对象数", "0个",
		"第四级定级对象数", "0个", "第五级定级对象数", "0个",
		"个人信息涉及情况", "☑1涉及敏感个人信息", "数据总量", "1.5GB  ___万条")
	doc.Lines[2].FormRow = fixtureFormRow(doc, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11)
	doc.Lines[12].FormRow = fixtureFormRow(doc, 6, 12, 13)
	doc.Lines[14].FormRow = fixtureFormRow(doc, 6, 14, 15)
	results := []Result{{RuleID: "carried_data", Status: "pass"}, {RuleID: "object_number", Status: "pass"}}
	preserveFilingFormFindings(results, []Document{doc})
	for _, expected := range []string{"第二级及以上", "实际读到 1 张", "万条栏空白"} {
		if results[0].Status != "fail" || !strings.Contains(results[0].Message, expected) || len(results[0].Evidence) < 4 {
			t.Fatalf("未保留 %s 的原文问题：%+v", expected, results[0])
		}
	}
	if results[1].Status != "fail" || !strings.Contains(results[1].Message, "分级数量之和为 0") {
		t.Fatalf("未核实表一精确合计：%+v", results[1])
	}
}

// fixtureFormRow 构建与 Word 实际位置对应的合成表单行。
// 参数 doc、table、indexes 为测试文档、表号和行中单元格位置。
// 返回值 当前行的可定位证据结构。
func fixtureFormRow(doc Document, table int, indexes ...int) *filingFormRow {
	cells := make([]filingFormCell, 0, len(indexes))
	for _, i := range indexes {
		cells = append(cells, filingFormCell{Text: doc.Lines[i].Text, Line: i})
	}
	return &filingFormRow{Table: table, Page: table, Cells: cells}
}
