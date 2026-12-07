package filingaudit

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

// claimCitationIndex 用途 为若干份合成原件的每个非空段落生成可逐字引用的来源，编号互不冲突。
// 参数 prefixes 为各原件的来源编号前缀，docs 为对应的原件。
// 返回值 来源编号到出处的索引。
func claimCitationIndex(prefixes []string, docs ...Document) map[string]preparedSource {
	index := make(map[string]preparedSource)
	for position, doc := range docs {
		for number, line := range doc.Lines {
			text := strings.Join(strings.Fields(maskPersonalData(line.Text)), " ")
			if text == "" {
				continue
			}
			source := aiSource(0, doc, line.Location)
			source.Prompt.ID, source.Prompt.Text = fmt.Sprintf("%s%d", prefixes[position], number+1), text
			index[source.Prompt.ID] = source
		}
	}
	return index
}

// claimCitation 用途 取出某份原件中第一次出现指定文字的段落引用。
// 参数 t 为测试环境，index 为来源索引，doc 为原件，text 为段落原文。
// 返回值 模型应填写的来源编号及对应的已核验证据。
func claimCitation(t *testing.T, index map[string]preparedSource, doc Document, text string) (string, Evidence) {
	t.Helper()
	for _, line := range doc.Lines {
		if fieldText(line.Text) != text {
			continue
		}
		for id, source := range index {
			if source.Prompt.Category == doc.Kind && source.Ref.Location == line.Location {
				return id, Evidence{AttachmentID: source.Ref.AttachmentID, FileName: source.Ref.FileName,
					Location: line.Location, Quote: source.Prompt.Text}
			}
		}
	}
	t.Fatalf("原件中没有段落 %q", text)
	return "", Evidence{}
}

// subsystemReportFixture 用途 生成含子系统表的合成定级报告。
// 参数 t 为测试环境。
// 返回值 经正式 Word 解析、保留表格坐标的报告原件。
func subsystemReportFixture(t *testing.T) Document {
	t.Helper()
	var markup strings.Builder
	markup.WriteString(`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>`)
	markup.WriteString(`<w:p><w:r><w:t>该定级对象包括以下子系统：</w:t></w:r></w:p><w:tbl>`)
	writeObjectFieldRows(&markup, [][]string{
		{"序号", "子系统名称", "业务功能描述"},
		{"", "问卷管理模块", "合成功能描述。"},
		{"", "样本维护", "合成功能。"},
	})
	markup.WriteString(`</w:tbl></w:body></w:document>`)
	doc := parseSyntheticFilingDocx(t, markup.String())
	doc.Kind, doc.FileName, doc.AttachmentID = report, "合成定级报告.docx", "report-fixture"
	return doc
}

// TestSubsystemTableClaimUsesActualRows 用途 验证模型称子系统表只有表头时，按报告实际数据行改为已核对事实。
// 参数 t 为含两个子系统数据行的合成报告。
// 返回值 无。
func TestSubsystemTableClaimUsesActualRows(t *testing.T) {
	report := subsystemReportFixture(t)
	index := claimCitationIndex([]string{"R"}, report)
	id, header := claimCitation(t, index, report, "子系统名称")
	if rows := reportSubsystemRows(report); len(rows) != 2 || rows[0].text != "问卷管理模块" {
		t.Fatalf("应从表头正下方读出两个子系统：%+v", rows)
	}
	verified, ok := verifiedFinding("business_description", aiFinding{Kind: "defect", Field: "sub_system_table",
		Text: "定级报告子系统表只有表头，未列出任何子系统。", Evidence: []aiCitation{{SourceID: id, Quote: header.Quote}}},
		index)
	if !ok || verified.Kind != "checked" || verified.Source != "local_rules" ||
		!strings.Contains(verified.Text, "2 个子系统") || len(verified.Evidence) != 1 ||
		verified.Evidence[0].Quote != "问卷管理模块" {
		t.Fatalf("子系统表实有数据行时不能发布确认缺陷：%+v", verified)
	}
	untouched, ok := verifiedFinding("business_description", aiFinding{Kind: "defect", Field: "sub_system_table",
		Text: "正文写明三个子系统，与表中两行不一致。", Evidence: []aiCitation{{SourceID: id, Quote: header.Quote}}},
		index)
	if !ok || untouched.Kind != "defect" {
		t.Fatalf("与表头是否为空无关的缺陷不应被改写：%+v", untouched)
	}
}

