package filingaudit

import (
	"slices"
	"testing"
	"time"
)

// TestConvertedFilingCitationUsesItsPhysicalRow 用途 复现旧 DOC 转换后表二和表六跨列引文的发布回查。
// 参数 t 为使用原 Word 格位与真实段号形态的回归上下文。
// 返回值 无。同一逻辑行的引文应通过，邻行及另一表的选项不能借用。
func TestConvertedFilingCitationUsesItsPhysicalRow(t *testing.T) {
	doc := Document{Kind: form, AttachmentID: "file", FileName: "合成备案表.doc", Lines: []Line{
		{Location: "第 208 段", Text: "何时投入运行使用", Structure: &wordLocation{Table: 2, Row: 10, Column: 1}},
		{Location: "第 209 段", Text: "2018", Structure: &wordLocation{Table: 2, Row: 10, Column: 2}},
		{Location: "第 210 段", Text: "年", Structure: &wordLocation{Table: 2, Row: 10, Column: 2}},
		{Location: "第 211 段", Text: "5 月", Structure: &wordLocation{Table: 2, Row: 10, Column: 2}},
		{Location: "第 212 段", Text: "20 日", Structure: &wordLocation{Table: 2, Row: 10, Column: 2}},
		{Location: "第 213 段", Text: "表外说明", Structure: &wordLocation{Table: 2, Row: 11, Column: 1}},
		{Location: "第 437 段", Text: "是否重要", Structure: &wordLocation{Table: 6, Row: 3, Column: 1}},
		{Location: "第 438 段", Text: "☑一般数据", Structure: &wordLocation{Table: 6, Row: 3, Column: 2}},
		{Location: "第 439 段", Text: "另一个类别", Structure: &wordLocation{Table: 6, Row: 4, Column: 1}},
		{Location: "第 440 段", Text: "☑核心数据", Structure: &wordLocation{Table: 7, Row: 3, Column: 2}},
	}}
	for _, tc := range []struct{ where, text, want string }{
		{"第 208 段", "何时投入运行使用2018年5月20日", evidenceVerified},
		{"第 208 段", "5月20日表外说明", evidenceUnverifiable},
		{"第 437 段", "是否重要☑一般数据", evidenceVerified},
		{"第 438 段", "一般数据另一个类别", evidenceUnverifiable},
		{"第 437 段", "是否重要☑核心数据", evidenceUnverifiable},
	} {
		ref := doc.evidenceAt(tc.where, tc.text)
		result := LocateEvidence([]Document{doc}, []Result{{Evidence: []Evidence{ref}}})[0]
		if got := result.Evidence[0].VerificationStatus; got != tc.want {
			t.Errorf("%s 在原件段落回查为 %s，预期 %s", tc.text, got, tc.want)
		}
	}
}

// TestCarriedDataFloorUsesPairedOriginalFinalGrade 用途 在等级和数据分级分居两份原件时复算下限。
// 参数 t 为同对象及跨对象反例组成的测试上下文。
// 返回值 无。只允许同对象两个材料补足相应字段。
func TestCarriedDataFloorUsesPairedOriginalFinalGrade(t *testing.T) {
	for _, tc := range []struct {
		name, formObject, formClass, formFinal, reportClass, reportFinal, expected string
	}{
		{"表六重要，报告有最终二级", "档案系统", "重要数据", "", "", "第二级", "第三级"},
		{"报告核心，备案表有最终三级", "档案系统", "", "第三级", "档案数据属于核心数据", "", "第四级"},
		{"对象不同不得借用等级", "其他系统", "重要数据", "", "", "第二级", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			filing := carriedGradeFormFixture(t, tc.formObject, "档案数据", tc.formClass, tc.formFinal)
			design := carriedGradeReportFixture(tc.reportClass, tc.reportFinal)
			docs := []Document{filing, design}
			input := filingRuleResult(t, Evaluate(docs, Unit{}, time.Time{}), "protection_level")
			published := []Result{{RuleID: "protection_level", Status: "pass"}}
			ReconcileTerminalAuditSummary(published, nil, docs)
			for _, result := range []Result{input, published[0]} {
				match := slices.IndexFunc(result.findings, func(item reviewFinding) bool {
					return item.Field == finalDataFloorField
				})
				if tc.expected == "" {
					if match >= 0 {
						t.Fatal("不得把另一定级对象的等级借给本对象")
					}
					continue
				}
				if match < 0 || result.Status != "fail" {
					t.Fatal("未发布等级下限缺陷")
				}
				got := result.findings[match]
				if got.Expected != tc.expected || len(got.Evidence) != 2 ||
					got.Evidence[0].AttachmentID == got.Evidence[1].AttachmentID ||
					got.Evidence[0].WordAnchor.Paragraph == 0 || got.Evidence[1].WordAnchor.Paragraph == 0 {
					t.Fatalf("缺少双侧原件定位和预期等级：%+v", got)
				}
			}
		})
	}
}
