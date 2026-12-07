package filingaudit

import (
	"archive/zip"
	"bytes"
	"fmt"
	"slices"
	"strings"
	"testing"
)

// TestFilingObjectFieldsReadWordCells 用途 核对五个分格的编号与两个独立的数量块。
// 参数 t 为使用合成 DOCX 的测试上下文。
// 返回值 无。
func TestFilingObjectFieldsReadWordCells(t *testing.T) {
	doc := objectFieldsFixture(t)
	fields := collect([]Document{doc})[form]
	for field, want := range map[string]string{"object": "26001", "current_count": "1", "total_count": "3"} {
		normalize := objectCountValue
		if field == "object" {
			normalize = objectNumberValue
		}
		actual, _ := valuesFor(fields[field], normalize)
		if !slices.Equal(actual, []string{want}) {
			t.Errorf("%s 应读取 %s，实际为 %v", field, want, actual)
		}
	}
	reported, _ := valuesFor(reportedLevelFields(doc)["object"], objectNumberValue)
	if !slices.Equal(reported, []string{"26001"}) {
		t.Errorf("用于报告比对的编号应和备案表读值一致：%v", reported)
	}
}

// TestFilingObjectReviewCorrectsPartialNumberAndCountClaims 用途 核对模型将首格当编号及混淆两项数量时的结果。
// 参数 t 为结构化原件及模型回包样例的测试上下文。
// 返回值 无。
func TestFilingObjectReviewCorrectsPartialNumberAndCountClaims(t *testing.T) {
	doc := objectFieldsFixture(t)
	sources, _ := prepareAISources(doc)
	index := make(map[string]preparedSource)
	var firstDigit aiCitation
	for _, source := range sources {
		index[source.Prompt.ID] = source
		if source.Prompt.Text == "2" {
			firstDigit = aiCitation{SourceID: source.Prompt.ID, Quote: "2"}
		}
	}
	if firstDigit.SourceID == "" {
		t.Fatal("未保留原件中的首位数字")
	}
	const falseNumber = "表二 02 定级对象编号为 2，仅一位，请核对本次备案登记依据。"
	const falseCount = "表一 15 累计总数与编号的顺序号不一致。"
	const falseMissing = "表一 14 未见各级数量，需补填。"
	item := aiItem{RuleID: "object_number", Status: "fail",
		Message:  strings.Join([]string{falseNumber, falseCount, falseMissing}, "\n"),
		Evidence: []aiCitation{firstDigit}}
	for _, structured := range []bool{false, true} {
		if structured {
			item.Findings = []aiFinding{{Kind: "defect", Field: "object_number",
				Text: falseNumber, Evidence: []aiCitation{firstDigit}}}
		}
		result := verifiedAIItem(item, index)
		if result.Status == "fail" || !strings.Contains(result.Message, "26001") ||
			!strings.Contains(result.Message, "顺序号为 001") ||
			!strings.Contains(result.Message, "表一 14") ||
			strings.Contains(result.Message, falseNumber) || strings.Contains(result.Message, falseCount) ||
			strings.Contains(result.Message, falseMissing) {
			t.Errorf("错误的模型结论应由原件校正：%+v", result)
		}
		if len(result.Evidence) < 3 || result.Evidence[0].Quote != "0" {
			t.Errorf("首个依据应定位到三位顺序号的首格：%+v", result.Evidence)
		}
	}
}

