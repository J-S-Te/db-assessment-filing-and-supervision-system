package filingaudit

import (
	"encoding/json"
	"strings"
	"testing"
)

// TestPublicationBindsPhysicalCellBeforeMerging 用途 验证不同段的回执按同一个物理格收口。
// 参数 t 为同格标记、实填文字以及另一张表的回归测试。
// 返回值 无。
func TestPublicationBindsPhysicalCellBeforeMerging(t *testing.T) {
	cell := &wordLocation{Table: 2, Row: 9, Column: 3, TableIndex: 2, RawRow: 9, RawCol: 2}
	doc := Document{AttachmentID: "form", FileName: "表.docx", Kind: form, Lines: []Line{
		{Location: "第 194 段", Text: "网络互联情况", Structure: cell},
		{Location: "第 195 段", Text: "√3与本单位其他系统连接", Structure: cell},
	}}
	ref := doc.evidenceAt("第 195 段", "√3与本单位其他系统连接")
	got := BuildAuditConclusions(&Coverage{
		Subchecks: []AuditSubcheck{{RuleID: "system_information", Key: "filing_interconnection",
			ScopeKey: "form-table-2", Status: "insufficient_evidence", Message: "请确认互联系统名称", Evidence: []Evidence{ref}}},
		Gaps: []CoverageGap{{SubcheckRuleID: "system_information", SubcheckKey: "filing_interconnection",
			SubcheckScopeKey: "form-table-2", AttachmentID: "form", FileName: "表.docx",
			Location: "第 194 段", Kind: GapKindFieldUnverified, Reason: "未取得该检查点的原件定位和有效字段对应关系"}},
	}, nil, doc)
	if len(got) != 1 || got[0].Reason != "请确认互联系统名称" || len(got[0].Evidence) != 1 ||
		got[0].Evidence[0].Quote != ref.Quote || got[0].Evidence[0].WordAnchor.RawCol != 2 {
		t.Fatalf("应以实填卡片和单元格为准：%+v", got)
	}
}

// TestPublicationKeepsReviewLocationSeparate 用途 验证已知查阅段落能进入结论且不会冒充证据。
// 参数 t 为无双边引文但报告具备已知导航坐标的测试。
// 返回值 无。
func TestPublicationKeepsReviewLocationSeparate(t *testing.T) {
	doc := Document{AttachmentID: "report", FileName: "报告.docx", Kind: report,
		Lines: []Line{{Location: "第 28 段", Text: "业务数据由运行管理部门负责"}}}
	location := IssueReviewLocation{Evidence: doc.evidenceAt("第 28 段", ""), Label: "核查报告范围"}
	got := BuildAuditConclusions(&Coverage{}, []Issue{{ID: "r04", RuleID: "carried_data", Kind: "coverage",
		Status: "pending", Source: "coverage", CheckKey: "filing_report_data_pair",
		Message: "缺少双边可定位原文", ReviewLocations: []IssueReviewLocation{location}}}, doc)
	encoded, err := json.Marshal(got)
	if err != nil || len(got) != 1 || len(got[0].Evidence) != 0 ||
		!strings.Contains(string(encoded), `"reviewLocations"`) ||
		!strings.Contains(string(encoded), `"paragraph":28`) ||
		!strings.Contains(string(encoded), `"previewText":"业务数据由运行管理部门负责"`) {
		t.Fatalf("应保留独立查阅范围及原件摘录：%+v", got)
	}
}

// TestPublicationSettlesUnlocatedPlaceholderWithinScope 用途 验证已完成回执结清同范围占位。
// 参数 t 为两个不同范围及其缺口的测试。
// 返回值 无。
func TestPublicationSettlesUnlocatedPlaceholderWithinScope(t *testing.T) {
	const key = "check_example"
	ref := Evidence{AttachmentID: "doc", FileName: "文件.docx", Location: "第 12 段", Quote: "有效原文"}
	got := BuildAuditConclusions(&Coverage{
		Subchecks: []AuditSubcheck{{RuleID: "system_information", Key: key, ScopeKey: "a", Status: "checked", Evidence: []Evidence{ref}}},
		Gaps: []CoverageGap{
			{SubcheckRuleID: "system_information", SubcheckKey: key, SubcheckScopeKey: "a", Kind: GapKindFieldUnverified,
				AttachmentID: "doc", FileName: "文件.docx", Reason: "未定位原件"},
			{SubcheckRuleID: "system_information", SubcheckKey: key, SubcheckScopeKey: "b", Kind: GapKindFieldUnverified,
				AttachmentID: "doc", FileName: "文件.docx", Reason: "另一范围未定位原件"},
		},
	}, nil)
	if len(got) != 1 || got[0].ScopeKey != "b" {
		t.Fatalf("仅同范围已通过时应清除占位：%+v", got)
	}
}

