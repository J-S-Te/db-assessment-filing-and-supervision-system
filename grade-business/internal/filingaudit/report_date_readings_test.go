package filingaudit

import (
	"slices"
	"strings"
	"testing"
)

// TestReportComparableDatesReadCurrentFieldAndNarrative 用途 验证实填标签、明确正文时点及其原文位置。
// 参数 t 为合成定级报告的解析回归上下文。
// 返回值 无。建设、计划、试运行和无标签落款不参与跨件日期比对。
func TestReportComparableDatesReadCurrentFieldAndNarrative(t *testing.T) {
	for _, test := range []struct {
		name, text, field, day string
	}{
		{"本次定级标签", "本次定级日期：2025年3月5日", "classification_date", "2025-03-05"},
		{"实际投运标签", "实际投入运行日期：2025年2月3日", "commission_date", "2025-02-03"},
		{"实际投运声明", "本系统于2025年2月3日正式投入运行。", "commission_date", "2025-02-03"},
		{"完成本次定级", "本定级对象于2025年3月5日完成本次定级。", "classification_date", "2025-03-05"},
		{"报告正文建设月", "定级对象于2024年4月由合成单位负责建设，目前由合成单位负责运行维护。", "", ""},
		{"报告结尾无标签", "2025年3月5日", "", ""},
		{"计划投运", "本系统计划于2025年2月3日正式投入运行。", "", ""},
		{"试运行", "本系统于2025年2月3日投入试运行。", "", ""},
		{"否定投运", "本系统于2025年2月3日尚未正式投入运行。", "", ""},
		{"其他系统", "其他系统于2025年2月3日正式投入运行。", "", ""},
		{"历史时点", "本定级对象于2025年3月5日完成上次定级。", "", ""},
		{"评审时点", "本定级对象于2025年3月5日完成专家定级评审。", "", ""},
		{"模板示例", "例如：本系统于2025年2月3日正式投入运行。", "", ""},
		{"无日份", "本系统于2025年2月正式投入运行。", "", ""},
		{"无效日份", "本系统于2025年2月30日正式投入运行。", "", ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			doc := auditFixture(report, "合成定级报告.docx", "定级对象名称：合成系统", test.text)
			fields := crossMaterialDateFields(doc)
			if test.field == "" {
				if len(fields) != 0 {
					t.Fatalf("非本次同口径的日期不能形成比对字段：%+v", fields)
				}
				return
			}
			if got := fields[test.field]; len(fields) != 1 || len(got) != 1 || got[0].text != test.day ||
				got[0].source.Location != doc.Lines[1].Location || got[0].source.AttachmentID != doc.AttachmentID ||
				!strings.Contains(test.text, got[0].source.Quote) || !strings.Contains(got[0].source.Quote, "日") {
				t.Fatalf("应提取真实完整日期并保留报告原文位置：%+v", fields)
			}
		})
	}
}

// TestReportNarrativeDatesSettleOnlyMatchingObject 用途 验证新增日期必须仍通过双方同对象和原文定位门禁。
// 参数 t 为有相同名称和不同名称的合成主材料测试上下文。
// 返回值 无。有双边实填才收口，无同口径原文时保留已有一侧的引文。
func TestReportNarrativeDatesSettleOnlyMatchingObject(t *testing.T) {
	const dateSentence = "本定级对象于2025年3月5日完成本次定级"
	const operationSentence = "本系统于2025年2月4日正式投入运行"
	first := auditFixture(form, "合成备案表.docx", "定级对象名称：合成系统",
		"定级时间：2025年3月5日", "投入运行日期：2025年2月3日")
	reportDoc := auditFixture(report, "合成定级报告.docx", "定级对象名称：合成系统",
		dateSentence+"。"+operationSentence+"。")
	got, focused := compareFollowupDateFields(first, reportDoc, "合成系统")
	if len(focused) != 0 || got.Status != "fail" || len(got.findings) != 2 {
		t.Fatalf("同一对象应按不同口径直接比对报告正文：%+v，候选：%+v", got, focused)
	}
	for _, test := range []struct{ field, kind, quote string }{
		{"classification_date", "checked", dateSentence},
		{"commission_date", "cross_defect", operationSentence},
	} {
		if !slices.ContainsFunc(got.findings, func(finding reviewFinding) bool {
			return finding.Field == crossDateFieldPrefix+test.field && finding.Kind == test.kind &&
				len(finding.Evidence) == 2 && finding.Evidence[1].Quote == test.quote &&
				finding.Evidence[1].Location == reportDoc.Lines[1].Location
		}) {
			t.Fatalf("应保留当前口径对应的报告原文短句：%+v", got)
		}
	}
	reportDoc.Lines[0].Text = "定级对象名称：其他系统"
	if got := localDateResolutions(first, reportDoc); len(got) != 0 {
		t.Fatalf("其他对象即使有明确日期也不能进行比较：%+v", got)
	}
}

