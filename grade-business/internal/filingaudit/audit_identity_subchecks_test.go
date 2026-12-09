package filingaudit

import (
	"slices"
	"strings"
	"testing"
)

// TestPlannedCreditMismatchStaysInSystemAndUnit 用途 复现正式发布阶段把表一 02
// 的名录不一致误报到定级时间的问题。
// 参数 t 为备案表、单位名录和通过或有真实冲突的日期结论的测试上下文。
// 返回值 无。
func TestPlannedCreditMismatchStaysInSystemAndUnit(t *testing.T) {
	for _, tc := range []struct {
		name, filledDate, wantDate string
	}{
		{name: "已核表内日期", filledDate: "2026年10月13日", wantDate: "pass"},
		{name: "真实日期差异", filledDate: "2026年10月14日", wantDate: "fail"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc := auditFixture(form, "合成备案表.docx", "02 统一社会信用代码：TEST-CREDIT-A",
				"表三定级对象定级情况", "定级时间：2026年10月13日", "填表日期："+tc.filledDate)
			plan := PlanAuditSubchecks([]Document{doc}, Unit{Code: "TEST-CREDIT-B"})
			credit := identityReceipt(t, plan, "filing_unit_credit_code", "issue_found")
			date := formDateSubcheck(doc)
			checks := []Result{
				{RuleID: "classification_date", Status: "pass", Message: "【已核对】两项日期已读取。", Evidence: date.Evidence},
				{RuleID: UnitInformationRuleID, Status: "pass", Message: "单位信息已读取。"},
			}
			ApplyProvenDateSubchecks(checks, plan, []Document{doc})
			ApplyProvenFieldSubchecks(checks, plan)
			issues := AuditIssues(checks, nil)
			if checks[0].Status != tc.wantDate || strings.Contains(checks[0].Message, "统一社会信用代码") ||
				slices.Contains(checks[0].Evidence, credit.Evidence[0]) {
				t.Fatalf("定级时间错误纳入了非日期证据或结论：%+v", checks[0])
			}
			if !slices.ContainsFunc(issues, func(issue Issue) bool {
				return issue.Field == credit.Key && issue.RuleID == UnitInformationRuleID &&
					issue.Status == "confirmed" && slices.Equal(issue.Evidence, credit.Evidence)
			}) || slices.ContainsFunc(issues, func(issue Issue) bool {
				return issue.Field == credit.Key && issue.RuleID != UnitInformationRuleID
			}) {
				t.Fatalf("信用代码缺陷应当仅发布到单位信息：%+v", issues)
			}
		})
	}
}

// TestIdentityCoverageKeepsKnownAndMissingFieldsSeparate 用途 验证同一规则的结论不能补齐未核到的字段。
// 参数 t 为包含物理表格位置以及真实空白单元格的合成 Word 测试上下文。
// 返回值 无。
func TestIdentityCoverageKeepsKnownAndMissingFieldsSeparate(t *testing.T) {
	doc := identityWordFixture(t, [][]string{
		{"01", "单位名称", "合成单位"},
		{"02", "统一社会信用代码", ""},
		{"05", "行政区划代码", "0576"},
		{"11", "隶属关系", "□01中央 ☑02省 □03地 □04县 □09其他"},
	}, "合成系统")
	checks := []Result{{RuleID: UnitInformationRuleID, Status: "pass",
		Evidence: []Evidence{doc.evidenceAt("第 4 段", "合成单位")}}}
	coverage := AuditCoverage([]Document{doc}, BatchResult{}, checks, true)
	AttachWordEvidenceAnchors([]Document{doc}, nil, coverage, nil)
	district := identityReceipt(t, coverage.Subchecks, "district_code", "checked")
	if len(district.Evidence) != 1 || district.Evidence[0].Quote != "0576" ||
		district.Evidence[0].WordAnchor.Table != 1 || district.Evidence[0].WordAnchor.Row != 3 ||
		district.Evidence[0].WordAnchor.Column != 3 {
		t.Fatalf("区划代码应保留表一实填原文及值格坐标：%+v", district)
	}
	credit := identityReceipt(t, coverage.Subchecks, "filing_unit_credit_code", "insufficient_evidence")
	if len(credit.Evidence) != 1 || credit.Evidence[0].Quote != "统一社会信用代码" ||
		credit.Evidence[0].WordAnchor.Table != 1 || credit.Evidence[0].WordAnchor.Row != 2 ||
		credit.Evidence[0].WordAnchor.Column != 2 {
		t.Fatalf("空信用代码格应定位到本行标签：%+v", credit)
	}
	identityReceipt(t, coverage.Subchecks, "filing_affiliation", "checked")
}

