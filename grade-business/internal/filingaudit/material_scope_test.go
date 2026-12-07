package filingaudit

import (
	"encoding/json"
	"slices"
	"testing"
)

// TestCombinedMaterialEvidenceCanCompareAcrossScopes 验证同一原件的两类材料可比较实填值。
// 参数 t 为不调用外部模型的合订原件测试上下文。
// 返回值 无。
func TestCombinedMaterialEvidenceCanCompareAcrossScopes(t *testing.T) {
	var evidence []Evidence
	err := json.Unmarshal([]byte(`[
		{"attachmentId":"original","fileName":"合订件.docx","scopeId":"filing_form",
		 "location":"第 8 段","quote":"定级日期：2026-10-10"},
		{"attachmentId":"original","fileName":"合订件.docx","scopeId":"classification_report",
		 "location":"第 37 段","quote":"定级日期：2026-11-10"}
	]`), &evidence)
	if err != nil {
		t.Fatal(err)
	}
	if !crossFindingHasDifferentValues("classification_date", evidence) {
		t.Fatal("同一附件中不同材料范围的两个定级日期应作为双边证据")
	}
	for _, scope := range []string{"filing_form", ""} {
		evidence[1].ScopeID = scope
		if crossFindingHasDifferentValues("classification_date", evidence) {
			t.Fatalf("重复或未知范围 %q 的同一原件不能充当第二侧", scope)
		}
	}
}

// TestCombinedMaterialCoverageTracksBothScopes 验证一份原件的成功状态不会掩盖另一审核范围的失败。
// 参数 t 为使用合成材料和审核状态的测试上下文。
// 返回值 无。
func TestCombinedMaterialCoverageTracksBothScopes(t *testing.T) {
	var docs []Document
	err := json.Unmarshal([]byte(`[
		{"attachmentId":"original","fileName":"合订件.docx","kind":"filing_form",
		 "scopeId":"filing_form","lines":[{"location":"第 8 段","text":"备案表实填"}]},
		{"attachmentId":"original","fileName":"合订件.docx","kind":"classification_report",
		 "scopeId":"classification_report","lines":[{"location":"第 37 段","text":"定级报告原文"}]}
	]`), &docs)
	if err != nil {
		t.Fatal(err)
	}
	var batch BatchResult
	err = json.Unmarshal([]byte(`{"Materials":[
		{"attachmentId":"original","fileName":"合订件.docx","scopeId":"filing_form","status":"reviewed"},
		{"attachmentId":"original","fileName":"合订件.docx","scopeId":"classification_report",
		 "status":"failed","failureReason":"定级报告审核失败"}
	]}`), &batch)
	if err != nil {
		t.Fatal(err)
	}
	var checks []Result
	for _, rule := range Rules() {
		checks = append(checks, Result{RuleID: rule.ID, Status: "manual", Message: "字段缺少原件依据"})
	}
	got := AuditCoverage(docs, batch, checks, true)
	var formGaps, reportGaps []CoverageGap
	for _, gap := range got.Gaps {
		switch gap.ScopeID {
		case form:
			formGaps = append(formGaps, gap)
		case report:
			reportGaps = append(reportGaps, gap)
		default:
			t.Fatalf("合订材料缺口应有明确归属，实际为 %+v", gap)
		}
	}
	if got.Status != "partial" || len(formGaps) != 6 || len(reportGaps) != 1 ||
		reportGaps[0].Reason != "定级报告审核失败" {
		t.Fatalf("应分别记录缺少原格的备案表和执行失败的报告，实际为 %+v", got)
	}
	issues := AuditIssues(nil, got)
	reportIssues := slices.DeleteFunc(issues, func(issue Issue) bool {
		return len(issue.Evidence) != 1 || issue.Evidence[0].ScopeID != report
	})
	if len(reportIssues) != 1 {
		t.Fatalf("逐条复核应保留报告覆盖缺口的原件范围，实际为 %+v", issues)
	}
	docs[1].UnreadableReason = "另有一段正文待识别"
	got = AuditCoverage(docs, batch, checks, true)
	if len(got.Gaps) != 8 || !slices.ContainsFunc(got.Gaps, func(gap CoverageGap) bool {
		return gap.ScopeID == report && gap.Reason == "定级报告审核失败"
	}) {
		t.Fatalf("归属不明与已确认范围执行失败应各自记录，实际为 %+v", got)
	}
}

