package filingaudit

import (
	"encoding/json"
	"slices"
	"testing"
)

// TestOccurrenceUsesPhysicalFact 用途 校验事实归并与独立格位、对象和值。
// 参数 t 为测试上下文。
// 返回值 无。
func TestOccurrenceUsesPhysicalFact(t *testing.T) {
	left := Evidence{AttachmentID: "form", ScopeID: "A", Location: "续表", Quote: "实填值",
		WordAnchor: WordEvidenceAnchor{Paragraph: 13, Table: 2, Row: 2, Column: 3}}
	right := Evidence{AttachmentID: "report", ScopeID: "A", Location: "第 27 段", Quote: "对照值"}
	issue := Issue{RuleID: "business_description", CheckKey: "subsystems", Subject: "甲",
		Status: "confirmed", Kind: "defect", Source: "ai", Actual: "Ａ 1",
		Expected: "B1", Message: "原件结论", Evidence: []Evidence{left, right}}
	duplicate := issue
	duplicate.Actual, duplicate.Message = "a1", "不同措辞"
	otherQuote := left
	otherQuote.Quote = "原件中的实填值"
	duplicate.Evidence = []Evidence{right, otherQuote}
	same := ConsolidateAuditIssues([]Issue{IdentifyIssue(issue), IdentifyIssue(duplicate)}, nil)
	if len(same) != 1 || len(same[0].Evidence) != 3 {
		t.Fatalf("同一事实未合并或引文丢失: %+v", same)
	}

	otherRow, otherObject, otherValue, otherCheckpoint := issue, issue, issue, issue
	otherRow.Evidence = slices.Clone(issue.Evidence)
	otherRow.Evidence[0].WordAnchor.Row = 3
	otherObject.Subject = "乙"
	otherValue.Actual = "A2"
	otherCheckpoint.CheckKey = "data_call"
	independent := []Issue{issue, otherRow, otherObject, otherValue, otherCheckpoint}
	for i := range independent {
		independent[i] = IdentifyIssue(independent[i])
	}
	if got := ConsolidateAuditIssues(independent, nil); len(got) != len(independent) {
		t.Fatalf("独立问题被合并: %+v", got)
	}
	if got := refineTerminalIssues(independent); len(got) != len(independent) {
		t.Fatalf("终审吞并独立问题: %+v", got)
	}
}

// TestSemanticFilingCitationRejectsAdjacentCell 用途 防止同表邻格的有效引文冒充当前字段。
// 参数 t 为测试上下文。
// 返回值 无。
func TestSemanticFilingCitationRejectsAdjacentCell(t *testing.T) {
	lines := []Line{
		{Location: "第 1 段", Text: "07网络互联情况"},
		{Location: "第 2 段", Text: "独立系统"},
		{Location: "第 3 段", Text: "08系统属性"},
		{Location: "第 4 段", Text: "独立系统"},
	}
	for i := range lines {
		lines[i].Structure = &wordLocation{Table: 1, Row: 1, Column: i + 1}
	}
	row := &filingFormRow{Table: 2}
	for i, line := range lines {
		row.Cells = append(row.Cells, filingFormCell{Line: i, End: i + 1, Text: line.Text, Location: line.Location})
	}
	lines[0].FormRow = row
	doc := Document{AttachmentID: "form", Kind: form, Lines: lines}
	spec := checkpointRegistration{RuleID: "business_description", CheckpointID: "filing_interconnection_consistency"}
	sources := make(map[string]preparedSource)
	for _, line := range lines {
		sources[line.Location] = preparedSource{Prompt: promptSource{ID: line.Location, Category: form,
			Text: line.Text, RuleID: spec.RuleID, Structure: line.Structure,
			Metadata: &sourceMetadata{DocType: form, ObjectID: "object", SectionCode: "F02"}},
			Ref: filingLineEvidence(doc, line, line.Text), proof: &proofSections{doc: doc}}
	}
	job := semanticJob{owner: "object", compact: true}
	for i, want := range []bool{true, false, false} {
		line := lines[i+1]
		citations := []aiCitation{{SourceID: line.Location, Quote: line.Text}}
		if got := semanticCitationsAllowed(spec, job, citations, sources); got != want {
			t.Errorf("第 %d 列证据有效性 = %v，预期 %v", i+2, got, want)
		}
	}
}