// TestIdentityFieldPlanChecksDirectoryAndCheckboxes 用途 验证独立名录差异与可确认的勾选缺陷。
// 参数 t 为合成备案表及可信测试名录的测试上下文。
// 返回值 无。
func TestIdentityFieldPlanChecksDirectoryAndCheckboxes(t *testing.T) {
	doc := identityWordFixture(t, [][]string{
		{"01", "单位名称", "材料合成单位"},
		{"02", "统一社会信用代码", "TEST-CREDIT"},
		{"11", "隶属关系", "□01中央", "□02省", "□03地", "□04县", "□09其他"},
	}, "合成系统")
	receipts := planIdentitySubchecks([]Document{doc}, Unit{Name: "名录合成单位", Code: "test-credit"})
	unitName := identityReceipt(t, receipts, "filing_unit_name", "issue_found")
	if len(unitName.Evidence) != 1 || unitName.Evidence[0].Quote != "材料合成单位" {
		t.Fatalf("名录差异应定位到表一单位名称值格：%+v", unitName)
	}
	identityReceipt(t, receipts, "filing_unit_credit_code", "checked")
	affiliation := identityReceipt(t, receipts, "filing_affiliation", "issue_found")
	if len(affiliation.Evidence) != 5 || affiliation.Evidence[0].Location == affiliation.Evidence[4].Location {
		t.Fatalf("零选项的判断应能复核五个实际方框：%+v", affiliation)
	}
}

// TestLegacyAffiliationReadsOptionParagraphs 用途 验证旧版备案表跨段勾选的核验与原文定位。
// 参数 t 为合成备案表与选项结果的测试上下文。
// 返回值 无。
func TestLegacyAffiliationReadsOptionParagraphs(t *testing.T) {
	for _, sample := range []struct {
		name, first, second, status string
	}{
		{"单选", "□1中央 □2省 √3地", "□4县 □9其他", "checked"},
		{"漏选", "□1中央 □2省 □3地", "□4县 □9其他", "issue_found"},
		{"多选", "□1中央 □2省 √3地", "✓4县 □9其他", "issue_found"},
		{"标记不清", "□1中央 □2省 √3地", "4县 □9其他", "insufficient_evidence"},
	} {
		t.Run(sample.name, func(t *testing.T) {
			doc := Document{Kind: form, AttachmentID: "synthetic-form", FileName: "合成备案表.doc",
				Lines: wordLines([]string{"表一 单位基本情况", "11 隶属关系", sample.first,
					sample.second, "12 单位类型", "√2政府机关 √4县"})}
			plan := PlanAuditSubchecks([]Document{doc}, Unit{})
			check := identityReceipt(t, plan, "filing_affiliation", sample.status)
			want := []Evidence{
				doc.evidenceAt("第 3 段", sample.first),
				doc.evidenceAt("第 4 段", sample.second),
			}
			if !slices.Equal(check.Evidence, want) {
				t.Fatalf("勾选核验应分别定位到选项原文：%+v", check.Evidence)
			}
		})
	}
}

