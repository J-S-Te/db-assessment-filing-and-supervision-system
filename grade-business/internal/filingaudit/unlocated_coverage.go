package filingaudit

import "slices"

type coveragePoint struct {
	owner string
	scope string
}

// suppressUnlocatedCoverage 用途 核销已由同对象缺陷、通过或可定位待核承接的无出处占位。
// 参数 coverage、issues、docs 为本批覆盖、待发布问题和原件，owners 为已有对象索引。
// 返回值 过滤后的问题，同步移除覆盖账本中的重复占位。
func suppressUnlocatedCoverage(
	coverage *Coverage, issues []Issue, docs []Document, owners objectEvidenceIndex,
) []Issue {
	if coverage == nil {
		return issues
	}
	isGap := func(gap CoverageGap) bool {
		return gap.Kind == GapKindFieldUnverified && unlocatedCoverageReason(gap.Reason) &&
			gap.SubcheckKey != "" && !hasPlaceholderSourceLocation(coverageGapEvidence(gap, nil))
	}
	isIssue := func(issue Issue) bool {
		return issue.Status == "pending" && issue.Source != "human" && (issue.Kind == "coverage" || issue.Source == "coverage") &&
			unlocatedCoverageReason(issue.Message) && issuePublicationCheckpointID(issue) != "" &&
			!slices.ContainsFunc(issue.Evidence, hasPlaceholderSourceLocation) &&
			!slices.ContainsFunc(issue.ReviewLocations, func(ref IssueReviewLocation) bool {
				return hasPlaceholderSourceLocation(ref.Evidence)
			})
	}
	if !slices.ContainsFunc(coverage.Gaps, isGap) && !slices.ContainsFunc(issues, isIssue) {
		return issues
	}
	if owners.byMaterial == nil {
		owners = materialObjectKeys(docs)
	}
	sole := singleCoverageOwner(owners, docs)
	points := make(map[semanticPassKey][]coveragePoint)
	add := func(rule, check, scope string, refs []Evidence) {
		owner := coveragePointOwner(owners, refs)
		if check != "" && owner != ambiguousObjectOwner && (owner != "" || scope != "") {
			key := semanticPassKey{rule, settledSemanticCheckKey(check)}
			points[key] = append(points[key], coveragePoint{owner, scope})
		}
	}
	quotedLocation := func(ref Evidence) bool {
		return ref.HasDirectQuote() && hasPlaceholderSourceLocation(ref)
	}
	for _, item := range coverage.Subchecks {
		locatedPending := item.Status == "insufficient_evidence" && slices.ContainsFunc(item.Evidence, hasPlaceholderSourceLocation)
		proved := !item.partial && (item.Status == "checked" || item.Status == "issue_found") &&
			slices.ContainsFunc(item.Evidence, quotedLocation)
		if locatedPending || proved {
			add(item.RuleID, item.Key, item.ScopeKey, item.Evidence)
		}
	}
	for _, gap := range coverage.Gaps {
		if ref := coverageGapEvidence(gap, nil); hasPlaceholderSourceLocation(ref) {
			add(gap.SubcheckRuleID, gap.SubcheckKey, gap.SubcheckScopeKey, []Evidence{ref})
		}
	}
	for _, issue := range issues {
		locatedPending := issue.Status == "pending" && (issue.Source == "coverage" || issue.Kind == "coverage") &&
			slices.ContainsFunc(issue.Evidence, hasPlaceholderSourceLocation)
		proved := issue.Status == "confirmed" && !issueNeedsManual(issue) && slices.ContainsFunc(issue.Evidence, quotedLocation)
		if locatedPending || proved {
			add(issue.RuleID, issuePublicationCheckpointID(issue), issue.publicationScope, issue.Evidence)
		}
	}
	shadowed := func(rule, check, scope string, refs []Evidence) bool {
		owner := coveragePointOwner(owners, refs)
		if owner == ambiguousObjectOwner {
			return false
		}
		if len(refs) == 0 && scope == "" {
			owner = sole
		}
		return slices.ContainsFunc(points[semanticPassKey{rule, settledSemanticCheckKey(check)}], func(point coveragePoint) bool {
			if scope != "" && point.scope != "" {
				return point.scope == scope && (owner == "" || point.owner == "" || point.owner == owner)
			}
			return owner != "" && point.owner == owner
		})
	}
	previous := len(coverage.Gaps)
	coverage.Gaps = slices.DeleteFunc(coverage.Gaps, func(gap CoverageGap) bool {
		if !isGap(gap) {
			return false
		}
		var refs []Evidence
		if gap.AttachmentID != "" {
			refs = []Evidence{coverageGapEvidence(gap, nil)}
		}
		return shadowed(gap.SubcheckRuleID, gap.SubcheckKey, gap.SubcheckScopeKey, refs)
	})
	if previous > 0 && len(coverage.Gaps) == 0 && !slices.ContainsFunc(coverage.RuleExecutions, func(rule RuleExecution) bool {
		return rule.Status == "execution_failed"
	}) {
		coverage.Status = "complete"
	}
	return slices.DeleteFunc(slices.Clone(issues), func(issue Issue) bool {
		return isIssue(issue) && shadowed(issue.RuleID, issuePublicationCheckpointID(issue), issue.publicationScope, issue.Evidence)
	})
}

// singleCoverageOwner 用途 判断完全没有出处的占位能否唯一归属于本案的一个对象。
// 参数 owners、docs 为已解析的对象索引和原件。
// 返回值 唯一可确认对象标识。有多对象或主材料身份不明时为空。
func singleCoverageOwner(owners objectEvidenceIndex, docs []Document) string {
	var sole string
	for _, doc := range docs {
		if doc.Kind != form && doc.Kind != report {
			continue
		}
		owner := coveragePointOwner(owners, []Evidence{doc.evidenceAt("", "")})
		if owner == "" || owner == ambiguousObjectOwner || sole != "" && sole != owner {
			return ""
		}
		sole = owner
	}
	return sole
}

// coveragePointOwner 用途 按原件物理范围解析覆盖/已核回执的对象身份。
// 参数 owners 为本批归属索引，refs 为原件出处。
// 返回值 归属标识。无出处为空，混用对象或位置歧义返回独立标志。
func coveragePointOwner(owners objectEvidenceIndex, refs []Evidence) string {
	if len(refs) == 0 {
		return ""
	}
	if !publicationEvidenceHasOneOwner(owners, refs) {
		return ambiguousObjectOwner
	}
	ref := refs[0]
	ref.Quote = ""
	return owners.evidenceOwner(ref)
}

// unlocatedCoverageReason 用途 区分系统的无坐标占位与独立的材料或设备问题。
// 参数 reason 为原有覆盖说明。
// 返回值 两种聚合层模板提示时为真。
func unlocatedCoverageReason(reason string) bool {
	return reason == unlocatedFieldGapReason || reason == unlocatedDefectGapReason
}
