package filingaudit

import "slices"

// InitialAuditReview 用途 为在途批次生成已完成的本地核验及原件可证明的缺陷。
// 参数 docs 为当前审查范围内的原件，plan 为这些原件的确定性子项。
// 返回值 首版覆盖和已确认缺陷，未完成的模型规则仍留在待核范围。
func InitialAuditReview(docs []Document, plan []AuditSubcheck) (*Coverage, []Issue) {
	coverage := &Coverage{Status: "partial", Subchecks: slices.Clone(plan)}
	recordRequiredFieldGaps(coverage)
	for _, doc := range docs {
		if doc.UnreadableReason != "" {
			coverage.AddKind(GapKindUnreadable, doc, "", doc.UnreadableReason)
		}
	}
	coverage.AddKind(GapKindModelIncomplete, Document{}, "材料内容与跨材料比对", "未完成的规则由后台继续审核")

	checks := make([]Result, len(catalog))
	for i, rule := range catalog {
		checks[i].RuleID = rule.ID
	}
	ApplyProvenDateSubchecks(checks, plan, docs)
	ApplyProvenFieldSubchecks(checks, plan)
	issues := slices.DeleteFunc(AuditIssues(checks, nil), func(issue Issue) bool {
		return issue.Status != "confirmed"
	})
	AttachWordEvidenceAnchors(docs, nil, coverage, issues)
	return coverage, issues
}