// TestIdentityNameReceiptUsesBothActualCells 用途 验证名称对照只从实际的表二与结论表取证。
// 参数 t 为含同名、真实冲突和空结论格的测试上下文。
// 返回值 无。
func TestIdentityNameReceiptUsesBothActualCells(t *testing.T) {
	for _, scenario := range []struct{ reportName, want string }{
		{"合成系统", "checked"},
		{"不同系统", "issue_found"},
		{"", "insufficient_evidence"},
	} {
		formDoc := identityWordFixture(t, [][]string{{"01", "单位名称", "合成单位"}}, "合成系统")
		reportDoc, _, cell := reportConclusionNameFixture(t, scenario.reportName)
		reportDoc.Lines = append(reportDoc.Lines,
			Line{Location: "第 100 段", Text: "定级对象编号：260001"})
		docs := []Document{formDoc, reportDoc}
		receipts := planIdentitySubchecks(docs, Unit{})
		coverage := &Coverage{Subchecks: receipts}
		AttachWordEvidenceAnchors(docs, nil, coverage, nil)
		receipt := identityReceipt(t, receipts, "report_conclusion_object_name", scenario.want)
		if scenario.reportName == "" {
			if len(receipt.Evidence) != 2 || receipt.Evidence[0].AttachmentID != formDoc.AttachmentID ||
				receipt.Evidence[1].Quote != "定级对象名称" || receipt.Evidence[1].WordAnchor.Row != 1 {
				t.Fatalf("报告名称栏空白时保留表侧实填及报告标题格定位：%+v", receipt)
			}
			continue
		}
		if len(receipt.Evidence) != 2 || receipt.Evidence[0].AttachmentID != formDoc.AttachmentID ||
			receipt.Evidence[1].Location != cell.Location || receipt.Evidence[1].Quote != scenario.reportName ||
			receipt.Evidence[1].WordAnchor.Table != 2 || receipt.Evidence[1].WordAnchor.Row != 2 {
			t.Fatalf("名称核对应同时引用表格两侧实填值：%+v", receipt)
		}
	}
}

// TestIdentityNameReceiptCountsNonWordCounterparts 用途 防止删除非 Word 候选后错误配对一表一报。
// 参数 t 为同批有对应 PDF 报告和其他 Word 报告的合成测试上下文。
// 返回值 无。
func TestIdentityNameReceiptCountsNonWordCounterparts(t *testing.T) {
	formDoc := identityWordFixture(t, nil, "甲系统")
	other, _, _ := reportConclusionNameFixture(t, "乙系统")
	for _, pdf := range []Document{
		auditFixture(report, "甲报告.pdf", "定级对象编号：260001", "定级对象名称：甲系统"),
		{AttachmentID: "unreadable-report", FileName: "甲报告.pdf", Kind: report, UnreadableReason: "原件未读取"},
	} {
		coverage := AuditCoverage([]Document{formDoc, pdf, other}, BatchResult{}, nil, true)
		var formPending, reportPending bool
		for _, item := range coverage.Subchecks {
			if item.Key != "report_conclusion_object_name" {
				continue
			}
			if item.Status != "insufficient_evidence" {
				t.Fatalf("非 Word 报告参与材料范围后，不能用无身份关联的 Word 报告判定：%+v", item)
			}
			for _, ref := range item.Evidence {
				formPending = formPending || ref.AttachmentID == formDoc.AttachmentID
				reportPending = reportPending || ref.AttachmentID == other.AttachmentID
			}
		}
		if !formPending || !reportPending {
			t.Fatalf("备案表与未配对的报告应保留各自原件待核：%+v", coverage.Subchecks)
		}
	}
}

// TestIdentityNameReceiptKeepsExplicitPairWithOtherFormats 用途 验证混合格式中仍可按共用实填编号配对。
// 参数 t 为含唯一同编号 Word 报告和另一编号 PDF 报告的测试上下文。
// 返回值 无。
func TestIdentityNameReceiptKeepsExplicitPairWithOtherFormats(t *testing.T) {
	formDoc := identityWordFixture(t, nil, "甲系统")
	matched, _, _ := reportConclusionNameFixture(t, "实际冲突名称")
	matched.Lines = append(matched.Lines,
		Line{Text: "定级对象编号：260001", Location: "第 100 段"})
	other := auditFixture(report, "另一个报告.pdf", "定级对象编号：260002", "定级对象名称：乙系统")
	coverage := AuditCoverage([]Document{formDoc, other, matched}, BatchResult{}, nil, true)
	receipt := identityReceipt(t, coverage.Subchecks, "report_conclusion_object_name", "issue_found")
	if len(receipt.Evidence) != 2 || receipt.Evidence[1].AttachmentID != matched.AttachmentID ||
		receipt.Evidence[1].Quote != "实际冲突名称" {
		t.Fatalf("同编号的名称冲突应保留双方实填出处：%+v", receipt)
	}
}

