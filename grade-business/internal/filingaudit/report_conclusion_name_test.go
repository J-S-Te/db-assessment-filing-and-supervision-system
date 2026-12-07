package filingaudit

import (
	"slices"
	"strings"
	"testing"
	"time"
)

// TestReportConclusionObjectNameReadsCellBelowHeader 用途 核对结论表下方的实填值和模型可引用的位置。
// 参数 t 为包含其他同名表头和空白场景的合成报告测试上下文。
// 返回值 无。
func TestReportConclusionObjectNameReadsCellBelowHeader(t *testing.T) {
	for _, name := range []string{"合成系统", ""} {
		doc, _, cell := reportConclusionNameFixture(t, name)
		values, refs := valuesFor(collect([]Document{doc})[report]["system"], strings.TrimSpace)
		if name == "" {
			if len(values) != 0 {
				t.Errorf("空白名称格不能借用其他位置的值：%v", values)
			}
			continue
		}
		if !slices.Equal(values, []string{name}) || len(refs) != 1 || refs[0].Location != cell.Location || refs[0].Quote != name {
			t.Fatalf("应读取结论表下方的名称格，实际字段 %v，依据 %+v，目标段 %s", values, refs, cell.Location)
		}
		sources, _ := prepareAISources(doc)
		if !slices.ContainsFunc(sources, func(source preparedSource) bool {
			return source.Prompt.RuleID == SystemInformationRuleID && source.Ref == refs[0]
		}) {
			t.Error("单件和材料核对可引用的结构证据中缺少名称单元格")
		}
	}
}

// TestReportConclusionNameCorrectsModelFinding 用途 复核模型只读到栏名的批注，并保留真实差异。
// 参数 t 为同值、不同值和仅有报告时的模型回包测试上下文。
// 返回值 无。
func TestReportConclusionNameCorrectsModelFinding(t *testing.T) {
	for _, scenario := range []struct {
		reportName string
		withForm   bool
		structured bool
		want       string
	}{
		{"合成系统", true, false, "名称一致"},
		{"合成系统", true, true, "名称一致"},
		{"另一个系统", true, true, "名称不一致"},
		{"合成系统", false, true, "填报为“合成系统”"},
	} {
		doc, header, cell := reportConclusionNameFixture(t, scenario.reportName)
		doc.Lines = append(doc.Lines,
			Line{Location: "第 100 段", Text: "定级对象编号：26001"})
		source := aiSource(1, doc, header.Location)
		source.Prompt.Text = header.Text
		index := map[string]preparedSource{"R": source}
		refs := []aiCitation{{SourceID: "R", Quote: header.Text}}
		message := "定级报告G115仅见“定级对象名称”栏名，未见对象名称实填值"
		if scenario.withForm {
			formDoc := objectFieldsFixture(t)
			for _, line := range formDoc.Lines {
				if line.Text == "合成系统" {
					formSource := aiSource(2, formDoc, line.Location)
					formSource.Prompt.Text = line.Text
					index["F"] = formSource
					refs = append(refs, aiCitation{SourceID: "F", Quote: line.Text})
					break
				}
			}
			message += "，备案表表二01“合成系统”无法比对"
		}
		item := aiItem{RuleID: SystemInformationRuleID, Status: "fail", Message: message, Evidence: refs}
		if scenario.structured {
			item.Findings = []aiFinding{{Kind: "defect", Code: "R14", Field: "report_conclusion_object_name", Text: message, Evidence: refs}}
		}
		result := verifiedAIItem(item, index)
		conflict := scenario.reportName == "另一个系统"
		if (result.Status == "fail") != conflict || !strings.Contains(result.Message, scenario.want) ||
			strings.Contains(result.Message, "仅见") || !slices.ContainsFunc(result.Evidence, func(ref Evidence) bool {
			return ref.Location == cell.Location && ref.Quote == scenario.reportName
		}) || slices.ContainsFunc(result.Evidence, func(ref Evidence) bool {
			return ref.AttachmentID == doc.AttachmentID && ref.Location == header.Location
		}) {
			t.Errorf("报告名称 %q 的结论或原件定位有误：%+v", scenario.reportName, result)
		}
		if conflict && !slices.ContainsFunc(result.findings, func(finding reviewFinding) bool {
			return finding.Kind == "cross_defect" && finding.Code == "R14" && len(finding.Evidence) == 2
		}) {
			t.Errorf("不同名称应保留双边原件证据：%+v", result.findings)
		}
	}
}