// TestReportDateEvidenceRequiresActualValueCell 用途 验证解析后只读取同一表格行内实际日期格。
// 参数 t 为含并排字段、空格及错行日期的合成 Word 测试上下文。
// 返回值 无。日期应可打开原件实际填值所在表格位置。
func TestReportDateEvidenceRequiresActualValueCell(t *testing.T) {
	var markup strings.Builder
	markup.WriteString(`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:tbl>`)
	writeObjectFieldRows(&markup, [][]string{
		{"本次定级日期", "2025年3月5日"},
		{"实际投入运行日期", ""},
		{"无关日期", "2025年2月3日"},
	})
	markup.WriteString(`</w:tbl></w:body></w:document>`)
	doc := parseSyntheticFilingDocx(t, markup.String())
	doc.Kind, doc.AttachmentID, doc.FileName = report, "合成报告", "合成报告.docx"
	fields := crossMaterialDateFields(doc)
	if len(fields["classification_date"]) != 1 || len(fields["commission_date"]) != 0 {
		t.Fatalf("报告字段不得跨到下一行借取日期：%+v", fields)
	}
	proof := fields["classification_date"][0].source
	if proof.Quote != "2025年3月5日" || !slices.ContainsFunc(doc.Lines, func(line Line) bool {
		return line.Location == proof.Location && line.Structure != nil &&
			line.Structure.Row == 1 && line.Structure.Column == 2
	}) {
		t.Fatalf("日期的引文和位置必须属于实填值格：%+v", proof)
	}
}

// TestMissingReportDatesDoNotReuseConstructionOrClosingDate 用途 验证只有建设月、无标签日期的报告不会被推断出实填值。
// 参数 t 为完整报告与备案表的合成比对上下文。
// 返回值 无。两项保留待核，只有备案表来源可供已填值复核。
func TestMissingReportDatesDoNotReuseConstructionOrClosingDate(t *testing.T) {
	first := auditFixture(form, "合成备案表.docx", "定级对象名称：合成系统",
		"定级时间：2026年10月22日", "投入运行日期：2024年4月2日")
	doc := auditFixture(report, "合成定级报告.docx", "定级对象名称：合成系统",
		"定级对象于2024年4月由合成单位负责建设，目前由合成单位负责运行维护。",
		"2026年10月22日")
	result, focus := compareFollowupDateFields(first, doc, "合成系统")
	if len(focus) != 0 || result.Status != "manual" || len(result.findings) != 2 {
		t.Fatalf("建设月份和无标签报告日期不应参与同口径比对：%+v", result)
	}
	for _, finding := range result.findings {
		if finding.Kind != "pending" || !strings.Contains(finding.Text, "定级报告侧未定位到") ||
			len(finding.Evidence) != 1 || finding.Evidence[0].AttachmentID != first.AttachmentID {
			t.Fatalf("应保留可定位的表内实填证据并说明报告侧取证范围：%+v", finding)
		}
	}
}