// TestSemanticR14RequiresActualGradeColumn 用途 验证跨页结论表中相同等级文字不能替代正确欄位。
// 参数 t 为测试上下文。
// 返回值 无。
func TestSemanticR14RequiresActualGradeColumn(t *testing.T) {
	doc := goldenReport("26001", "甲系统", "第二级", "", false)
	const owner = "object"
	sources := (&DeepSeek{}).semanticSources(doc, owner)
	job := semanticJob{owner: owner, compact: true, sources: sources, docs: []Document{doc}}
	spec := checkpointRegistration{"protection_level", "report_actual_final_grade", aiExtract, bundleD, onReport, "R14-02"}
	index := indexPreparedSources(sources)
	yes := true
	for _, src := range sources {
		cell := src.Prompt.Structure
		if cell == nil || cell.Row != 2 || src.Prompt.Text != "第二级" {
			continue
		}
		raw, err := json.Marshal(semanticFact{"第二级", &yes, "第二级", src.Prompt.ID})
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := readSemanticFact(raw, spec, job, index); ok != (cell.Column == 4) {
			t.Errorf("结论表第 %d 列有效性 = %v", cell.Column, ok)
		}
	}
}

// TestConflictingSemanticFactsRetainBothLocations 用途 验证同一角色的不同实填值保留双边引文。
// 参数 t 为测试上下文。
// 返回值 无。
func TestConflictingSemanticFactsRetainBothLocations(t *testing.T) {
	doc := Document{Kind: report, AttachmentID: "report", FileName: "报告.docx",
		Lines: wordLines([]string{"R01 定级对象基本信息", "定级对象名称：甲系统", "定级对象名称：乙系统"})}
	const owner = "object"
	sources := (&DeepSeek{}).semanticSources(doc, owner)
	spec := checkpointRegistration{SystemInformationRuleID, "report_system_name", aiExtract, bundleA, onReport, "R01"}
	job := semanticJob{owner: owner, compact: true, checks: []checkpointRegistration{spec},
		sources: sources, docs: []Document{doc}}
	yes := true
	var raw []json.RawMessage
	for _, src := range sources[1:] {
		_, name, _ := labeledCitation(src.Prompt.Text)
		part, err := json.Marshal(semanticFact{name, &yes, src.Prompt.Text, src.Prompt.ID})
		if err != nil {
			t.Fatal(err)
		}
		raw = append(raw, part)
	}
	got := semanticJobReceipts(job, semanticReply{Facts: map[string][]json.RawMessage{spec.CheckpointID: raw}})
	if len(got) != 1 || got[0].result.Status != "manual" || len(got[0].result.findings) != 1 ||
		len(got[0].result.findings[0].Evidence) != 2 || got[0].result.findings[0].FindingType != contradictoryEvidenceFinding {
		t.Fatalf("应保留两个互相矛盾的原文并转待核: %+v", got)
	}
}

// TestTerminalDateSummaryUsesSettledPairs 用途 防止真实双边日期已核对却继续输出待核。
// 参数 t 为测试上下文。
// 返回值 无。
func TestTerminalDateSummaryUsesSettledPairs(t *testing.T) {
	filing := goldenForm("26001", "甲系统", "第二级", [4]string{"1个", "0个", "0个", "0个"})
	doc := goldenReport("26001", "甲系统", "第二级", "", false)
	docs := []Document{filing, doc}
	evidence := []Evidence{filing.evidenceAt("第 17 段", "2026年9月4日"), doc.evidenceAt("第 25 段", "2026年9月4日")}
	coverage := &Coverage{Subchecks: []AuditSubcheck{
		{RuleID: "classification_date", Key: "core_classification_date", Status: "checked", Evidence: evidence},
		{RuleID: "classification_date", Key: "core_commission_date", Status: "checked", Evidence: evidence},
	}}
	const legacyMessage = "已定位备案表实填定级时间，报告的同对象、同口径日期仍待核对。"
	checks := []Result{{RuleID: "classification_date", Status: "manual", Message: legacyMessage}}
	ReconcileTerminalAuditSummary(checks, coverage, docs)
	if checks[0].Status != "pass" || checks[0].Message == legacyMessage || len(checks[0].Evidence) != 2 {
		t.Fatalf("已核日期仍被标为待核: %+v", checks)
	}

	coverage.Subchecks[1].Evidence = evidence[:1]
	checks[0] = Result{RuleID: "classification_date", Status: "manual", Message: legacyMessage}
	ReconcileTerminalAuditSummary(checks, coverage, docs)
	if checks[0].Status != "manual" {
		t.Fatalf("只核对单边的日期不应通过: %+v", checks)
	}
}