// TestIdentityPlanKeepsOmittedIdentityFieldsPending 用途 验证识别到表二但完全缺少表一字段时仍出待核回执。
// 参数 t 为有真实表二结构且不含表一任何身份字段的合成测试上下文。
// 返回值 无。
func TestIdentityPlanKeepsOmittedIdentityFieldsPending(t *testing.T) {
	doc := identityWordFixture(t, nil, "甲系统")
	coverage := AuditCoverage([]Document{doc}, BatchResult{}, nil, true)
	for _, key := range []string{"filing_unit_name", "filing_unit_credit_code", "district_code", "filing_affiliation"} {
		receipt := identityReceipt(t, coverage.Subchecks, key, "insufficient_evidence")
		if len(receipt.Evidence) != 0 {
			t.Fatalf("表一 %s 整栏缺失时不能填入其他格原文：%+v", key, receipt)
		}
	}
}

// TestIdentityPlanKeepsSeparateFilingScopes 用途 验证不同归档成员不能相互补齐字段。
// 参数 t 为同一归档附件内两份合成备案表的测试上下文。
// 返回值 无。
func TestIdentityPlanKeepsSeparateFilingScopes(t *testing.T) {
	first := identityWordFixture(t, [][]string{{"05", "行政区划代码", "0576"}}, "甲系统")
	second := identityWordFixture(t, [][]string{{"05", "行政区划代码", ""}}, "乙系统")
	first.FileName, second.FileName = "材料.zip / 甲.docx", "材料.zip / 乙.docx"
	receipts := planIdentitySubchecks([]Document{first, second}, Unit{})
	var districts []AuditSubcheck
	for _, receipt := range receipts {
		if receipt.Key == "district_code" {
			districts = append(districts, receipt)
		}
	}
	if len(districts) != 2 || districts[0].Status != "checked" || districts[1].Status != "insufficient_evidence" ||
		districts[0].ScopeKey == "" || districts[0].ScopeKey == districts[1].ScopeKey {
		t.Fatalf("不同归档成员应分别保留通过与待核：%+v", districts)
	}
}

// TestIdentityPlanRequiresWordFieldOrTemplate 用途 验证通用材料不会被误认为可识别的备案模板。
// 参数 t 为合成非 Word、通用 Word 正文和带可信内联标签的旧 Word 的测试上下文。
// 返回值 无。
func TestIdentityPlanRequiresWordFieldOrTemplate(t *testing.T) {
	for _, doc := range []Document{
		auditFixture(form, "备案表.pdf", "统一社会信用代码：TEST-CREDIT"),
		auditFixture(form, "", "统一社会信用代码：TEST-CREDIT"),
		auditFixture(form, "材料.docx", "定级对象名称：合成系统", "定级时间：2026年10月22日"),
		auditFixture(report, "报告.docx", "定级对象名称：合成系统"),
	} {
		if receipts := planIdentitySubchecks([]Document{doc}, Unit{}); len(receipts) != 0 {
			t.Errorf("无专属模板或字段的材料 %q 不应产生单位字段回执：%+v", doc.FileName, receipts)
		}
	}
	legacy := auditFixture(form, "合成备案表.doc", "05 行政区划代码：0576")
	receipts := planIdentitySubchecks([]Document{legacy}, Unit{})
	identityReceipt(t, receipts, "district_code", "checked")
	identityReceipt(t, receipts, "filing_unit_credit_code", "insufficient_evidence")
}

