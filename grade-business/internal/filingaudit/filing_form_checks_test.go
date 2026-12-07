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
	for _, expected := range []string{"第二级及以上", "应为（1/1）", "万条栏空白"} {
		if results[0].Status != "fail" || !strings.Contains(results[0].Message, expected) || len(results[0].Evidence) < 4 {
			t.Fatalf("未保留 %s 的原文问题：%+v", expected, results[0])
		}
	}
	if results[1].Status != "fail" || !strings.Contains(results[1].Message, "分级数量之和为 0") {
		t.Fatalf("未核实表一精确合计：%+v", results[1])
	}
}

// TestFilingDataCaptionUsesOrdinal 用途 验证表六按 n/1 连续编号。
// 参数 t 为两张合成表六和旧模型输出的测试上下文。
// 返回值 无。
func TestFilingDataCaptionUsesOrdinal(t *testing.T) {
	doc := Document{Kind: form, AttachmentID: "table-six", FileName: "合成备案表.docx",
		Lines: wordLines([]string{"表六（1/1）数据摸底调查表", "数据名称", "甲",
			"表六（2/1）数据摸底调查表", "数据名称", "乙"})}
	doc.Lines[1].FormRow = fixtureFormRow(doc, 6, 1, 2)
	doc.Lines[4].FormRow = fixtureFormRow(doc, 6, 4, 5)
	doc.Lines[4].FormRow.Page++
	facts := filingFormFinding(doc, "carried_data")
	if len(facts.Failed) != 0 {
		t.Fatalf("每张的 /1 不代表总张数：%v", facts.Failed)
	}
	sources, _ := prepareAISources(doc)
	index := make(map[string]preparedSource)
	var citation aiCitation
	for _, source := range sources {
		index[source.Prompt.ID] = source
		if source.Prompt.Text == doc.Lines[3].Text {
			citation = aiCitation{SourceID: source.Prompt.ID, Quote: source.Prompt.Text}
		}
	}
	model := aiItem{RuleID: "carried_data", Status: "fail", Message: "表六只应有一张，第二张的标题编号有误。",
		Evidence: []aiCitation{citation}}
	if got := verifiedAIItem(model, index); got.Status == "fail" || strings.Contains(got.Message, "只应有一张") {
		t.Fatalf("旧式总张数判断应由原标题复核：%+v", got)
	}
	// 同批两张按总张数标注（2/2）是连续口径，不判缺陷。
	doc.Lines[3].Text = "表六（2/2）数据摸底调查表"
	if facts = filingFormFinding(doc, "carried_data"); len(facts.Failed) != 0 {
		t.Fatalf("连续的（2/2）不应判缺陷：%+v", facts.Failed)
	}
	// 序号跳号仍要指出实际错误。
	doc.Lines[3].Text = "表六（3/2）数据摸底调查表"
	facts = filingFormFinding(doc, "carried_data")
	if len(facts.Failed) != 1 || !strings.Contains(facts.Failed[0], "不一致") {
		t.Fatalf("第二张的错误编号应明确指出：%+v", facts)
	}
}

// fixtureFormRow 构建与 Word 实际位置对应的合成表单行。
// 参数 doc、table、indexes 为测试文档、表号和行中单元格位置。
// 返回值 当前行的可定位证据结构。
func fixtureFormRow(doc Document, table int, indexes ...int) *filingFormRow {
	cells := make([]filingFormCell, 0, len(indexes))
	for _, i := range indexes {
		cells = append(cells, filingFormCell{Text: doc.Lines[i].Text, Line: i, End: i + 1})
	}
	return &filingFormRow{Table: table, Page: table, Cells: cells}
}

// TestFilingCountMergedRuleChecksSeparateCalculations 用途 验证本次数量和累计各自执行复算。
// 参数 t 为物理表一数量与原件引用的测试上下文。
// 返回值 无。
func TestFilingCountMergedRuleChecksSeparateCalculations(t *testing.T) {
	doc := Document{Kind: form, AttachmentID: "count-form", FileName: "备案表.docx",
		Lines: wordLines([]string{
			"本次备案的定级对象数量", "2", "第二级定级对象数", "1", "第三级定级对象数", "1",
			"第四级定级对象数", "0", "第五级定级对象数", "0",
			"定级对象总数（含本次备案）", "3", "第一级定级对象数", "1", "第二级定级对象数", "2",
			"第三级定级对象数", "0", "第四级定级对象数", "0", "第五级定级对象数", "0",
		})}
	doc.Lines[0].FormRow = fixtureFormRow(doc, 1, 0, 1, 2, 3, 4, 5, 6, 7, 8, 9)
	doc.Lines[10].FormRow = fixtureFormRow(doc, 1, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19, 20, 21)
	for _, check := range PlanAuditSubchecks([]Document{doc}, Unit{}) {
		switch check.Key {
		case filingCurrentCount:
			if check.Status != "checked" ||
				!strings.Contains(check.Message, "二级 1 + 三级 1 + 四级 0 + 五级 0 = 2") ||
				len(check.Evidence) != 9 || check.Evidence[0].Location != "第 2 段" {
				t.Errorf("本次总数 2 与分项合计相符，应给出真实算式和引用：%+v", check)
			}
		case filingTotalCount:
			if check.Status != "checked" || !strings.Contains(check.Message, "一级 1 + 二级 2 + 三级 0 + 四级 0 + 五级 0 = 3") ||
				len(check.Evidence) != 11 || check.Evidence[0].Location != "第 12 段" {
				t.Errorf("累计应保留自己的分项和总数位置：%+v", check)
			}
		}
	}
	doc.Lines[0].FormRow.Cells[1].Text = "1"
	doc.Lines[0].FormRow.Cells[5].Text = ""
	for _, check := range PlanAuditSubchecks([]Document{doc}, Unit{}) {
		if check.Key == filingCurrentCount && (check.Status != "insufficient_evidence" ||
			!strings.Contains(check.Message, "第三级") || !strings.Contains(check.Message, "第 6 段")) {
			t.Errorf("空白分项不是零，应指出缺失分项和单元格位置：%+v", check)
		}
	}
	doc.Lines[0].FormRow.Cells[5].Text = "1"
	plan := PlanAuditSubchecks([]Document{doc}, Unit{})
	check := identityReceipt(t, plan, filingCurrentCount, "issue_found")
	if !strings.Contains(check.Message, "分级数量之和为 2，与填报总数不一致") {
		t.Fatalf("实填总数为 1 时应检出两处实填 1 的合计冲突：%+v", check)
	}
}

// TestFilingCurrentCountFindingOwnsDeclaredTotal 用途 验证“本次备案总数”只进入第 14 项复算。
// 参数 t 为包含第 14 项实填总数和两栏关系说明的测试上下文。
// 返回值 无。
func TestFilingCurrentCountFindingOwnsDeclaredTotal(t *testing.T) {
	for message, want := range map[string]string{
		"表一 14 本次备案的定级对象总数必须为 1，实填为 2": filingCurrentCount,
		"本次备案的定级对象总数必须为 1，实填为 2":       filingCurrentCount,
		"表一 15 累计总数不低于表一 14 本次备案总数":    filingCountRelation,
	} {
		if got := filingObjectReviewField(message); got != want {
			t.Errorf("%q 归入 %s，预期 %s", message, got, want)
		}
	}
}
