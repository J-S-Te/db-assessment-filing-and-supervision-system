package filingaudit

import (
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

// TestYuhuanOriginalCloudDeploymentAndNumberedR02 用途 回放玉环原件的部署模式差异，保留实际的 R02 自动编号。
// 参数 t 为测试上下文，可从环境变量读取本地备案表和报告。
// 返回值 无，验证报告题名识别与部署模式正式发布记录的原件锚点。
func TestYuhuanOriginalCloudDeploymentAndNumberedR02(t *testing.T) {
	formPath, reportPath := os.Getenv("GRADE_YUHUAN_FORM_DOC"), os.Getenv("GRADE_YUHUAN_REPORT_DOC")
	if formPath == "" || reportPath == "" {
		t.Skip("未指定玉环备案表和定级报告原件")
	}
	filing, reportDoc := parseLocalCatiFiling(t, formPath, form), parseLocalCatiFiling(t, reportPath, report)
	docs := []Document{filing, reportDoc}
	if !r02ContainsDeployment(reportDoc, "部署模式为政务云部署") {
		t.Error("报告中部署模式原句应留在 R02")
	}
	_, issues := InitialPreparedAuditReview(docs, PlanAuditSubchecks(docs, Unit{}))
	deployment := slices.IndexFunc(issues, func(issue Issue) bool {
		return issue.CheckKey == "form_report_cloud_deployment"
	})
	if deployment < 0 {
		t.Error("未公布独立的云计算部署模式不一致")
	} else {
		issue := issues[deployment]
		if issue.Kind != "cross_defect" || issue.Status != "confirmed" || len(issue.Evidence) != 2 ||
			issue.Evidence[0].AttachmentID != filing.AttachmentID ||
			issue.Evidence[1].AttachmentID != reportDoc.AttachmentID ||
			!strings.Contains(issue.Evidence[0].Quote, "公有云") ||
			!strings.Contains(issue.Evidence[1].Quote, "政务云部署") ||
			issue.Evidence[0].WordAnchor.Column <= 0 ||
			issue.Evidence[1].WordAnchor.Paragraph <= 0 {
			t.Errorf("部署模式缺陷应带双方实填格和正文锚点，实际 %+v", issue)
		}
	}
	if slices.ContainsFunc(issues, func(issue Issue) bool {
		return issue.CheckKey == "report_r02_heading_number"
	}) {
		t.Fatal("实际原件 R02 使用 Word 列表编号，不能因为文字层只读取题名就判编号为空")
	}
}

// TestTableFourAndR02PublishOnlyLocatedDeploymentConflicts 用途 核对实际勾选、报告声明和配对边界。
// 参数 t 为使用标准 Word 解析入口的合成测试上下文。
// 返回值 无。语义相容或范围不同时不确认为跨材料矛盾。
func TestTableFourAndR02PublishOnlyLocatedDeploymentConflicts(t *testing.T) {
	cases := []struct {
		name, selected, heading, statement, number string
		conflict                                   bool
	}{
		{"实选公有云和明确政务云模式", "□私有云 ☑公有云 □混合云 □其他____", "( ) 定级对象构成",
			"该定级对象采用云计算技术，部署模式为政务云部署，云平台为合成平台。", "12345", true},
		{"两侧均为公有云", "☑公有 □私有 □混合", "（二）定级对象构成",
			"本系统的云计算部署模式：公有云部署。", "12345", false},
		{"只提平台名称", "☑公有云 □私有云 □混合云", "（二）定级对象构成",
			"云平台名称为政务云。", "12345", false},
		{"只提计划", "☑公有云 □私有云 □混合云", "（二）定级对象构成",
			"本系统规划部署模式为政务云部署。", "12345", false},
		{"示例说明", "☑公有云 □私有云 □混合云", "（二）定级对象构成",
			"示例：部署模式为政务云部署。", "12345", false},
		{"位于另一章节", "☑公有云 □私有云 □混合云", "（三）承载业务",
			"本系统的云部署模式为政务云部署。", "12345", false},
		{"未选标记", "□公有云 □私有云 □混合云", "（二）定级对象构成",
			"本系统的部署模式为政务云部署。", "12345", false},
		{"不唯一勾选", "☑公有云 ☑私有云 □混合云", "（二）定级对象构成",
			"本系统的部署模式为政务云部署。", "12345", false},
		{"报告多种模式", "☑公有云 □私有云 □混合云", "（二）定级对象构成",
			"部署模式为政务云部署。部署模式为私有云部署。", "12345", false},
		{"其他实填与报告一致", "□公有云 □私有云 □混合云 ☑其他 政务云", "（二）定级对象构成",
			"本系统的部署模式为政务云部署。", "12345", false},
		{"不能串用另一对象", "☑公有云 □私有云 □混合云", "（二）定级对象构成",
			"本系统的部署模式为政务云部署。", "98765", false},
	}
	for _, example := range cases {
		t.Run(example.name, func(t *testing.T) {
			filing := deploymentWordFixture(t, "filing", "12345", "☑是 否", example.selected)
			reportDoc := deploymentWordFixture(t, "report", example.number, example.heading, example.statement)
			docs := []Document{filing, reportDoc}
			plan := PlanAuditSubchecks(docs, Unit{})
			checks := Evaluate(docs, Unit{}, time.Time{})
			ApplyProvenFieldSubchecks(checks, plan)
			checks = EnforceEvidenceBoundResults(checks)
			coverage := AuditCoverage(docs, BatchResult{SubcheckPlan: plan}, checks, true)
			ReconcileTerminalAuditSummary(checks, coverage, docs)
			EnforcePreparedCrossAnchors(checks, coverage, docs)
			issues := PublishTerminalAuditIssues(checks, coverage, docs)
			confirmed := slices.IndexFunc(issues, func(issue Issue) bool {
				return issue.CheckKey == "form_report_cloud_deployment" && issue.Status == "confirmed"
			})
			if (confirmed >= 0) != example.conflict {
				t.Fatalf("部署模式冲突期望 %t，实际该事项索引 %d", example.conflict, confirmed)
			}
			if confirmed < 0 {
				return
			}
			issue := issues[confirmed]
			if !slices.ContainsFunc(issues, func(format Issue) bool {
				return format.ID != issue.ID && format.CheckKey == "report_r02_heading_number" &&
					format.Status == "confirmed" && len(format.Evidence) == 1
			}) {
				t.Fatal("同一批次须保留独立的标题格式缺陷")
			}
			if issue.Kind != "cross_defect" || len(issue.Evidence) != 2 ||
				issue.Evidence[0].WordAnchor.Column != 2 ||
				issue.Evidence[0].Quote != "☑公有云" ||
				issue.Evidence[1].Quote != "部署模式为政务云部署" {
				t.Fatalf("部署模式冲突需要两个准确原文坐标，实际 %+v", issue)
			}
		})
	}
}

// TestR02EmptyNumeralKeepsSemanticSection 用途 在保留 R02 正文范围时定位报告自身的编号缺陷。
// 参数 t 为测试上下文。
// 返回值 无。确定的编号缺陷独立发布并只使用自身标题证据。
func TestR02EmptyNumeralKeepsSemanticSection(t *testing.T) {
	for _, example := range []struct {
		heading string
		want    bool
	}{
		{"( ) 定级对象构成", true}, {"（　） 定级对象构成", true},
		{"定级对象构成", false}, {"（二）定级对象构成", false},
	} {
		t.Run(example.heading, func(t *testing.T) {
			const statement = "本系统部署模式为政务云部署。"
			doc := deploymentWordFixture(t, "report", "12345", example.heading, statement)
			if !r02ContainsDeployment(doc, statement) {
				t.Fatal("定级对象构成的正文须保留在 R02")
			}
			docs := []Document{doc}
			_, issues := InitialPreparedAuditReview(docs, PlanAuditSubchecks(docs, Unit{}))
			at := slices.IndexFunc(issues, func(issue Issue) bool {
				return issue.CheckKey == "report_r02_heading_number"
			})
			if (at >= 0) != example.want {
				t.Fatalf("格式缺陷期望 %t，实际事项索引 %d", example.want, at)
			}
			if at >= 0 {
				issue := issues[at]
				if issue.Kind != "defect" || issue.Code != "R02" ||
					len(issue.Evidence) != 1 || issue.Evidence[0].Quote != example.heading ||
					issue.Evidence[0].WordAnchor.Paragraph <= 0 {
					t.Fatalf("格式缺陷须指向缺少编号的 R02 标题，实际 %+v", issue)
				}
			}
		})
	}
}

// deploymentWordFixture 用途 通过正式解析构造带同对象编号与原件位置的备案表或报告。
// 参数 t、kind、number 为测试上下文、原件类型、定级编号，first、second 为勾选或标题与正文。
// 返回值 有正式解析器物理单元格及段落定位的合成材料。
func deploymentWordFixture(t *testing.T, kind, number, first, second string) Document {
	t.Helper()
	var markup strings.Builder
	markup.WriteString(`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>`)
	if kind == "filing" {
		markup.WriteString(`<w:p><w:r><w:t>表二 定级对象情况</w:t></w:r></w:p><w:tbl>`)
		writeObjectFieldRows(&markup, [][]string{{"定级对象名称", "合成系统"}, {"定级对象编号", number}})
		markup.WriteString(`</w:tbl><w:p><w:r><w:t>表四（1/1）新技术新应用场景信息表</w:t></w:r></w:p><w:tbl>`)
		writeObjectFieldRows(&markup, [][]string{
			{"是否采用云计算技术", first}, {"云计算部署模式", second},
		})
		markup.WriteString(`</w:tbl>`)
	} else {
		for _, line := range []string{"定级对象编号：" + number, first, second} {
			markup.WriteString(`<w:p><w:r><w:t xml:space="preserve">` + line + `</w:t></w:r></w:p>`)
		}
	}
	markup.WriteString(`</w:body></w:document>`)
	doc := parseSyntheticFilingDocx(t, markup.String())
	if kind == "report" {
		doc.Kind, doc.AttachmentID, doc.FileName = report, "report-fixture", "合成定级报告.docx"
	}
	return doc
}

// r02ContainsDeployment 用途 检查指定部署原句能从语义 R02 找到。
// 参数 doc 为正式解析的合成或实际报告，phrase 为该正文中的原句片段。
// 返回值 报告中有实际 R02 归属的对应原文时为真。
func r02ContainsDeployment(doc Document, phrase string) bool {
	for i, section := range semanticSectionCodes(doc) {
		if section == "R02" && strings.Contains(doc.Lines[i].Text, phrase) {
			return true
		}
	}
	return false
}
