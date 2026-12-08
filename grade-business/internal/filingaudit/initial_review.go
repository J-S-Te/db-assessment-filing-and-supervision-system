package filingaudit

import "slices"

// InitialAuditReview 用途 为在途批次生成已完成的本地核验及原件可证明的缺陷。
// 参数 docs 为当前审查范围内的原件，plan 为这些原件的确定性子项。
// 返回值 首版覆盖和已确认缺陷，未完成的模型规则仍留在待核范围。
func InitialAuditReview(docs []Document, plan []AuditSubcheck) (*Coverage, []Issue) {
	return initialAuditReview(docs, plan, false)
}

// InitialPreparedAuditReview 用途 为已预提取材料形成完整的 Go 首版。
// 参数 docs、plan 为当前材料快照及已规划的本地子项。
// 返回值 首版覆盖和可定位的已确认缺陷。
func InitialPreparedAuditReview(docs []Document, plan []AuditSubcheck) (*Coverage, []Issue) {
	return initialAuditReview(docs, phase2LocalPlan(docs, slices.Clone(plan)), true)
}

// initialAuditReview 用途 复用原件证据和发布门禁生成首版。
// 参数 docs、plan 为当前原件及本地子项，prepared 表示有可复用的预提取特征。
// 返回值 首版已审核的范围和已确认问题。
func initialAuditReview(docs []Document, plan []AuditSubcheck, prepared bool) (*Coverage, []Issue) {
	var matrix []AuditSubcheck
	if prepared {
		for _, object := range semanticObjects(docs) {
			matrix = append(matrix, semanticCoreMatrixWithDatePolicy(object, true)...)
		}
		for _, doc := range docs {
			if doc.Kind == form || doc.Kind == report {
				sameSeal := slices.ContainsFunc(plan, func(item AuditSubcheck) bool {
					return item.RuleID == "seals" && item.Status == "checked" && item.target.materialKey() == doc.materialKey()
				})
				if !sameSeal {
					plan = append(plan, initialSealSubcheck(doc))
				}
			}
		}
	}
	coverage := &Coverage{Status: "partial", Subchecks: slices.Clone(plan)}
	recordRequiredFieldGaps(coverage)
	for _, doc := range docs {
		if prepared {
			for _, gap := range doc.VisualGaps {
				coverage.AddKind(GapKindVisualUnverified, doc, gap.Location, gap.Reason)
			}
		}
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
	if prepared {
		checks = applySemanticCoreMatrix(checks, matrix, coverage)
		EnforcePreparedCrossAnchors(checks, coverage, docs)
	}
	issues := slices.DeleteFunc(AuditIssues(checks, nil), func(issue Issue) bool {
		return issue.Status != "confirmed"
	})
	AttachWordEvidenceAnchors(docs, nil, coverage, issues)
	return coverage, issues
}

// initialSealSubcheck 用途 核对原件明确记载的缺章，图像章印保持待核。
// 参数 doc 为预提取的备案表或定级报告。
// 返回值 有证据的缺章回执，或需查看原件章印的待核回执。
func initialSealSubcheck(doc Document) AuditSubcheck {
	check := AuditSubcheck{RuleID: "seals", Key: "filing_cover_seal", Title: "备案表签章",
		Status: "insufficient_evidence", Message: "待人工查验原件章印及其适用要求"}
	if doc.Kind == report {
		check.Key, check.Title = "report_seal", "定级报告签章"
	}
	setFieldOccurrence(&check, doc, "")
	var finding evaluation
	evaluateSeals(&finding, auditInput{entries: collect([]Document{doc})})
	if len(finding.Failed) != 0 {
		for _, ref := range finding.Evidence {
			if anchor, ok := semanticOriginalAnchor(doc, ref); ok {
				check.Evidence = append(check.Evidence, anchor)
			}
		}
		if len(check.Evidence) > 0 {
			check.Status, check.Message = "issue_found", finding.Failed[0]
			return check
		}
	}
	if ref, title := semanticSealTextAnchor(doc, check.Key); ref.Location != "" {
		check.Title, check.Message = title, locatedSealMessage
		check.Evidence, check.target = []Evidence{ref}, ref
	}
	return check
}