// TestReportConclusionNameAtFinalizationPreservesOtherFindings 用途 验证系统名称取证与单位缺陷分开发布。
// 参数 t 为重放前序误读和已证实单位缺陷的测试上下文。
// 返回值 无。
func TestReportConclusionNameAtFinalizationPreservesOtherFindings(t *testing.T) {
	doc, header, cell := reportConclusionNameFixture(t, "合成系统")
	formDoc := objectFieldsFixture(t)
	const unitIssue = "单位名称与本地单位名录不一致"
	const nameIssue = "【待核实】定级报告 G115 仅见定级对象名称表头，表二 01 无法比对。"
	unitLine := Line{Location: "第 100 段", Text: "单位名称：合成单位"}
	formDoc.Lines = append(formDoc.Lines, unitLine)
	unitRef := formDoc.evidenceAt(unitLine.Location, unitLine.Text)
	headerRef := doc.evidenceAt(header.Location, header.Text)
	results := []Result{
		{RuleID: SystemInformationRuleID, Status: "manual", Message: nameIssue, Evidence: []Evidence{headerRef}},
		{RuleID: UnitInformationRuleID, Status: "fail", Message: unitIssue, Evidence: []Evidence{unitRef},
			findings: []reviewFinding{{Kind: "defect", Text: unitIssue, Source: "local_rules", Evidence: []Evidence{unitRef}}}},
	}
	_, sources := summarySources([]reviewedDocument{{doc: doc, checks: results}, {doc: formDoc}})
	finalizeFilingResults(results, sources)
	issues := AuditIssues(results, nil)
	if len(issues) != 1 || issues[0].RuleID != UnitInformationRuleID ||
		issues[0].Message != unitIssue || issues[0].Status != "confirmed" ||
		!strings.Contains(results[0].Message, "名称一致") || len(results[0].Evidence) == 0 ||
		results[0].Evidence[0].Location != cell.Location || results[0].Evidence[0].Quote != "合成系统" {
		t.Errorf("发布的名称取证与剩余问题有误：%+v，问题：%+v", results[0], issues)
	}
}

// TestSystemInformationRequiresReadableConclusionName 用途 防止报告正文名称代替空白的结论表名称格。
// 参数 t 为有正文名称但结论表未填写的报告测试上下文。
// 返回值 无。
func TestSystemInformationRequiresReadableConclusionName(t *testing.T) {
	doc, header, _ := reportConclusionNameFixture(t, "")
	doc.Lines = append(doc.Lines, Line{Location: "第 64 段", Text: "定级对象名称：合成系统"})
	docs := []Document{auditFixture(form, "备案表.docx", "系统名称：合成系统"), doc}
	result := filingRuleResult(t, Evaluate(docs, Unit{}, time.Time{}), SystemInformationRuleID)
	if result.Status != "manual" || !slices.ContainsFunc(result.Evidence, func(ref Evidence) bool {
		return ref.AttachmentID == doc.AttachmentID && ref.Location == header.Location
	}) {
		t.Fatalf("空白结论表名称应在系统信息保留位置待核：%+v", result)
	}
}

