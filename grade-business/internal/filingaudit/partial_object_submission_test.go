package filingaudit

import (
	"os"
	"slices"
	"strings"
	"testing"
)

// TestPartialSubmissionTakesOnlyProvenPhysicalPair 用途 验证实交一组主件时，只凭实填归属结清该对象。
// 参数 t 为物理表格与报告归属回归测试上下文。
// 返回值 无。
func TestPartialSubmissionTakesOnlyProvenPhysicalPair(t *testing.T) {
	tables := inventoryFixtureTables("第二级")
	tables[0].rows[1][1], tables[0].rows[1][3] = "2", "2"
	tables[1].rows = append(tables[1].rows, []string{"07网络互联情况", "☑3与本单位其他系统连接"})
	tables[2].rows = tables[2].rows[1:]
	filing := inventoryWordFixture(t, "", tables)
	design := interconnectionTestReport("合成甲系统", "该定级对象与融合门户存在待办数据交互。")
	design.Lines = append(design.Lines, Line{Location: "第 9 段", Text: "（一）责任主体"},
		Line{Location: "第 10 段", Text: "合成备案单位为该定级对象的定级责任单位。"})
	if got := dateComparisonObject(filing, design); got != "合成甲系统" {
		t.Errorf("表一总数不能否定已独立核实的对象，实际 %q", got)
	}
	if checks := PlanInterconnectionSubchecks([]Document{filing, design}, nil); len(checks) != 1 ||
		checks[0].Status != "checked" || !strings.Contains(checks[0].Evidence[1].Quote, "融合门户") {
		t.Errorf("同对象实际系统间数据交互应核实互联存在：%+v", checks)
	}
	if check := filingCountFixtureCheck(t, []Document{filing, design}, 3); check.Status != "issue_found" ||
		!strings.Contains(check.Message, "表三缺少1张") || strings.Contains(check.Message, "归属待核") {
		t.Errorf("应只报未提交对象的缺表：%+v", check)
	}
	design.Lines[len(design.Lines)-1].Text = "另一备案单位为该定级对象的定级责任单位。"
	if got := dateComparisonObject(filing, design); got != "" {
		t.Errorf("不能对照同名但异单位的对象：%q", got)
	}
}

// TestTaizhouPartialSubmissionOriginals 用途 离线复核实交一组主件的两张矩阵、互联、日期和主管人员。
// 参数 t 为测试上下文，使用环境变量配置备案表和定级报告的本机原件路径。
// 返回值 无，每项要求存在能打开双方原件的回执。
func TestTaizhouPartialSubmissionOriginals(t *testing.T) {
	formPath, reportPath := os.Getenv("GRADE_TAIZHOU_FORM_DOC"), os.Getenv("GRADE_TAIZHOU_REPORT_DOCX")
	if formPath == "" || reportPath == "" {
		t.Skip("未指定台职院网上办事大厅备案表与定级报告")
	}
	filing := parseLocalCatiFiling(t, formPath, form)
	design := parseLocalCatiFiling(t, reportPath, report)
	docs := []Document{filing, design}
	plan := PlanAuditSubchecks(docs, Unit{})
	plan = append(plan, PlanInterconnectionSubchecks(docs, nil)...)
	coverage, issues := InitialPreparedAuditReview(docs, plan)
	for _, want := range []struct {
		key, status     string
		reportParagraph int
	}{
		{"compare_business_matrix_selection", "checked", 0},
		{"compare_service_matrix_selection", "checked", 0},
		{interconnectionConsistencyField, "checked", 17},
		{crossDateFieldPrefix + "commission_date", "checked", 7},
		{personnelContactField, "issue_found", 34},
	} {
		index := slices.IndexFunc(coverage.Subchecks, func(check AuditSubcheck) bool { return check.Key == want.key })
		if index < 0 {
			t.Errorf("缺少 %s 回执", want.key)
			continue
		}
		check := coverage.Subchecks[index]
		if check.Status != want.status || !slices.ContainsFunc(check.Evidence, func(ref Evidence) bool {
			return ref.AttachmentID == filing.AttachmentID && ref.WordAnchor.Table > 0
		}) || !slices.ContainsFunc(check.Evidence, func(ref Evidence) bool {
			return ref.AttachmentID == design.AttachmentID && ref.WordAnchor.Paragraph > 0 &&
				(want.reportParagraph == 0 && ref.WordAnchor.Table > 0 || ref.WordAnchor.Paragraph == want.reportParagraph)
		}) {
			t.Errorf("%s 应为 %s 并引用双方原件，实际 %s (%d 条引用)",
				want.key, want.status, check.Status, len(check.Evidence))
		}
	}
	if !slices.ContainsFunc(issues, func(issue Issue) bool {
		return issue.RuleID == "responsible_person" && issue.Status == "confirmed" &&
			slices.ContainsFunc(issue.Evidence, func(ref Evidence) bool { return ref.WordAnchor.Table > 0 }) &&
			slices.ContainsFunc(issue.Evidence, func(ref Evidence) bool {
				return ref.AttachmentID == design.AttachmentID && ref.WordAnchor.Paragraph > 0
			})
	}) {
		t.Errorf("应有主管人员的确认补正，且能打开双边实际出处")
	}
}