// TestCombinedCertificateDecisionKeepsFormScope 验证证明适用条件带回备案表范围的实际勾选。
// 参数 t 为使用合成备案表的规则核验上下文。
// 返回值 无。
func TestCombinedCertificateDecisionKeepsFormScope(t *testing.T) {
	doc := Document{AttachmentID: "original", FileName: "合订件.docx", Kind: form, ScopeID: form,
		Lines: wordLines([]string{"云计算场景：未采用", "大数据场景：否"})}
	source := aiSource(1, doc, "第 1 段")
	source.OriginalText = doc.Lines
	got := guardFilingCertificateStatus(Result{RuleID: "filing_certificate", Status: "not_applicable"},
		map[string]preparedSource{"S1": source})
	if got.Status != "not_applicable" || len(got.Evidence) != 2 {
		t.Fatalf("不适用结论须有表四两处实选原文，实际为 %+v", got)
	}
	for _, ref := range got.Evidence {
		if ref.ScopeID != form {
			t.Fatalf("表四依据丢失合订材料归属：%+v", ref)
		}
	}
}

// TestCombinedFormKeepsTableCellLocation 验证报告在前时，表一行业仍指向原件里的实际勾选。
// 参数 t 为读取合成 Word 表格的测试上下文。
// 返回值 无。
func TestCombinedFormKeepsTableCellLocation(t *testing.T) {
	doc := parseSyntheticFilingDocx(t,
		`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>
		<w:p><w:r><w:t>定级报告</w:t></w:r></w:p>
		<w:p><w:r><w:t>定级对象名称：测试系统</w:t></w:r></w:p>
		<w:p><w:r><w:t>网络安全等级保护备案表</w:t></w:r></w:p>
		<w:p><w:r><w:t>表一 单位基本情况</w:t></w:r></w:p>
		<w:tbl><w:tr><w:tc><w:p><w:r><w:t>13 行业类别</w:t></w:r></w:p></w:tc>
		<w:tc><w:p><w:r><w:t>☑ 45 卫生</w:t></w:r></w:p></w:tc></w:tr></w:tbl></w:body></w:document>`)
	doc.ScopeID = form
	doc.Lines = doc.Lines[2:]
	LimitWordEvidenceToScope(doc.Lines)
	reading := filingIndustryFromForm(doc)
	industry := reading.selection
	if len(reading.marks) != 1 || industry.Label != "卫生" || industry.Evidence == nil ||
		industry.Evidence.Location != "第 6 段" || industry.Evidence.ScopeID != form {
		t.Fatalf("应从备案表范围的真实表格定位原件第 6 段，实际为 %+v", industry)
	}
}

// TestTopologyReadStatusDoesNotCreateUnanchoredIssue 验证 OCR 状态摘要不产生额外的人工待办。
// 参数 t 为含实际原图位置与读取失败信息的测试上下文。
// 返回值 无。
func TestTopologyReadStatusDoesNotCreateUnanchoredIssue(t *testing.T) {
	const location = "第 11 段 · 内嵌图像 image1.png"
	doc := Document{AttachmentID: "original", FileName: "合订件.docx", Kind: report, ScopeID: report,
		LocalTopologyText: []TopologyText{{Location: location, Failure: "本机 OCR 执行失败"}}}
	checks := []Result{{RuleID: "assets", Status: "manual"}}
	AppendLocalTopologyEvidence(checks, []Document{doc})
	coverage := &Coverage{}
	coverage.Add(doc, location, "此处图像仍需核验")
	issues := AuditIssues(checks, coverage)
	if len(issues) != 1 || len(issues[0].Evidence) != 1 || issues[0].Evidence[0].Location != location {
		t.Fatalf("只应保留有原图位置的核验待办，实际为 %+v", issues)
	}
}