// reportConclusionNameFixture 用途 构造带其他同名表头与目标结论表的 Word 报告。
// 参数 t 为 Word 测试上下文，name 为仅写在结论表下方的实填值。
// 返回值 定级报告及原件的结论表标题格和名称格。
func reportConclusionNameFixture(t *testing.T, name string) (Document, Line, Line) {
	t.Helper()
	var markup strings.Builder
	markup.WriteString(`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>`)
	markup.WriteString(`<w:p><w:r><w:t>（二）系统服务安全保护等级的确定</w:t></w:r></w:p><w:tbl>`)
	columns := []string{"定级对象名称", "安全保护等级", "业务信息安全保护等级", "系统服务安全保护等级"}
	writeObjectFieldRows(&markup, [][]string{columns, {"旁表对象", "第三级", "第三级", "第三级"}})
	markup.WriteString(`</w:tbl><w:p><w:r><w:t>（三） 安全保护等级的确定</w:t></w:r></w:p><w:tbl>`)
	writeObjectFieldRows(&markup, [][]string{columns, {name, "第二级", "第二级", "第二级"}})
	markup.WriteString(`</w:tbl></w:body></w:document>`)
	doc := parseSyntheticFilingDocx(t, markup.String())
	doc.Kind, doc.FileName, doc.AttachmentID = report, "合成定级报告.docx", "report-fixture"
	var header, cell Line
	for _, line := range doc.Lines {
		if pos := line.Structure; pos != nil && pos.Table == 2 && pos.Column == 1 {
			if pos.Row == 1 {
				header = line
			} else if pos.Row == 2 {
				cell = line
			}
		}
	}
	if header.Location == "" || (name != "" && cell.Location == "") {
		t.Fatal("解析后的合成报告缺少目标表格位置")
	}
	return doc, header, cell
}

// TestMixedTitleSummaryRequiresPairedObject 用途 防止摘要同时提到标题、正文和结论表时绕过对象归属校验。
// 参数 t 提供可定位的两份合成 Word 原件。
// 返回值 无。
func TestMixedTitleSummaryRequiresPairedObject(t *testing.T) {
	formDoc := objectFieldsFixture(t)
	reportDoc, _, reportName := reportConclusionNameFixture(t, "另一地合成系统")
	var formName Line
	for _, line := range formDoc.Lines {
		if line.Text == "合成系统" {
			formName = line
			break
		}
	}
	if formName.Location == "" {
		t.Fatal("合成备案表缺少实填名称")
	}
	formSource := filingReferenceSource(formDoc, filingSourceReference{SystemInformationRuleID,
		filingLineEvidence(formDoc, formName, formName.Text)})
	reportSource := filingReferenceSource(reportDoc, filingSourceReference{SystemInformationRuleID,
		filingLineEvidence(reportDoc, reportName, reportName.Text)})
	index := map[string]preparedSource{"form1": formSource, "report1": reportSource}
	result := verifiedAIItem(aiItem{RuleID: SystemInformationRuleID, Status: "fail",
		Message:  "【前后不一致】定级报告标题、正文及结论表均为“另一地合成系统”，备案表表二 01 为“合成系统”，两处不一致。",
		Evidence: []aiCitation{{SourceID: "form1", Quote: formName.Text}}}, index)
	if result.Status != "manual" || !strings.Contains(result.Message, "对象归属待核") ||
		len(result.Evidence) != 2 {
		t.Fatalf("对象名称的物理差异应回到归属核验，并保留原件双方：%+v", result)
	}
}

// TestMixedIndependentTitleIssueIsNotReplaced 用途 保留报告标题与结论表本身存在差异的独立意见。
// 参数 t 提供包含跨材料附带说明的合成摘要。
// 返回值 无。
func TestMixedIndependentTitleIssueIsNotReplaced(t *testing.T) {
	const reported = "定级报告标题是甲系统，正文与R14结论表是乙系统，备案表表二01是丙系统。"
	if claimsReportConclusionName(reported) {
		t.Fatal("单条混合摘要不能整体改写为跨材料对象待核")
	}
}