// TestPublicationUnifiesIndependentNameProducers 用途 验证同组原件冲突不受生成通道和措辞影响。
// 参数 t 为双边名称冲突及报告内部名称差异的测试。
// 返回值 无。
func TestPublicationUnifiesIndependentNameProducers(t *testing.T) {
	a := Document{AttachmentID: "a", FileName: "备案表.docx", Kind: form,
		Lines: []Line{{Location: "第 20 段", Text: "甲系统"}}}
	b := Document{AttachmentID: "b", FileName: "定级报告.docx", Kind: report,
		Lines: []Line{{Location: "第 18 段", Text: "甲应用"}, {Location: "第 32 段", Text: "乙系统"}}}
	bilateral := []Evidence{a.evidenceAt("第 20 段", "甲系统"), b.evidenceAt("第 32 段", "乙系统")}
	coverage := &Coverage{Subchecks: []AuditSubcheck{
		{RuleID: SystemInformationRuleID, Key: "core_object_name", Status: "issue_found", Message: "备案表与报告名称不同", Evidence: bilateral},
		{RuleID: SystemInformationRuleID, Key: reportInternalNameKey, Status: "issue_found", Message: "报告前后名称不同",
			Evidence: []Evidence{b.evidenceAt("第 18 段", "甲应用"), bilateral[1]}},
	}}
	issues := []Issue{{ID: "name", RuleID: SystemInformationRuleID, CheckKey: "math_entity_alignment:system_name",
		Kind: "cross_defect", Status: "confirmed", Message: "名称字段双边取值不符",
		Evidence: []Evidence{mathEvidence("b", "第 32 段", "乙系统"), mathEvidence("a", "第 20 段", "甲系统")}}}
	got := BuildAuditConclusions(coverage, issues, a, b)
	if len(got) != 2 || len(got[0].Evidence) != 2 ||
		got[0].Evidence[0].FileName != a.FileName || got[0].Evidence[0].WordAnchor.Paragraph != 20 {
		t.Fatalf("应合并同一双边结论并保留报告内部差异：%+v", got)
	}
}

// TestPublicationLabelsPhysicalDataSheets 用途 验证同字段的两张表六保留不同张次及原件。
// 参数 t 为同一备案表的两张数据摸底表测试。
// 返回值 无。
func TestPublicationLabelsPhysicalDataSheets(t *testing.T) {
	doc := Document{AttachmentID: "form", FileName: "表.docx", Kind: form, Lines: []Line{
		{Location: "第 500 段", Text: "月增长量", FormRow: &filingFormRow{Table: 6, Page: 3,
			Cells: []filingFormCell{{Location: "第 500 段"}}}},
		{Location: "第 550 段", Text: "月增长量", FormRow: &filingFormRow{Table: 6, Page: 4,
			Cells: []filingFormCell{{Location: "第 550 段"}}}},
	}}
	var checks []AuditSubcheck
	for _, line := range doc.Lines {
		checks = append(checks, AuditSubcheck{RuleID: "carried_data", Key: "filing_form_branch_monthly_growth",
			Status: "issue_found", ScopeKey: line.Location, Message: "月增长量及单位未完整填写",
			Evidence: []Evidence{doc.evidenceAt(line.Location, line.Text)}})
	}
	got := BuildAuditConclusions(&Coverage{Subchecks: checks}, nil, doc)
	if len(got) != 2 || !strings.Contains(got[0].Reason, "[表六第1张]") ||
		!strings.Contains(got[1].Reason, "[表六第2张]") {
		t.Fatalf("应区分两张表六的独立问题：%+v", got)
	}
}
