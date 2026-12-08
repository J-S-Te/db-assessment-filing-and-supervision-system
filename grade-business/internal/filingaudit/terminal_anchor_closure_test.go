package filingaudit

import (
	"slices"
	"testing"
)

// TestTableSixCoverageStartsAtOriginalCaption 用途 验证表六清点主锚点指向真实题签。
// 参数 t 为合成备案表原件上下文。
// 返回值 无，封面或表体优先于题签时失败。
func TestTableSixCoverageStartsAtOriginalCaption(t *testing.T) {
	doc := Document{AttachmentID: "form", FileName: "备案表.docx", Kind: form,
		Lines: wordLines([]string{"网络安全等级保护备案表", "目录", "表六（ / ）数据摸底调查表", "01 数据名称", "合成数据"})}
	cover := filingLineEvidence(doc, doc.Lines[0], doc.Lines[0].Text)
	body := filingLineEvidence(doc, doc.Lines[3], doc.Lines[3].Text)
	var inv filingTableInventory
	inv.primary, inv.cover = &doc, cover
	inv.sheets[6] = []filingTableSheet{{doc: &doc, group: filingSubcheckRows{table: filingSubcheckTable{number: 6}, first: body.Location}, ref: body}}
	got := filingTableCoverageCheck(inv, 6, filingTableRequirement{minimum: 1})
	want := doc.Lines[2].Location
	if len(got.Evidence) == 0 || got.Evidence[0].Location != want || got.target.Location != want {
		t.Fatalf("表六证据和跳转目标应为 %s: %+v", want, got)
	}
	coverage := &Coverage{Subchecks: []AuditSubcheck{got}}
	recordRequiredFieldGaps(coverage)
	issue := AuditIssues(nil, coverage)[0]
	if len(issue.Evidence) != 1 || issue.Evidence[0].Location != want || issue.Evidence[0].Quote != doc.Lines[2].Text {
		t.Fatalf("表六问题卡应能按题签原句回找: %+v", issue)
	}
}

// TestSealGapUsesOriginalSignatureText 用途 验证用章待核保留正确原件的署名段落。
// 参数 t 为业务封面和报告落款合成夹具。
// 返回值 无，文字不充当印章视觉核验。
func TestSealGapUsesOriginalSignatureText(t *testing.T) {
	filing := Document{AttachmentID: "form", FileName: "备案表.docx", Kind: form,
		Lines: wordLines([]string{"备案表", "备案单位：合成单位（盖章）", "受理备案单位：　　　（盖章）", "填表说明", "模板示例（盖章）"})}
	design := Document{AttachmentID: "report", FileName: "报告.docx", Kind: report,
		Lines: wordLines([]string{"报告封面（盖章）", "R14 最终安全保护等级", "合成责任单位（盖章）", "2026年9月4日"})}
	job := semanticJob{compact: true, docs: []Document{filing, design}}
	coverage := &Coverage{}
	recordSemanticGap(coverage, job, checkpointRegistration{RuleID: "seals", CheckpointID: "filing_cover_seal"},
		GapKindFieldUnverified, "未核")
	recordSemanticGap(coverage, job, checkpointRegistration{RuleID: "seals", CheckpointID: "report_seal", ReportCheck: "R14"},
		GapKindFieldUnverified, "待核")
	got := AuditIssues(nil, coverage)
	for i, doc := range []Document{filing, design} {
		want := doc.Lines[i+1]
		if got[i].Status != "pending" || len(got[i].Evidence) != 1 ||
			got[i].Evidence[0].AttachmentID != doc.AttachmentID || got[i].Evidence[0].Location != want.Location ||
			got[i].Evidence[0].Quote != want.Text || got[i].Evidence[0].Kind == "image" ||
			got[i].Message != locatedSealMessage {
			t.Fatalf("应留下同文档文字待核及具体段号: %+v", got[i])
		}
	}
}

// TestServiceSubjectPassKeepsTechnicalFailure 用途 验证 R11-01 已核通过只清理未覆盖占位。
// 参数 t 为同一报告的覆盖台账。
// 返回值 无，技术原因不能被相同字段的结果吞掉。
func TestServiceSubjectPassKeepsTechnicalFailure(t *testing.T) {
	doc := Document{AttachmentID: "report", FileName: "报告.docx", Kind: report}
	ref := doc.evidenceAt("第 92 段", "系统服务侵害客体的实填内容")
	scope := fieldSubcheckScope(doc, "")
	receipt := AuditSubcheck{RuleID: "protection_level", Key: "service_subject",
		ScopeKey: scope, Status: "checked", Evidence: []Evidence{ref}}
	placeholder := CoverageGap{AttachmentID: doc.AttachmentID, FileName: doc.FileName,
		Kind: GapKindModelIncomplete, Reason: "请查验原件中本检查项的填写情况。",
		SubcheckRuleID: receipt.RuleID, SubcheckKey: receipt.Key, SubcheckScopeKey: scope}
	technical := placeholder
	technical.Reason = "模型返回格式无效，待人工复核"
	batch := BatchResult{SubcheckPlan: []AuditSubcheck{},
		Coverage: &Coverage{Subchecks: []AuditSubcheck{receipt}, Gaps: []CoverageGap{placeholder, technical}}}
	coverage := AuditCoverage(nil, batch, nil, true)
	if slices.Contains(coverage.Gaps, placeholder) || !slices.Contains(coverage.Gaps, technical) {
		t.Fatalf("R11-01 占位应移除且独立技术失败应保留: %+v", coverage.Gaps)
	}
}

// TestCheckedFieldSupersedesOnlySameScopePlaceholder 用途 区分重复待核、其他对象及真实证据冲突。
// 参数 t 为检查点覆盖台账上下文。
// 返回值 无，同批同范围的已检查回执才能覆盖旧占位。
func TestCheckedFieldSupersedesOnlySameScopePlaceholder(t *testing.T) {
	doc := Document{AttachmentID: "report", FileName: "合订报告.docx", ScopeID: "A", Kind: report}
	ref := Evidence{AttachmentID: doc.AttachmentID, FileName: doc.FileName, ScopeID: doc.ScopeID, Location: "第 65 段", Quote: "实际侵害论证"}
	key := fieldSubcheckScope(doc, "")
	checked := AuditSubcheck{RuleID: "protection_level", Key: "business_impact_reason", ScopeKey: key,
		Status: "checked", Evidence: []Evidence{ref}}
	placeholder := CoverageGap{AttachmentID: doc.AttachmentID, FileName: doc.FileName, ScopeID: doc.ScopeID,
		Location: "R08-03", SubcheckRuleID: checked.RuleID, SubcheckKey: checked.Key, SubcheckScopeKey: key,
		Kind: GapKindFieldUnverified, Reason: "请核对原件是否明确记载本检查项所需内容。"}
	other, conflict := placeholder, placeholder
	other.ScopeID, other.SubcheckScopeKey = "B", "other"
	conflict.Reason = contradictoryEvidenceMessage
	old := checked
	old.Status, old.Message = "insufficient_evidence", placeholder.Reason
	coverage := &Coverage{Subchecks: []AuditSubcheck{checked, old}, Gaps: []CoverageGap{placeholder, other, conflict}}
	ReconcileTerminalAuditSummary(nil, coverage, []Document{doc})
	if !slices.Equal(coverage.Gaps, []CoverageGap{other, conflict}) || len(coverage.Subchecks) != 1 {
		t.Fatalf("只应移除同范围旧占位，实际 gaps=%+v 子项=%+v", coverage.Gaps, coverage.Subchecks)
	}
}