// TestFilingObjectSerialUsesActualSuffixCells 用途 按右侧实填格确认顺序号和原件锚点。
// 参数 t 为五格编号、合并填写和历史格式的测试上下文。
// 返回值 无。
func TestFilingObjectSerialUsesActualSuffixCells(t *testing.T) {
	doc := objectFieldsFixture(t)
	var locations []string
	for _, line := range doc.Lines {
		if line.FormRow != nil && line.FormRow.Table == 2 && line.FormRow.Cells[0].Text == "02" {
			for _, cell := range line.FormRow.Cells[4:] {
				locations = append(locations, cell.Location)
			}
		}
	}
	var actual evaluation
	evaluateFilingObjectFact(&actual, doc, filingObjectField)
	if len(locations) != 3 || len(actual.Evidence) != 3 || len(actual.Notes) != 1 {
		t.Fatalf("应引用实际的三个顺序号格：%v，实际为 %+v", locations, actual)
	}
	for i, ref := range actual.Evidence {
		if ref.Location != locations[i] || ref.Quote != string("001"[i]) {
			t.Errorf("第 %d 个顺序号格定位错误：%+v", i+1, ref)
		}
	}
	sources, _ := prepareAISources(doc)
	for _, ref := range actual.Evidence {
		if !slices.ContainsFunc(sources, func(source preparedSource) bool {
			return source.Prompt.RuleID == "object_number" && source.Ref == ref
		}) {
			t.Errorf("单件和材料核对的输入缺少实填格：%+v", ref)
		}
	}
	for _, scenario := range []struct {
		name  string
		cells []string
		proof string
		kind  string
	}{
		{"整格编号", []string{"26001"}, "001", "checked"},
		{"年份和顺序号分别合并", []string{"26", "001"}, "001", "checked"},
		{"全角实填", []string{"２", "６", "０", "０", "１"}, "001", "checked"},
		{"世纪前导零", []string{"00001"}, "00001", "checked"},
		{"旧版六格", []string{"2", "6", "0", "0", "0", "1"}, "260001", "defect"},
		{"空白格", []string{"2", "6", "0", "", "1"}, "三位", "pending"},
		{"错误年份", []string{"A", "6", "0", "0", "1"}, "五位数字", "defect"},
		{"顺序号为零", []string{"2", "6", "0", "0", "0"}, "001", "defect"},
	} {
		var result evaluation
		doc := objectFieldsFixture(t, scenario.cells...)
		evaluateFilingObjectFact(&result, doc, filingObjectField)
		messages := map[string][]string{"checked": result.Notes, "pending": result.Manual, "defect": result.Failed}
		if len(messages[scenario.kind]) != 1 || !strings.Contains(messages[scenario.kind][0], scenario.proof) ||
			strings.Contains(messages[scenario.kind][0], "备案登记依据") {
			t.Errorf("%s的核对结果错误：%+v", scenario.name, result)
		}
	}
}

// objectFieldsFixture 用途 模拟 Word 中的独立字段序号、纵向合并的表一和逐格填写的表二。
// 参数 t 为测试上下文，numberCells 为编号实填格，省略时生成 26001。
// 返回值 可用于本地规则和模型核验的同一份备案表。
func objectFieldsFixture(t *testing.T, numberCells ...string) Document {
	t.Helper()
	if len(numberCells) == 0 {
		numberCells = []string{"2", "6", "0", "0", "1"}
	}
	var markup strings.Builder
	markup.WriteString(`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>`)
	markup.WriteString(`<w:p><w:r><w:t>表一 单位基本情况</w:t></w:r></w:p><w:tbl>`)
	rows := [][]string{
		{"14", "本次备案的定级对象数量", "1 个", "第二级定级对象数", "1 个", "第三级定级对象数", "0 个"},
		{"", "", "", "第四级定级对象数", "0 个", "第五级定级对象数", "0 个"},
		{"15", "定级对象总数（含本次备案）", "3 个", "第一级定级对象数", "0 个", "第二级定级对象数", "2 个"},
		{"", "", "", "第三级定级对象数", "1 个", "第四级定级对象数", "0 个"},
		{"", "", "", "第五级定级对象数", "0 个"},
	}
	writeObjectFieldRows(&markup, rows)
	markup.WriteString(`</w:tbl><w:p><w:r><w:t>表二 定级对象情况</w:t></w:r></w:p><w:tbl>`)
	writeObjectFieldRows(&markup, [][]string{{"01", "定级对象名称", "合成系统"}, append([]string{"02", "定级对象编号"}, numberCells...)})
	markup.WriteString(`</w:tbl></w:body></w:document>`)
	return parseSyntheticFilingDocx(t, markup.String())
}

// parseSyntheticFilingDocx 用途 用正式解析入口读取不含业务数据的 Word 测试原件。
// 参数 t、markup 为测试上下文与合成的 Word XML。
// 返回值 包含原件坐标的备案表。
func parseSyntheticFilingDocx(t *testing.T, markup string) Document {
	t.Helper()
	var file bytes.Buffer
	docx := zip.NewWriter(&file)
	part, err := docx.Create("word/document.xml")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fmt.Fprint(part, markup); err != nil {
		t.Fatal(err)
	}
	if err := docx.Close(); err != nil {
		t.Fatal(err)
	}
	doc := Document{Kind: form, FileName: "合成备案表.docx", AttachmentID: "form-fixture"}
	doc.Lines, err = Parse(t.Context(), doc.FileName, bytes.NewReader(file.Bytes()), int64(file.Len()), nil)
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

// writeObjectFieldRows 用途 按给定顺序写入合成 Word 表格单元格。
// 参数 markup 为 Word 正文，rows 为按物理行列排列的测试文字。
// 返回值 无。
func writeObjectFieldRows(markup *strings.Builder, rows [][]string) {
	for _, row := range rows {
		markup.WriteString("<w:tr>")
		for _, text := range row {
			fmt.Fprintf(markup, "<w:tc><w:p><w:r><w:t>%s</w:t></w:r></w:p></w:tc>", text)
		}
		markup.WriteString("</w:tr>")
	}
}
