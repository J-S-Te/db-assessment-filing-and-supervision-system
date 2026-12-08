package filingaudit

import (
	"slices"
	"testing"
)

// TestInterconnectionPublicationClearsPairedFallbackOnly 用途 核验表二格位回执能结清同对象的模型占位。
// 参数 t 为含双边证据、其他对象待核和另一个表格行的测试上下文。
// 返回值 无。
func TestInterconnectionPublicationClearsPairedFallbackOnly(t *testing.T) {
	const rule = "business_description"
	formDoc := Document{Kind: form, AttachmentID: "form", FileName: "备案表.docx", ScopeID: "one"}
	reportDoc := Document{Kind: report, AttachmentID: "report", FileName: "定级报告.docx", ScopeID: "one"}
	other := Document{Kind: report, AttachmentID: "other", FileName: "另一对象.docx"}
	owners := objectEvidenceIndex{byMaterial: map[materialKey]string{
		formDoc.materialKey(): "object-one", reportDoc.materialKey(): "object-one", other.materialKey(): "object-two",
	}}
	formEvidence := formDoc.evidenceAt("第 17 段", "☑与融合门户互联")
	reportEvidence := reportDoc.evidenceAt("第 43 段", "向融合门户传送待办数据")
	pass := interconnectionAgreement(formDoc, formEvidence, reportEvidence, "已核对双方记载的融合门户互联")
	placeholder := "请核对原件是否明确记载本检查项所需内容。"
	generic := AuditSubcheck{RuleID: rule, Key: interconnectionConsistencyField, Status: "insufficient_evidence",
		Message: placeholder, target: reportDoc.evidenceAt("R03-05", ""), ScopeKey: fieldSubcheckScope(formDoc, "")}
	independent := generic
	independent.target = formDoc.evidenceAt("第 29 段", "")
	independent.ScopeKey = fieldSubcheckScope(formDoc, independent.target.Location)
	coverage := &Coverage{Status: "partial", Subchecks: []AuditSubcheck{pass, generic, independent}}
	for _, ref := range []AuditSubcheck{generic, independent} {
		coverage.Gaps = append(coverage.Gaps, CoverageGap{AttachmentID: ref.target.AttachmentID,
			FileName: ref.target.FileName, ScopeID: ref.target.ScopeID, Location: ref.target.Location,
			Kind: GapKindFieldUnverified, SubcheckRuleID: rule, SubcheckKey: ref.Key,
			SubcheckScopeKey: ref.ScopeKey, Reason: placeholder})
	}
	technical := coverage.Gaps[0]
	technical.Kind, technical.Reason = GapKindModelIncomplete, "模型请求未完成"
	foreign := coverage.Gaps[0]
	foreign.AttachmentID, foreign.FileName, foreign.ScopeID = other.AttachmentID, other.FileName, other.ScopeID
	coverage.Gaps = append(coverage.Gaps, technical, foreign)
	settleCoverageCheckpoints(coverage, owners)
	if len(coverage.Subchecks) != 2 || slices.ContainsFunc(coverage.Subchecks, func(check AuditSubcheck) bool {
		return check.Status == "insufficient_evidence" && check.ScopeKey == generic.ScopeKey
	}) {
		t.Fatal("同对象层级的互联兜底回执应被双边通过结清")
	}
	if len(coverage.Gaps) != 3 || slices.ContainsFunc(coverage.Gaps, func(gap CoverageGap) bool {
		return gap.AttachmentID == reportDoc.AttachmentID && gap.Kind == GapKindFieldUnverified
	}) {
		t.Fatal("只应结清同对象占位，保留技术失败、独立行和其他对象缺口")
	}
}
