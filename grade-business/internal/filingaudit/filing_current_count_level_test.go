package filingaudit

import "testing"

// TestFilingCurrentCountComparesOnlySameObjectFinalLevel 用途 验证表一 14 与 R14 的实填等级分别取证。
// 参数 t 为同对象、缺项及歧义对照的测试上下文。
// 返回值 无。
func TestFilingCurrentCountComparesOnlySameObjectFinalLevel(t *testing.T) {
	for _, tc := range []struct {
		name, object, final, second, fourth, status string
	}{
		{"同对象发生冲突", "测试业务系统", "第三级", "1个", "0个", "issue_found"},
		{"累计级别不干扰", "测试业务系统", "第二级", "1个", "0个", "checked"},
		{"另一对象", "另一业务系统", "第三级", "1个", "0个", ""},
		{"仅有分项等级", "测试业务系统", "", "1个", "0个", ""},
		{"当前分项未填全", "测试业务系统", "第三级", "1个", "", ""},
		{"存在两格实填一", "测试业务系统", "第三级", "1个", "1个", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			formDoc, reportDoc := filingCurrentCountLevelFixtures(tc.object, tc.final, tc.second, tc.fourth)
			var checks []AuditSubcheck
			for _, check := range PlanAuditSubchecks([]Document{formDoc, reportDoc}, Unit{}) {
				if check.Key == filingCurrentReportLevelField {
					checks = append(checks, check)
				}
			}
			if tc.status == "" {
				if len(checks) != 0 {
					t.Fatalf("无明确表一 14 和同对象 R14 实填证据时不得下结论：%+v", checks)
				}
				return
			}
			if len(checks) != 1 || checks[0].Status != tc.status || checks[0].ScopeKey == "" {
				t.Fatalf("应核对表一 14 与同对象报告 R14 的实际等级，期望 %s，实际 %+v", tc.status, checks)
			}
			check := checks[0]
			if tc.status == "issue_found" {
				result := []Result{{RuleID: "object_number", Status: "pass"}}
				ApplyProvenFieldSubchecks(result, checks)
				if check.finding.Kind != "cross_defect" || result[0].Status != "fail" || !result[0].CrossMaterial {
					t.Fatalf("等级冲突应进入正式规则的问题记录，实际 %+v", result)
				}
			}
			if len(check.Evidence) != 3 || check.Evidence[1].AttachmentID != formDoc.AttachmentID ||
				check.Evidence[1].Location != formDoc.Lines[4].Location || check.Evidence[1].Quote != tc.second ||
				check.Evidence[2].AttachmentID != reportDoc.AttachmentID ||
				check.Evidence[2].Location != reportDoc.Lines[11].Location || check.Evidence[2].Quote != tc.final {
				t.Fatalf("核对应保留对应级别标签、实填 1 的格及 R14 最终等级值格，实际 %+v", check.Evidence)
			}
		})
	}
}

// filingCurrentCountLevelFixtures 用途 准备本次数量、不同累计等级和独立 R14 表格。
// 参数 object、final 为报告对象及最终等级，second、fourth 为备案表本次第二、第四级的实填数字。
// 返回值 一份物理备案表和独立定级报告，双方段落均可作为引用。
func filingCurrentCountLevelFixtures(object, final, second, fourth string) (Document, Document) {
	formDoc := Document{Kind: form, AttachmentID: "current", FileName: "备案表.docx", Lines: wordLines([]string{
		"定级对象名称：测试业务系统", "14 本次备案的定级对象数量", "1个",
		"第二级定级对象数", second, "第三级定级对象数", "0个", "第四级定级对象数", fourth, "第五级定级对象数", "0个",
		"15 定级对象总数（含本次备案）", "3个", "第一级定级对象数", "0个", "第二级定级对象数", "1个",
		"第三级定级对象数", "0个", "第四级定级对象数", "2个", "第五级定级对象数", "0个",
	})}
	formDoc.Lines[1].FormRow = fixtureFormRow(formDoc, 1, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10)
	formDoc.Lines[11].FormRow = fixtureFormRow(formDoc, 1, 11, 12, 13, 14, 15, 16, 17, 18, 19, 20, 21, 22)
	reportDoc := Document{Kind: report, AttachmentID: "final", FileName: "定级报告.docx", Lines: wordLines([]string{
		"定级对象名称：" + object,
		"（二）系统服务安全保护等级的确定", "系统服务安全保护等级：第四级",
		"（三）安全保护等级的确定", "定级对象名称", "业务信息安全保护等级", "系统服务安全保护等级", "安全保护等级",
		object, "第二级", "第四级", final,
	})}
	for index := 4; index < len(reportDoc.Lines); index++ {
		row, column := (index-4)/4+1, (index-4)%4+1
		reportDoc.Lines[index].Structure = &wordLocation{Table: 1, Row: row, Column: column}
	}
	return formDoc, reportDoc
}

// TestFilingCurrentReportGradeRequiresR14Evidence 用途 验证报告章节以实际 R14 最终等级取证。
// 参数 t 为跨报告章节和重叠结论的测试上下文。
// 返回值 无。
func TestFilingCurrentReportGradeRequiresR14Evidence(t *testing.T) {
	doc := Document{Kind: report, AttachmentID: "scope", FileName: "定级报告.docx", Lines: wordLines([]string{
		"R13 其他结论", "最终安全保护等级：第四级",
		"R14 最终安全保护等级：第三级",
		"R15 后续说明", "最终安全保护等级：第二级",
	})}
	level, ref := filingCurrentReportGrade(doc)
	if level != "3" || ref.Location != doc.Lines[2].Location || ref.Quote != "最终安全保护等级：第三级" {
		t.Fatalf("不能引用其他章节的等级，实际 %s，出处 %+v", level, ref)
	}
	doc.Lines[3].Text = "最终安全保护等级：第二级"
	if level, _ := filingCurrentReportGrade(doc); level != "" {
		t.Fatalf("R14 中多个明确最终值不一致时应交由后续核对，实际 %s", level)
	}
}