// TestSingleSidedCrossFindingStaysPending 用途 验证同时提到备案表和定级报告的缺陷只有单侧引文时降为待核。
// 参数 t 为一表一报且都已送审的合成材料。
// 返回值 无。
func TestSingleSidedCrossFindingStaysPending(t *testing.T) {
	form := legacyTextFilingFixture(legacyTextParagraphs())
	report := auditFixture(report, "定级报告.docx", "系统名称：合成系统", "（五）安全责任",
		"日常网络安全工作由数据管理部负责落实。")
	for index := range report.Lines {
		report.Lines[index].Location = fmt.Sprintf("第 %d 段", index+1)
	}
	index := claimCitationIndex([]string{"F", "R"}, form, report)
	formID, formRef := claimCitation(t, index, form, "数据管理部")
	reportID, reportRef := claimCitation(t, index, report, "日常网络安全工作由数据管理部负责落实。")
	const claim = "备案表网络安全责任部门为数据管理部，定级报告安全责任未明确该部门职责，责任主体对照不足。"
	verified, ok := verifiedFinding("responsible_entity", aiFinding{Kind: "defect", Field: "responsibility",
		Text: claim, Evidence: []aiCitation{{SourceID: formID, Quote: formRef.Quote}}}, index)
	if !ok || verified.Kind != "pending" || verified.Source != "local_rules" {
		t.Fatalf("只有备案表引文的跨材料缺陷应降为待核：%+v", verified)
	}
	both, ok := verifiedFinding("responsible_entity", aiFinding{Kind: "defect", Field: "responsibility",
		Text: claim, Evidence: []aiCitation{{SourceID: formID, Quote: formRef.Quote},
			{SourceID: reportID, Quote: reportRef.Quote}}}, index)
	if !ok || both.Kind != "defect" {
		t.Fatalf("引用双方原文的缺陷不应被降级：%+v", both)
	}
	if _, downgraded := pendingSingleSidedCrossFinding(reviewFinding{Kind: "defect",
		Text: "备案表表二 02 定级对象编号与表三对象不对应。", Evidence: []Evidence{formRef}}, index); downgraded {
		t.Fatal("只针对备案表的缺陷不受跨材料单侧规则影响")
	}
	result := verifiedAIItem(aiItem{RuleID: "responsible_entity", Status: "fail", Message: claim,
		Evidence: []aiCitation{{SourceID: formID, Quote: formRef.Quote}}}, index)
	if result.Status != "manual" || !strings.Contains(result.Message, "【待核实】") ||
		!strings.Contains(result.Message, "只来自其中一份原件") {
		t.Fatalf("规则结论只有单侧引文时应降为待核并说明原因：%+v", result)
	}
	rule := verifiedAIItem(aiItem{RuleID: "responsible_entity", Status: "fail", Message: claim,
		Evidence: []aiCitation{{SourceID: formID, Quote: formRef.Quote}, {SourceID: reportID, Quote: reportRef.Quote}}},
		index)
	if rule.Status != "fail" {
		t.Fatalf("引用双方原文的规则结论应保留：%+v", rule)
	}
}

// TestSingleSidedCrossFindingNeedsBothMaterialsSent 用途 验证只送审一份材料时不按跨材料单侧规则降级。
// 参数 t 为只送审备案表的合成材料。
// 返回值 无。
func TestSingleSidedCrossFindingNeedsBothMaterialsSent(t *testing.T) {
	form := legacyTextFilingFixture(legacyTextParagraphs())
	index := claimCitationIndex([]string{"F"}, form)
	formID, formRef := claimCitation(t, index, form, "数据管理部")
	verified, ok := verifiedFinding("responsible_entity", aiFinding{Kind: "defect", Field: "responsibility",
		Text:     "备案表安全责任部门已填写，定级报告未送审，待补充报告后核对。",
		Evidence: []aiCitation{{SourceID: formID, Quote: formRef.Quote}}}, index)
	if !ok || verified.Source == "local_rules" && verified.Kind == "pending" {
		t.Fatalf("另一份材料未送审时不适用单侧规则：%+v", verified)
	}
}

// TestPersonalInfoSelectionCorrectsModel 用途 验证模型称表六 06 未勾选个人信息时，按实际勾选改为已核对。
// 参数 t 为旧版 DOC 文字层布局的合成备案表。
// 返回值 无。
func TestPersonalInfoSelectionCorrectsModel(t *testing.T) {
	form := legacyTextFilingFixture(legacyTextParagraphs())
	index := claimCitationIndex([]string{"F"}, form)
	id, ref := claimCitation(t, index, form, "个人信息涉及情况")
	verified, ok := verifiedFinding("carried_data", aiFinding{Kind: "defect", Field: "",
		Text:     "表六06个人信息涉及情况未见勾选，请核对。",
		Evidence: []aiCitation{{SourceID: id, Quote: ref.Quote}}}, index)
	if !ok || verified.Kind != "checked" || verified.Field != filingPersonalInfoField ||
		!strings.Contains(verified.Text, "√3涉及一般个人信息") || len(verified.Evidence) != 1 ||
		!strings.Contains(verified.Evidence[0].Quote, "√3涉及一般个人信息") {
		t.Fatalf("表六 06 实际已勾选时不能发布确认缺陷：%+v", verified)
	}
}

