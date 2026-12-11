package filingaudit

import "testing"

// TestBuildAuditConclusionsKeepsSharedSourceScopes 用途 验证共享原件上的不同对象待核不会被折叠。
// 参数 t 为 Word 附表及 PDF 共用段页的测试上下文。
// 返回值 无。
func TestBuildAuditConclusionsKeepsSharedSourceScopes(t *testing.T) {
	for _, ref := range []Evidence{
		{AttachmentID: "shared", FileName: "共用附件.docx", Location: "第 90 段",
			WordAnchor: WordEvidenceAnchor{Paragraph: 90, TableIndex: 4, RawRow: 3, RawCol: 2}},
		{AttachmentID: "shared", FileName: "共用附件.pdf", Location: "第 5 页",
			PDFAnchor: PDFEvidenceAnchor{Page: 5, BBox: [4]float64{10, 20, 110, 45}}},
	} {
		t.Run(ref.FileName, func(t *testing.T) {
			coverage := &Coverage{Subchecks: []AuditSubcheck{
				sharedScopeReceipt("object-a", "insufficient_evidence", "请核对实填范围", ref),
				sharedScopeReceipt("object-b", "insufficient_evidence", "请核对实填范围", ref),
			}}
			items := BuildAuditConclusions(coverage, nil)
			if len(items) != 2 || items[0].ScopeKey == items[1].ScopeKey || items[0].ID == items[1].ID {
				t.Fatalf("同一物理位置允许有两个独立对象的结论：%+v", items)
			}
		})
	}
}

// TestBuildAuditConclusionsDoesNotSettleAnotherObject 用途 验证一套材料的缺陷不会清掉另一对象的待核。
// 参数 t 为两个对象共用一份附件并在不同范围生成缺陷和待核的测试。
// 返回值 无。
func TestBuildAuditConclusionsDoesNotSettleAnotherObject(t *testing.T) {
	ref := Evidence{AttachmentID: "shared", FileName: "共用附件.docx", Location: "第 90 段", Quote: "共同引用的业务说明"}
	coverage := &Coverage{
		Subchecks: []AuditSubcheck{sharedScopeReceipt("object-a", "issue_found", "服务范围填写不一致", ref)},
		Gaps: []CoverageGap{{SubcheckRuleID: "business_description", SubcheckKey: "shared_policy_scope",
			SubcheckScopeKey: "object-b", AttachmentID: ref.AttachmentID, FileName: ref.FileName, Location: ref.Location,
			Kind: GapKindFieldUnverified, Reason: "请核对实填范围"}},
	}
	items := BuildAuditConclusions(coverage, nil)
	if len(items) != 2 || items[0].Conclusion != "defect" || items[1].Conclusion != "pending" ||
		items[1].ScopeKey != "object-b" {
		t.Fatalf("两套材料的检查结果应独立保留：%+v", items)
	}
}

// sharedScopeReceipt 用途 组装同一个检查点下明确绑定对象范围的回执。
// 参数 scope、status、note、ref 分别为对象范围、状态、说明和共同引用。
// 返回值 能进入统一结论构建的合成回执。
func sharedScopeReceipt(scope, status, note string, ref Evidence) AuditSubcheck {
	return AuditSubcheck{RuleID: "business_description", Key: "shared_policy_scope", ScopeKey: scope,
		Title: "业务范围核对", Status: status, Message: note, Evidence: []Evidence{ref}}
}

// TestQualityConclusionKeepsScopedCoverage 用途 验证同大类的质量建议不能核销另一对象的覆盖缺口。
// 参数 t 为已登记范围的待核和仅含文字质量发现的测试上下文。
// 返回值 无。
func TestQualityConclusionKeepsScopedCoverage(t *testing.T) {
	ref := Evidence{AttachmentID: "report-a", FileName: "定级报告.docx", Location: "第 17 段", Quote: "服务说明"}
	coverage := &Coverage{
		Gaps: []CoverageGap{{Kind: GapKindFieldUnverified, AttachmentID: "report-b", FileName: "另一份定级报告.docx",
			Location: "第 32 段", SubcheckRuleID: "business_description", SubcheckKey: "shared_policy_scope",
			SubcheckScopeKey: "object-b", Reason: "请核对实填范围"}},
		Quality: &QualityReview{Status: "complete", Findings: []QualityFinding{
			{Category: "business_description", Severity: "advisory", Message: "业务服务主体前后矛盾。", Evidence: []Evidence{ref}},
		}},
	}
	items := BuildAuditConclusions(coverage, nil)
	if len(items) != 2 || items[0].Conclusion != "pending" || items[0].ScopeKey != "object-b" ||
		items[1].Conclusion != "attention" {
		t.Fatalf("文字质量和独立对象的覆盖缺口应分别发布：%+v", items)
	}
}
