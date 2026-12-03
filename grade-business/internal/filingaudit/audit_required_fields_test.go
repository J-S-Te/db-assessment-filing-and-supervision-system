package filingaudit

import (
	"slices"
	"testing"
	"time"
)

// TestRequiredFieldCoverageKeepsUncheckedObjectNumber 用途 验证同份表有多个对象时逐个登记编号栏。
// 参数 t 为测试上下文。
// 返回值 无。已读编号覆盖了另一个对象的缺项时失败。
func TestRequiredFieldCoverageKeepsUncheckedObjectNumber(t *testing.T) {
	doc := Document{AttachmentID: "form-file", Kind: form, FileName: "备案表.docx", Lines: []Line{
		{Text: "02 定级对象编号", Location: "第 1 段", FormRow: &filingFormRow{Table: 2, Page: 1,
			Cells: []filingFormCell{{Text: "02 定级对象编号", Line: 0}, {Text: "260001", Line: 1}}}},
		{Text: "260001", Location: "第 2 段", Structure: &wordLocation{Table: 2, Row: 2, Column: 2}},
		{Text: "02 定级对象编号", Location: "第 3 段", FormRow: &filingFormRow{Table: 2, Page: 2,
			Cells: []filingFormCell{{Text: "02 定级对象编号", Line: 2}, {Line: 3}}}},
		{Location: "第 4 段", Structure: &wordLocation{Table: 3, Row: 2, Column: 2}},
	}}
	var checks []Result
	for _, rule := range Rules() {
		checks = append(checks, Result{RuleID: rule.ID, Status: "pass", Message: "已核对",
			Evidence: []Evidence{doc.evidenceAt("第 2 段", "260001")}})
	}
	coverage := AuditCoverage([]Document{doc}, BatchResult{}, checks, true)
	AttachWordEvidenceAnchors([]Document{doc}, checks, coverage, nil)
	var numbers []AuditSubcheck
	for _, check := range coverage.Subchecks {
		if check.Key == filingObjectField {
			numbers = append(numbers, check)
		}
	}
	if len(numbers) != 2 {
		t.Fatalf("应逐对象登记编号栏，实际 %+v", numbers)
	}
	if numbers[0].Status != "checked" || numbers[1].Status != "insufficient_evidence" ||
		len(numbers[0].Evidence) != 1 || numbers[0].Evidence[0].WordAnchor.Paragraph != 2 {
		t.Fatalf("同一原件的实际数字格与缺项必须保留各自的状态和位置：%+v", numbers)
	}
	if coverage.Status != "partial" || !slices.ContainsFunc(coverage.Gaps, func(gap CoverageGap) bool {
		return gap.AttachmentID == "form-file" && gap.Location == "第 4 段"
	}) {
		t.Fatalf("缺项应在该原件的实际栏位待复核：%+v", coverage)
	}
}

// TestRequiredFieldCoverageKeepsDataTableFactsSeparate 用途 验证表六重复字段按实际物理表核对。
// 参数 t 为测试上下文。
// 返回值 无。将第一张表的实填值误用于第二张表，或将栏名误作实填时失败。
func TestRequiredFieldCoverageKeepsDataTableFactsSeparate(t *testing.T) {
	doc := Document{AttachmentID: "split-form", Kind: form, FileName: "材料.zip / 备案表.docx", Lines: []Line{
		{Text: "04 数据安全责任部门", Location: "第 1 段", FormRow: &filingFormRow{Table: 6, Page: 1,
			Cells: []filingFormCell{{Text: "04 数据安全责任部门", Line: 0}, {Text: "研发部", Line: 1}}}},
		{Text: "研发部", Location: "第 2 段", Structure: &wordLocation{Table: 6, Row: 4, Column: 2}},
		{Text: "04 数据安全责任部门", Location: "第 3 段", FormRow: &filingFormRow{Table: 6, Page: 2,
			Cells: []filingFormCell{{Text: "04 数据安全责任部门", Line: 2}, {Line: 3}}}},
		{Location: "第 4 段", Structure: &wordLocation{Table: 7, Row: 4, Column: 2}},
	}}
	coverage := AuditCoverage([]Document{doc}, BatchResult{}, nil, true)
	AttachWordEvidenceAnchors([]Document{doc}, nil, coverage, nil)
	var departments []AuditSubcheck
	for _, check := range coverage.Subchecks {
		if check.Key == filingDataDepartmentField {
			departments = append(departments, check)
		}
	}
	if len(departments) != 2 || departments[0].Status != "checked" ||
		departments[1].Status != "insufficient_evidence" || len(departments[1].Evidence) != 0 {
		t.Fatalf("第一张表的已填写字段不能完成第二张表的核对：%+v", departments)
	}
	if departments[0].Evidence[0].Quote != "研发部" ||
		departments[0].Evidence[0].WordAnchor != (WordEvidenceAnchor{Paragraph: 2, Table: 6, Row: 4, Column: 2}) {
		t.Fatalf("应引用实填单元格的连续原文和位置：%+v", departments[0].Evidence)
	}
}