// TestMergeReviewFindingsFoldsSamePendingText 用途 验证同一范围内文字相同的待核事项合并为一条，引文取并集。
// 参数 t 为无。
// 返回值 无。
func TestMergeReviewFindingsFoldsSamePendingText(t *testing.T) {
	first := reviewFinding{Kind: "pending", Field: "data_inventory", Text: "表六 01 是否同一最小分类单元待核。",
		Evidence: []Evidence{{Location: "第 537 段", Quote: "数据名称"}}}
	second := reviewFinding{Kind: "pending", Field: "data_inventory", Text: "表六 01 是否同一最小分类单元待核。",
		Evidence: []Evidence{{Location: "第 538 段", Quote: "合成业务数据"}}}
	merged := mergeReviewFindings([]reviewFinding{first}, []reviewFinding{second})
	if len(merged) != 1 || len(merged[0].Evidence) != 2 {
		t.Fatalf("文字相同的待核事项应合并并保留两处引文：%+v", merged)
	}
	other := second
	other.Text = "表六 06 个人信息类别待核。"
	if merged = mergeReviewFindings([]reviewFinding{first}, []reviewFinding{other}); len(merged) != 2 {
		t.Fatalf("文字不同的待核事项应各自保留：%+v", merged)
	}
	scope := second
	scope.AuditScope = "另一分段"
	if merged = mergeReviewFindings([]reviewFinding{first}, []reviewFinding{scope}); len(merged) != 2 {
		t.Fatalf("不同原件范围的待核事项应各自保留：%+v", merged)
	}
	defect := reviewFinding{Kind: "defect", Field: "data_inventory", Text: first.Text, Evidence: second.Evidence}
	if merged = mergeReviewFindings([]reviewFinding{reviewFinding{Kind: "defect", Field: "data_inventory",
		Text: first.Text, Evidence: first.Evidence}}, []reviewFinding{defect}); len(merged) != 2 {
		t.Fatalf("引文不同的缺陷不能按文字合并：%+v", merged)
	}
}

// TestModelCitationQuoteToleratesFormatting 用途 验证引文只在空白、全半角和勾选符号写法不同时仍能定位，
// 且登记的是原文片段；内容或勾选状态不同、引文过短时不算找到。
// 参数 t 为无。
// 返回值 无。
func TestModelCitationQuoteToleratesFormatting(t *testing.T) {
	for _, test := range []struct {
		name, text, quote, want string
	}{
		{"完全一致", "定级时间 2026年 9月 4日", "定级时间 2026年 9月 4日", "定级时间 2026年 9月 4日"},
		{"去掉排版空白", "定级时间 2026年 9月 4日", "定级时间2026年9月4日", "定级时间 2026年 9月 4日"},
		{"全半角括号", "统计数据中心张样（身份证号码：000000000000000000）为直接负责的主管人员",
			"统计数据中心张样(身份证号码:000000000000000000)为直接负责的主管人员",
			"统计数据中心张样（身份证号码：000000000000000000）为直接负责的主管人员"},
		{"勾选符号写法", "√第二级  □第三级", "☑第二级 □第三级", "√第二级  □第三级"},
		{"勾选状态不同", "√第二级  □第三级", "☑第三级", ""},
		{"内容不同", "√第二级  □第三级", "√第二级 □第四级", ""},
		{"过短不宽松匹配", "√第二级  □第三级", "√第二级", "√第二级"},
		{"过短且写法不同", "定级对象编号 2 6 0 0 1", "26001", ""},
		{"原件没有", "定级时间 2026年 9月 4日", "填表日期 2026年 9月 4日", ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			source := preparedSource{Prompt: promptSource{Text: test.text}}
			got, located := modelCitationQuote(aiCitation{Quote: test.quote}, source)
			if test.want == "" {
				if located {
					t.Fatalf("不应在原文中找到 %q，实际 %q", test.quote, got)
				}
				return
			}
			if !located || got != test.want || !strings.Contains(test.text, got) {
				t.Fatalf("应找回原文片段 %q，实际 %q（找到 %v）", test.want, got, located)
			}
		})
	}
	result := verifyBaseAIItem(aiItem{RuleID: "classification_date", Status: "pass", Message: "表内日期一致。",
		Evidence: []aiCitation{{SourceID: "S1", Quote: "定级时间2026年9月4日"}}},
		map[string]preparedSource{"S1": {Prompt: promptSource{ID: "S1", Text: "定级时间 2026年 9月 4日"}}})
	if result.Status != "pass" || len(result.Evidence) != 1 || result.Evidence[0].Quote != "定级时间 2026年 9月 4日" {
		t.Fatalf("写法略有差异的引文应按原文片段登记证据：%+v", result)
	}
	if !slices.ContainsFunc(catalog, func(rule Rule) bool { return rule.ID == "classification_date" }) {
		t.Fatal("合成规则编号应存在")
	}
}
