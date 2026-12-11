package filingaudit

import (
	"slices"
	"strings"
	"testing"
)

// TestTrackCMobileValueCell 用途 验证表四名称取值覆盖右侧合并格及同一合并格内的实填段。
// 参数 t 为真实 Word 解析后的合成原件测试环境。
// 返回值 无。
func TestTrackCMobileValueCell(t *testing.T) {
	for _, fixture := range []struct {
		name, cells string
		column      int
	}{
		{"右侧值格前有空白列", mobileFixtureCell("02 移动应用软件名称、小程序名称等：", "") +
			mobileFixtureCell("", "") + mobileFixtureCell("合成便民服务", "2"), 3},
		{"合并格内另段填写", `<w:tc><w:tcPr><w:gridSpan w:val="4"/></w:tcPr>` +
			mobileFixtureParagraph("02 移动应用软件名称、小程序名称等") +
			mobileFixtureParagraph("合成便民服务") + "</w:tc>", 1},
		{"标签分两段", "<w:tc>" + mobileFixtureParagraph("02 移动应用软件名称、") +
			mobileFixtureParagraph("小程序名称等") + "</w:tc>" +
			mobileFixtureCell("合成便民服务", "3"), 2},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			filing := mobileFixtureForm(t, "☑是 □否", fixture.cells)
			item := branchTestCheck(t, PlanAuditSubchecks([]Document{filing}, Unit{}), "mobile_application")
			if item.Status != "checked" || !slices.ContainsFunc(item.Evidence, func(ref Evidence) bool {
				return ref.Quote == "合成便民服务" && ref.WordAnchor.Column == fixture.column &&
					item.target.Location == ref.Location
			}) {
				t.Fatalf("应定位投递表实际名称内容与格位，实际 %+v", item)
			}
		})
	}
}

// TestTrackCMobileReportComparison 用途 核对同一对象、采用选择和报告章节对跨表比对的限制。
// 参数 t 为具有不同报告原句和归属的合成原件测试环境。
// 返回值 无。
func TestTrackCMobileReportComparison(t *testing.T) {
	for _, sample := range []struct {
		name, adoption, number, body, status string
	}{
		{"一致", "☑是 □否", "260001", "小程序名称：“合成便民服务”。", "checked"},
		{"简称栏名", "☑是 □否", "260001", "小程序：合成便民服务。", "checked"},
		{"同句实填移动应用名", "☑是 □否", "260001", "本系统采用移动互联技术，应用名称为合成便民服务。", "checked"},
		{"明确不一致", "☑是 □否", "260001", "本系统使用“合成综合办件”小程序提供移动服务。", "issue_found"},
		{"列举未承诺完整", "☑是 □否", "260001", "本系统采用移动互联技术，包括但不限于使用“合成综合办件”小程序。", ""},
		{"仅示例", "☑是 □否", "260001", "本系统采用移动互联技术，例如使用“合成综合办件”小程序。", ""},
		{"未来计划", "☑是 □否", "260001", "本系统计划采用移动互联技术，应用名称为合成综合办件。", ""},
		{"没有名称", "☑是 □否", "260001", "本系统使用微信小程序提供移动服务。", ""},
		{"报告章节无关", "☑是 □否", "260001", "R02-07 网络拓扑图\n小程序名称：合成综合办件。", ""},
		{"未采用不比对", "□是 ☑否", "260001", "小程序名称：合成综合办件。", ""},
		{"不同对象不比对", "☑是 □否", "260002", "小程序名称：合成综合办件。", ""},
	} {
		t.Run(sample.name, func(t *testing.T) {
			filing := mobileFixtureForm(t, sample.adoption, mobileFixtureCell("02 移动应用软件或小程序名称", "")+
				mobileFixtureCell("合成便民服务", "3"))
			reportDoc := batchCrossFixtureReport("report-mobile", "合成甲系统", sample.number,
				"R02-08 采用新技术和新应用", "", "", "")
			if sample.number != "260001" {
				reportDoc.Lines[3].Text = "定级对象名称：合成乙系统"
			}
			for index, part := range strings.Split(sample.body, "\n") {
				reportDoc.Lines = slices.Insert(reportDoc.Lines, 6+index,
					Line{Location: []string{"第 20 段", "第 21 段"}[index], Text: part})
			}
			docs := []Document{filing, reportDoc}
			plan := PlanAuditSubchecks(docs, Unit{})
			const key = "form_report_mobile_application"
			index := slices.IndexFunc(plan, func(item AuditSubcheck) bool { return item.Key == key })
			if sample.status == "" {
				if index >= 0 {
					t.Fatalf("当前材料不足以比对名称，实际 %+v", plan[index])
				}
				return
			}
			item := batchCrossFixtureCheck(t, plan, key, "合成甲系统")
			if item.Status != sample.status || len(item.Evidence) != 2 ||
				item.Evidence[0].Quote != "合成便民服务" || item.Evidence[0].WordAnchor.Column != 2 ||
				item.Evidence[1].WordAnchor.Paragraph != 20 {
				t.Fatalf("名称比对应保留双边原文格位与段落，实际 %+v", item)
			}
			if sample.status == "issue_found" {
				_, issues := InitialPreparedAuditReview(docs, plan)
				if !slices.ContainsFunc(issues, func(issue Issue) bool {
					return issue.CheckKey == key && issue.Kind == "cross_defect" && issue.Status == "confirmed"
				}) {
					t.Fatalf("明确差异未随双边原件发布：%+v", issues)
				}
			}
		})
	}
}

// mobileFixtureForm 用途 构造含表四物理布局的同对象合成备案表。
// 参数 t、adoption、cells 为测试环境、采用勾选和名称行的 Word 单元格。
// 返回值 生产入口解析后的备案表。
func mobileFixtureForm(t *testing.T, adoption, cells string) Document {
	t.Helper()
	var markup strings.Builder
	markup.WriteString(`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>`)
	markup.WriteString(mobileFixtureParagraph("表二（1/1）定级对象情况") + "<w:tbl>")
	writeObjectFieldRows(&markup, [][]string{{"定级对象名称", "合成甲系统"}, {"定级对象编号", "260001"}})
	markup.WriteString("</w:tbl>" + mobileFixtureParagraph("表四（1/1）新技术新应用场景信息表") + "<w:tbl>")
	writeObjectFieldRows(&markup, [][]string{{"01 是否采用移动互联技术", adoption}})
	markup.WriteString("<w:tr>" + cells + "</w:tr></w:tbl></w:body></w:document>")
	return parseSyntheticFilingDocx(t, markup.String())
}

// mobileFixtureCell 用途 生成普通或横跨多列的 Word 值格。
// 参数 text 与 span 为合成文字和可选的跨列数。
// 返回值 单个 Word 格 XML。
func mobileFixtureCell(text, span string) string {
	if span == "" {
		return "<w:tc>" + mobileFixtureParagraph(text) + "</w:tc>"
	}
	return "<w:tc><w:tcPr><w:gridSpan w:val=\"" + span + "\"/></w:tcPr>" +
		mobileFixtureParagraph(text) + "</w:tc>"
}

// mobileFixtureParagraph 用途 生成一个 Word 原件段落。
// 参数 text 为不含 XML 特殊字符的合成文本。
// 返回值 独立的 Word 段落 XML。
func mobileFixtureParagraph(text string) string {
	return "<w:p><w:r><w:t>" + text + "</w:t></w:r></w:p>"
}