// TestIdentityPlanKeepsActualBlankReportField 用途 验证报告结论表确有名称栏时即使为空也登记待核。
// 参数 t 为原件名称栏留空的合成 Word 测试上下文。
// 返回值 无。
func TestIdentityPlanKeepsActualBlankReportField(t *testing.T) {
	doc, header, _ := reportConclusionNameFixture(t, "")
	docs := []Document{doc}
	coverage := &Coverage{Subchecks: planIdentitySubchecks(docs, Unit{})}
	AttachWordEvidenceAnchors(docs, nil, coverage, nil)
	receipt := identityReceipt(t, coverage.Subchecks, "report_conclusion_object_name", "insufficient_evidence")
	if len(receipt.Evidence) != 1 || receipt.Evidence[0].Location != header.Location ||
		receipt.Evidence[0].Quote != "定级对象名称" || receipt.Evidence[0].WordAnchor.Table != 2 {
		t.Fatalf("待核应能跳到报告结论表的实际空栏：%+v", receipt)
	}
}

// TestIdentityPlanLocatesInlineTableField 用途 验证同一 Word 单元格内的可靠标签和值可单独核验。
// 参数 t 为区划代码同格填写的合成备案表测试上下文。
// 返回值 无。
func TestIdentityPlanLocatesInlineTableField(t *testing.T) {
	doc := identityWordFixture(t, [][]string{{"05 行政区划代码：331004"}}, "合成系统")
	receipts := planIdentitySubchecks([]Document{doc}, Unit{})
	district := identityReceipt(t, receipts, "district_code", "checked")
	if len(district.Evidence) != 1 || district.Evidence[0].Quote != "331004" {
		t.Fatalf("同格标签不能代替实填值引文：%+v", district)
	}
}

// identityWordFixture 用途 从真实 Word 解析入口构造含表一及表二的脱敏测试材料。
// 参数 t 为测试上下文，rows 为表一实际单元格，name 为表二 01 实填值。
// 返回值 保持原始段落与表格坐标的备案表。
func identityWordFixture(t *testing.T, rows [][]string, name string) Document {
	t.Helper()
	var markup strings.Builder
	markup.WriteString(`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">`)
	markup.WriteString(`<w:body><w:p><w:r><w:t>表一 单位基本情况</w:t></w:r></w:p><w:tbl>`)
	writeObjectFieldRows(&markup, rows)
	markup.WriteString(`</w:tbl><w:p><w:r><w:t>表二 定级对象情况</w:t></w:r></w:p><w:tbl>`)
	writeObjectFieldRows(&markup, [][]string{{"01", "定级对象名称", name}, {"02", "定级对象编号", "260001"}})
	markup.WriteString(`</w:tbl></w:body></w:document>`)
	return parseSyntheticFilingDocx(t, markup.String())
}

// identityReceipt 用途 按字段和状态验证可观察的原件回执。
// 参数 t 为测试上下文，checks 为公开回执，key 和 status 为预期的字段键和状态。
// 返回值 对应的回执，缺少或重复时中止测试。
func identityReceipt(t *testing.T, checks []AuditSubcheck, key, status string) AuditSubcheck {
	t.Helper()
	var found []AuditSubcheck
	for _, item := range checks {
		if item.Key == key {
			found = append(found, item)
		}
	}
	if len(found) != 1 {
		t.Fatalf("字段 %s 预期一条独立回执，实际：%+v", key, found)
	}
	if found[0].Status != status {
		t.Fatalf("字段 %s 状态 = %s，预期 %s：%+v", key, found[0].Status, status, found[0])
	}
	return found[0]
}

// TestBlankFormDatePlaceholderIsDefect 用途 验证表三日期栏只有“年 月 日”占位时直接判未填写。
func TestBlankFormDatePlaceholderIsDefect(t *testing.T) {
	doc := auditFixture(form, "合成备案表.doc", "系统名称：合成业务系统",
		"表三定级对象定级情况", "定级时间： 年 月 日", "填表日期： 年 月 日")
	check := formDateSubcheck(doc)
	if check.Status != "issue_found" || !strings.Contains(check.Message, "未填写") {
		t.Fatalf("空白日期占位应判缺项，实际 %+v", check)
	}
}
