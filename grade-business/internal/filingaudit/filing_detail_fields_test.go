package filingaudit

import (
	"slices"
	"strings"
	"testing"
)

// TestFilingDetailFieldsKeepMarkedAndFilledValues 用途 验证物理栏位内容及模型漏填误报校正。
// 参数 t 为使用真实 Word 格式和离线模型输出的测试上下文。
// 返回值 无。
func TestFilingDetailFieldsKeepMarkedAndFilledValues(t *testing.T) {
	var markup strings.Builder
	markup.WriteString(`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>`)
	markup.WriteString(`<w:p><w:r><w:t>表二 定级对象情况</w:t></w:r></w:p><w:tbl>`)
	writeObjectFieldRows(&markup, [][]string{
		{"05 网络服务情况", "服 务 范围", "□10全国 □20全省 ☑30地（市、区）内 □99其他"},
		{"", "服务对象", "☑1单位内部人员 □2社会公众人员 □3两者均包括 □9其他"},
		{"07 网络互联情况", "□1与其他行业系统连接 ☑3与本单位其他系统连接（合成系统）"},
	})
	markup.WriteString(`</w:tbl><w:p><w:r><w:t>表六（1/1）数据摸底调查表</w:t></w:r></w:p><w:tbl>`)
	writeObjectFieldRows(&markup, [][]string{
		{"04数据安全责任部门", "合成信息中心", "05数据安全负责人", "合成负责人"},
		{"10单位间数据流转情况", "数据来源单位1____本单位内部部门：合成来源机构___ 数据来源单位2 ____"},
		{"", "数据流出单位1__合成接收机构（本单位内部）__ 数据流出单位2___（可根据实际情况添加）"},
		{"11与其他数据处理者的交互情况", "□1对外提供给___ □2委托___处理 □3与___共同处理 ☑4无交互"},
	})
	markup.WriteString(`</w:tbl></w:body></w:document>`)
	xml := strings.ReplaceAll(markup.String(), "☑", `</w:t><w:sym w:font="Wingdings 2" w:char="F052"/><w:t>`)
	doc := parseSyntheticFilingDocx(t, xml)
	facts := filingDetailFacts(doc)
	for field, want := range map[string][]string{
		filingInterconnectionField:     {"☑3与本单位其他系统连接（合成系统）"},
		filingInternalFlowField:        {"数据来源单位 本单位内部部门：合成来源机构", "数据流出单位 合成接收机构（本单位内部）"},
		filingExternalInteractionField: {"☑4无交互"},
		filingDataDepartmentField:      {"合成信息中心"}, filingDataOfficerField: {"合成负责人"},
	} {
		actual, _ := valuesFor(facts[field], strings.TrimSpace)
		if !slices.Equal(actual, want) {
			t.Errorf("%s 应仅保留原件实填：%v", field, actual)
		}
	}

	sources, _ := prepareAISources(doc)
	index := make(map[string]preparedSource)
	citations := make(map[string]aiCitation)
	for _, source := range sources {
		index[source.Prompt.ID] = source
		citations[source.Prompt.Text] = aiCitation{SourceID: source.Prompt.ID, Quote: source.Prompt.Text}
	}
	formRef := citations["服 务 范围"]
	business := aiItem{RuleID: "business_description", Status: "manual",
		Message:  "备案表表二服务范围、服务对象仅见栏名，未见实填值及选中标记。",
		Evidence: []aiCitation{formRef}}
	got := verifiedAIItem(business, index)
	if !strings.Contains(got.Message, "地理服务范围已填写") ||
		!strings.Contains(got.Message, "服务对象已填写") || strings.Contains(got.Message, "未见实填") {
		t.Fatalf("应从两个实际选项格分别确认填写状态：%+v", got)
	}
	for _, selected := range []string{"☑30地（市、区）内", "☑1单位内部人员"} {
		if !slices.ContainsFunc(got.Evidence, func(ref Evidence) bool { return strings.Contains(ref.Quote, selected) }) {
			t.Errorf("缺少实际选项格的引用 %s：%+v", selected, got.Evidence)
		}
	}

	reportDoc := Document{Kind: report, AttachmentID: "report-fixture", FileName: "合成定级报告.docx",
		Lines: wordLines([]string{"现有明确记载的报告定级责任单位"})}
	source := aiSource(99, reportDoc, reportDoc.Lines[0].Location)
	source.Prompt.Text, source.Ref.Quote = reportDoc.Lines[0].Text, reportDoc.Lines[0].Text
	index[source.Prompt.ID] = source
	reportRef := aiCitation{SourceID: source.Prompt.ID, Quote: source.Ref.Quote}
	const responsibility = "定级报告未找到数据管理责任单位或部门。"
	data := aiItem{RuleID: "carried_data", Status: "fail", Evidence: []aiCitation{reportRef},
		Message:  responsibility + "\n待核实：表六第10项单位间数据流转、第11项与其他数据处理者交互栏未见填报。",
		Findings: []aiFinding{{Kind: "defect", Field: "data_responsibility", Text: responsibility, Evidence: []aiCitation{reportRef}}}}
	got = verifiedAIItem(data, index)
	for _, expect := range []string{"合成信息中心", "合成负责人", "合成来源机构", "合成接收机构", "☑4无交互"} {
		if got.Status == "fail" || !strings.Contains(got.Message, expect) || strings.Contains(got.Message, responsibility) {
			t.Errorf("应使用同份备案表实填 %q，实际为 %+v", expect, got)
		}
	}
}