// TestRequiredFieldCoverageRegistersEntireMissingRows 用途 验证整行省略也进入待核分母。
// 参数 t 为测试上下文。
// 返回值 无。漏登记或把不同物理表的总数拼接为已核时失败。
func TestRequiredFieldCoverageRegistersEntireMissingRows(t *testing.T) {
	doc := Document{AttachmentID: "form-file", Kind: form, FileName: "备案表.docx", Lines: []Line{
		{Text: "14 本次备案的定级对象数量 1", Location: "第 1 段", FormRow: &filingFormRow{Table: 1, Page: 1,
			Cells: []filingFormCell{{Text: "14 本次备案的定级对象数量", Line: 0}, {Text: "1", Line: 0}}}},
		{Text: "15 定级对象总数（含本次备案） 0", Location: "第 2 段", FormRow: &filingFormRow{Table: 1, Page: 2,
			Cells: []filingFormCell{{Text: "15 定级对象总数（含本次备案）", Line: 1}, {Text: "0", Line: 1}}}},
		{Text: "01 定级对象名称 示例系统", Location: "第 3 段", FormRow: &filingFormRow{Table: 2, Page: 3,
			Cells: []filingFormCell{{Text: "01 定级对象名称", Line: 2}, {Text: "示例系统", Line: 2}}}},
	}}
	var checks []Result
	for _, rule := range Rules() {
		checks = append(checks, Result{RuleID: rule.ID, Status: "pass", Message: "已核对",
			Evidence: []Evidence{doc.evidenceAt("第 3 段", "示例系统")}})
	}
	coverage := AuditCoverage([]Document{doc}, BatchResult{}, checks, true)
	counts := map[string]int{}
	for _, check := range coverage.Subchecks {
		if check.RuleID != "object_number" {
			continue
		}
		counts[check.Key]++
		if check.Status != "insufficient_evidence" || check.target.Location == "" {
			t.Fatalf("缺少完整同表原文的栏位应在所属表待核：%+v", check)
		}
	}
	if counts[filingObjectField] != 1 || counts[filingCurrentCount] != 2 ||
		counts[filingTotalCount] != 2 || counts[filingCountRelation] != 2 {
		t.Fatalf("省略行和每份表的数量关系都需要记录：%+v", counts)
	}
	local := Evaluate([]Document{doc}, Unit{}, time.Time{})
	if slices.ContainsFunc(local, func(check Result) bool {
		return check.RuleID == "object_number" && check.Status == "fail"
	}) {
		t.Fatalf("本地规则也不能将物理表一之间的两个总数判为矛盾：%+v", local[0])
	}
	doc.Lines[1].FormRow.Page = doc.Lines[0].FormRow.Page
	plan := PlanAuditSubchecks([]Document{doc}, Unit{})
	if !slices.ContainsFunc(plan, func(check AuditSubcheck) bool {
		return check.Key == filingCountRelation && check.Status == "issue_found" && len(check.Evidence) == 2
	}) || Evaluate([]Document{doc}, Unit{}, time.Time{})[0].Status != "fail" {
		t.Fatal("取自同一表一的两个总数仍应复算并确认矛盾")
	}
}

// TestRequiredFieldCoverageConfirmsOnlyProvenDefect 用途 验证新增字段缺陷不会升级原来待核的问题。
// 参数 t 为测试上下文。
// 返回值 无。原结构化事项、原文字待核或新缺陷的状态错误时失败。
func TestRequiredFieldCoverageConfirmsOnlyProvenDefect(t *testing.T) {
	doc := Document{AttachmentID: "form-file", Kind: form, FileName: "备案表.docx"}
	checks := []Result{{RuleID: UnitInformationRuleID, Status: "manual", Message: "人工复核旧的文字事项",
		Evidence: []Evidence{doc.evidenceAt("第 1 段", "旧的文字事项")}, findings: []reviewFinding{
			{Kind: "defect", Field: "unit", Text: "旧事项尚缺最终证明",
				Evidence: []Evidence{doc.evidenceAt("第 2 段", "一处既有单位字段")}},
		}}}
	field := plannedFieldSubcheck(doc, UnitInformationRuleID, "district_code", "区划代码", evaluation{
		Failed: []string{"区划代码位数有误"}, Evidence: []Evidence{doc.evidenceAt("第 3 段", "123")},
	})
	ApplyProvenFieldSubchecks(checks, []AuditSubcheck{field})
	issues := AuditIssues(checks, nil)
	counts := map[string]string{}
	for _, issue := range issues {
		counts[issue.Message] = issue.Status
	}
	if checks[0].Status != "fail" || counts["区划代码位数有误"] != "confirmed" ||
		counts["旧事项尚缺最终证明"] != "pending" || counts["人工复核旧的文字事项"] != "pending" {
		t.Fatalf("只有新增有独立证明的事项能确认为缺陷：%+v", issues)
	}
}
