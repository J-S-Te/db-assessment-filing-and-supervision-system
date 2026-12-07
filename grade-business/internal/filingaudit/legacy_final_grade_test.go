package filingaudit

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

const legacyFinalGradeSummaryFixture = "表三最终等级未提供，无法与定级报告R14“第二级”核对，待核实表三最终等级实填值。"

// TestLegacyFinalGradeReceiptUsesBoundSelection 用途 验证旧版备案表的唯一完全包围的实勾字段才交给最终等级比较。
// 参数 t 为仅有段落结构的合成备案表和明确报告结论及边界用例。
// 返回值 无。
func TestLegacyFinalGradeReceiptUsesBoundSelection(t *testing.T) {
	reportDoc, _, _ := reportConclusionNameFixture(t, "合成系统")
	for _, tc := range []struct {
		name, mark, object string
		modify             func([]Document)
		want               string
	}{
		{"五个关锚点齐全", "√第二级 □第三级 □第四级 □第五级", "合成系统", nil, "checked"},
		{"全套选项仍可核对", "□第一级 √第二级 □第三级 □第四级 □第五级", "合成系统", nil, "checked"},
		{"不同实填应确认差异", "□第二级 √第三级 □第四级 □第五级", "合成系统", nil, "issue_found"},
		{"不同对象", "√第二级 □第三级 □第四级 □第五级", "另一个系统", nil, ""},
		{"两项实勾", "√第二级 √第三级 □第四级 □第五级", "合成系统", nil, ""},
		{"只有一个摘录", "√第二级", "合成系统", nil, ""},
		{"空勾选", "□第二级 □第三级 □第四级 □第五级", "合成系统", nil, ""},
		{"定级时间边界丢失", "√第二级 □第三级 □第四级 □第五级", "合成系统", func(docs []Document) {
			docs[0].Lines[10].Text = "第另一个字段"
		}, ""},
		{"表三另写对象", "√第二级 □第三级 □第四级 □第五级", "合成系统", func(docs []Document) {
			lines := docs[0].Lines
			head := []Line{{Text: "定级对象名称"}, {Text: "另一系统"}}
			docs[0].Lines = slices.Insert(lines, 7, head...)
			for i := range docs[0].Lines {
				docs[0].Lines[i].Location = fmt.Sprintf("第 %d 段", i+1)
			}
		}, ""},
		{"段落不连续", "√第二级 □第三级 □第四级 □第五级", "合成系统", func(docs []Document) {
			docs[0].Lines[8].Location = "第 92 段"
		}, ""},
		{"不得把缺失docx结构当旧版", "√第二级 □第三级 □第四级 □第五级", "合成系统", func(docs []Document) {
			docs[0].FileName = "备案表.docx"
		}, ""},
		{"表三范围不唯一", "√第二级 □第三级 □第四级 □第五级", "合成系统", func(docs []Document) {
			docs[0].Lines = append(docs[0].Lines, Line{Location: "第 13 段", Text: "表三（2/2）定级对象定级情况"})
		}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc := auditFixture(form, "备案表.doc",
				"表一 单位基本情况",
				"表二（ / ）定级对象情况", "定级对象", tc.object, "定级对象编号", "2",
				"表三（ / ）定级对象定级情况", "定级对象安全保护等级", tc.mark, "", "定级时间", "2026年9月4日")
			for i := range doc.Lines {
				doc.Lines[i].Location = fmt.Sprintf("第 %d 段", i+1)
			}
			docs := []Document{doc, reportDoc}
			if tc.modify != nil {
				tc.modify(docs)
			}
			plan := PlanAuditSubchecks(docs, Unit{})
			index := slices.IndexFunc(plan, func(item AuditSubcheck) bool { return item.Key == finalProtectionComparisonField })
			if tc.want == "" {
				if index >= 0 {
					t.Fatalf("无清晰范围的原件不能产生实填等级回执：%+v", plan[index])
				}
				return
			}
			if index < 0 || plan[index].Status != tc.want || len(plan[index].Evidence) != 2 ||
				plan[index].Evidence[0].Location != "第 9 段" {
				if index < 0 {
					t.Fatalf("没有表三与 R14 的最终等级回执，想要 %s", tc.want)
				}
				t.Fatalf("最终等级须引用真实表三选项，想要 %s 实际 %+v", tc.want, plan[index])
			}
		})
	}
}

// TestLegacyFinalGradePreservesIndependentIssues 用途 验证旧版最终等级复核只结清同范围的缺填复述。
// 参数 t 为缺等级、独立论证、技术占位和不同原件范围的测试上下文。
// 返回值 无。
func TestLegacyFinalGradePreservesIndependentIssues(t *testing.T) {
	doc := auditFixture(form, "备案表.doc",
		"表二（ / ）定级对象情况", "定级对象", "合成系统", "定级对象编号", "2",
		"表三（ / ）定级对象定级情况", "定级对象安全保护等级", "√第二级 □第三级 □第四级 □第五级",
		"定级时间", "2026年9月4日")
	for i := range doc.Lines {
		doc.Lines[i].Location = fmt.Sprintf("第 %d 段", i+1)
	}
	reportDoc, _, _ := reportConclusionNameFixture(t, "合成系统")
	docs := []Document{doc, reportDoc}
	coverage := &Coverage{Status: "partial", Subchecks: PlanAuditSubchecks(docs, Unit{}),
		Gaps: []CoverageGap{{Reason: "独立的编号跨材料技术缺口"}}}
	const discussion = "表一14本次二级对象数量仍待核对。"
	const conflict = "表三最终等级第二级，与定级报告R14第三级不一致。"
	const mixed = "表三最终等级未提供，表三02侵害客体及论证依据仍待核。"
	ref := doc.evidenceAt("第 3 段", "合成系统")
	checks := []Result{{RuleID: "object_number", Status: "manual", Message: strings.Join([]string{
		legacyFinalGradeSummaryFixture, discussion, conflict, mixed, incompleteSummaryMessage,
	}, "\n"), Evidence: []Evidence{ref}, findings: []reviewFinding{
		{Field: finalProtectionComparisonField, Kind: "pending", Code: "R14", Text: legacyFinalGradeSummaryFixture,
			Evidence: []Evidence{ref}},
		{Field: filingCurrentReportLevelField, Kind: "pending", Code: "R14", Text: discussion,
			Evidence: []Evidence{ref}},
	}}}
	ReconcileTerminalAuditSummary(checks, coverage, docs)
	result := checks[0]
	if strings.Contains(result.Message, legacyFinalGradeSummaryFixture) || len(result.findings) != 1 ||
		result.findings[0].Field != filingCurrentReportLevelField ||
		!strings.Contains(result.Message, discussion) || !strings.Contains(result.Message, conflict) ||
		!strings.Contains(result.Message, mixed) || !strings.Contains(result.Message, incompleteSummaryMessage) ||
		result.Status != "manual" || len(coverage.Gaps) != 1 {
		t.Fatalf("只能清除同对象表三已证实的旧缺项，真实差异和技术覆盖保留：%+v", result)
	}
}
