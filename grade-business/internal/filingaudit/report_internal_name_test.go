package filingaudit

import (
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

// TestReportInternalNameConsistency 用途 核对报告本次对象名称中的“系统”是否被漏写。
// 参数 t 为使用正式 Word 解析及审核发布入口的测试上下文。
// 返回值 无，验证内部缺陷、原件位置、格式等价和上下文排除条件。
func TestReportInternalNameConsistency(t *testing.T) {
	const full = "台州市玉环市馆室一体化系统"
	const short = "台州市玉环市馆室一体化"
	for _, example := range []struct {
		name, intro, construction, duty, want string
	}{
		{"名称括号外补系统", "", "", "按照网络安全法的相关要求，此次备案的（" + short + "）系统的网络安全保护义务由本单位履行。", "（" + short + "）系统"},
		{"名称字段漏系统", "", "定级对象名称：( " + short + " )", "", "( " + short + " )"},
		{"构成正文名称漏系统", "", short + "部署在政务云。", "", short},
		{"全名的外层括号和空格", "", "定级对象名称：( " + full + " )", "此次备案的（" + full + "）系统的网络安全保护义务由本单位履行。", ""},
		{"完整名称作为主语", "", full + "部署在政务云。", "此次备案的" + full + "的网络安全保护义务由本单位履行。", ""},
		{"有明确简称", "本系统全称为“" + full + "”（以下简称“" + short + "”）。", short + "部署在政务云。", "", ""},
		{"以本系统声明简称", "本系统以下简称“" + short + "”。", short + "部署在政务云。", "", ""},
		{"其他系统的简称", "本系统为“" + full + "”，外部调阅平台简称“" + short + "”。", short + "部署在政务云。", "", short},
		{"正式名称字段仍需全称", "本系统以下简称“" + short + "”。", "定级对象名称：" + short, "", short},
		{"正式备案声明仍需全称", "本系统以下简称“" + short + "”。", "", "此次备案的（" + short + "）系统的网络安全保护义务由本单位履行。", "（" + short + "）系统"},
		{"业务描述和当前对象通称", "", "该系统提供" + short + "功能。", "本系统的网络安全保护义务由本单位履行。", ""},
		{"其他系统和非相邻后缀", "", "外部的（" + short + "）系统为学校提供服务。", "此次备案的（" + short + "）共享系统的网络安全保护义务由本单位履行。", ""},
		{"示例引用", "", "示例：定级对象名称：" + short, "", ""},
	} {
		t.Run(example.name, func(t *testing.T) {
			doc := reportInternalNameFixture(t, example.intro, example.construction, example.duty, "（"+full+"）")
			docs := []Document{doc}
			plan := PlanAuditSubchecks(docs, Unit{})
			_, initial := InitialPreparedAuditReview(docs, plan)
			checks := Evaluate(docs, Unit{}, time.Time{})
			ApplyProvenFieldSubchecks(checks, plan)
			checks = EnforceEvidenceBoundResults(checks)
			coverage := AuditCoverage(docs, BatchResult{SubcheckPlan: plan}, checks, true)
			ReconcileTerminalAuditSummary(checks, coverage, docs)
			EnforcePreparedCrossAnchors(checks, coverage, docs)
			terminal := PublishTerminalAuditIssues(checks, coverage, docs)
			assertReportInternalNameIssue(t, initial, example.want, full)
			assertReportInternalNameIssue(t, terminal, example.want, full)
		})
	}
}

// TestYuhuanOriginalReportInternalNameConsistency 用途 用用户提供的旧版 Word 报告核对实际 R05 引文。
// 参数 t 为从环境变量读取已授权原件的本地测试上下文。
// 返回值 无，验证报告内完整名称与实际引文可分别定位。
func TestYuhuanOriginalReportInternalNameConsistency(t *testing.T) {
	path := os.Getenv("GRADE_YUHUAN_REPORT_DOC")
	if path == "" {
		t.Skip("未指定玉环定级报告原件")
	}
	doc := parseLocalCatiFiling(t, path, report)
	docs := []Document{doc}
	_, issues := InitialPreparedAuditReview(docs, PlanAuditSubchecks(docs, Unit{}))
	assertReportInternalNameIssue(t, issues, "（台州市玉环市馆室一体化）系统", "台州市玉环市馆室一体化系统")
	at := slices.IndexFunc(issues, func(issue Issue) bool { return issue.CheckKey == "report_system_name_consistency" })
	if issues[at].Code != "R05" || issues[at].Evidence[0].WordAnchor.Paragraph != 31 {
		t.Fatalf("应定位到玉环报告 R05 第 31 段，实际 %+v", issues[at])
	}
}

// assertReportInternalNameIssue 用途 验证发布的问题及同一报告内各自的定位。
// 参数 t、issues、actual、expected 为测试上下文、待验问题及预期实际和完整名称。
// 返回值 无，actual 为空时不允许发布本字段的问题。
func assertReportInternalNameIssue(t *testing.T, issues []Issue, actual, expected string) {
	t.Helper()
	var matches []Issue
	for _, issue := range issues {
		if issue.CheckKey == "report_system_name_consistency" {
			matches = append(matches, issue)
		}
	}
	if actual == "" && len(matches) == 0 {
		return
	}
	if len(matches) != 1 || actual == "" {
		t.Fatalf("对象名称缺陷应与正文实填名称对应，期望 %q，实际 %+v", actual, matches)
	}
	issue := matches[0]
	if issue.Kind != "defect" || issue.Status != "confirmed" || issue.Actual != actual ||
		issue.Expected != expected || len(issue.Evidence) != 2 ||
		!strings.Contains(issue.Evidence[0].Quote, actual) ||
		!strings.Contains(issue.Evidence[1].Quote, expected) ||
		issue.Evidence[0].AttachmentID != issue.Evidence[1].AttachmentID ||
		issue.Evidence[0].WordAnchor.Paragraph == 0 || issue.Evidence[0].WordAnchor.Table != 0 ||
		issue.Evidence[1].WordAnchor.Row != 2 || issue.Evidence[1].WordAnchor.Column != 1 {
		t.Fatalf("缺陷应带报告正文段和 R14 实填格的原件证据，实际 %+v", issue)
	}
}

// reportInternalNameFixture 用途 通过正式解析入口构造各处对象名称位于不同段落的合成报告。
// 参数 t、intro、construction、duty 和 name 为测试上下文、各正文段及结论表名称。
// 返回值 保留实际章节、正文段与结论表物理位置的报告。
func reportInternalNameFixture(t *testing.T, intro, construction, duty, name string) Document {
	t.Helper()
	var markup strings.Builder
	markup.WriteString(`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>`)
	for _, text := range []string{"（一）责任主体", intro, "（二）定级对象构成", construction,
		"（五）网络安全责任", duty, "（三）安全保护等级的确定"} {
		markup.WriteString(`<w:p><w:r><w:t xml:space="preserve">` + text + `</w:t></w:r></w:p>`)
	}
	markup.WriteString(`<w:tbl>`)
	writeObjectFieldRows(&markup, [][]string{{"定级对象名称", "安全保护等级"}, {name, "第二级"}})
	markup.WriteString(`</w:tbl></w:body></w:document>`)
	doc := parseSyntheticFilingDocx(t, markup.String())
	doc.Kind, doc.AttachmentID, doc.FileName = report, "report-local-name", "合成定级报告.docx"
	return doc
}