// TestTypedReportGradesClearOnlyProvenGaps 用途 确保复算证明能补结等级字段并保留真实冲突。
// 参数 t 为测试上下文。
// 返回值 无。
func TestTypedReportGradesClearOnlyProvenGaps(t *testing.T) {
	doc := Document{Kind: report, AttachmentID: "report", FileName: "报告.docx",
		Lines: wordLines([]string{"R09 业务信息安全保护等级", "业务信息安全保护等级为第二级",
			"R13 系统服务安全保护等级", "系统服务安全保护等级为第二级",
			"R14 最终安全保护等级", "最终安全保护等级为第二级"})}
	formula := semanticGradeFormula(doc, false)
	if formula.Status != "checked" {
		t.Fatalf("应具备三处复算原文: %+v", formula)
	}
	coverage := &Coverage{Subchecks: []AuditSubcheck{formula}, Gaps: []CoverageGap{
		{Kind: GapKindFieldUnverified, SubcheckRuleID: "protection_level", SubcheckKey: "service_report_grade",
			SubcheckScopeKey: formula.ScopeKey},
		{Kind: GapKindFieldUnverified, SubcheckRuleID: "protection_level", SubcheckKey: "report_actual_final_grade",
			SubcheckScopeKey: formula.ScopeKey},
		{Kind: GapKindFieldUnverified, SubcheckRuleID: "protection_level", SubcheckKey: "business_report_grade",
			SubcheckScopeKey: formula.ScopeKey, Reason: contradictoryEvidenceMessage},
		{Kind: GapKindFieldUnverified, SubcheckRuleID: "protection_level", SubcheckKey: "service_report_grade",
			SubcheckScopeKey: "another-object"},
	}}
	reconcileTypedReportGrades(coverage, []Document{doc})
	if len(coverage.Gaps) != 2 || len(coverage.Subchecks) != 3 ||
		coverage.Subchecks[1].Key != "service_report_grade" ||
		coverage.Subchecks[2].Evidence[0].Location != doc.Lines[5].Location {
		t.Fatalf("应补结两个已证明的等级并保留另一个对象和冲突: %+v", coverage)
	}
}

// TestOccurrenceKeepsPDFBoxesAndSupportingCitations 用途 验证同页独立位置与主锚点的附加旁证。
// 参数 t 为测试上下文。
// 返回值 无。
func TestOccurrenceKeepsPDFBoxesAndSupportingCitations(t *testing.T) {
	ref := Evidence{AttachmentID: "report", FileName: "报告.pdf", Location: "第 2 页",
		Quote: "实填字段", PDFAnchor: PDFEvidenceAnchor{Page: 2, BBox: [4]float64{1, 1, 10, 10}}}
	next := ref
	next.PDFAnchor.BBox = [4]float64{20, 1, 30, 10}
	findings := []reviewFinding{
		{Kind: "defect", Field: "scope", Text: "检查项相同", Evidence: []Evidence{ref}},
		{Kind: "defect", Field: "scope", Text: "检查项相同", Evidence: []Evidence{next}},
	}
	if got := AuditIssues([]Result{{RuleID: "assets", Status: "fail", findings: findings}}, nil); len(got) != 2 {
		t.Fatalf("同一 PDF 页不同矩形被合并: %+v", got)
	}
	issue := Issue{RuleID: "assets", CheckKey: "scope", FindingType: "missing",
		Place: ref.Location, Evidence: []Evidence{ref}}
	other := issue
	other.Evidence = []Evidence{{AttachmentID: "form", Location: "第 3 页", Quote: "旁证"}, ref}
	got := ConsolidateAuditIssues([]Issue{IdentifyIssue(issue), IdentifyIssue(other)}, nil)
	if len(got) != 1 || len(got[0].Evidence) != 2 {
		t.Fatalf("同一原件主锚点的附加旁证未合并: %+v", got)
	}
}
