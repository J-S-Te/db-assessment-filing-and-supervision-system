package filingaudit

import (
	"cmp"
	"slices"
	"strings"
)

type publicationCheckpoint struct {
	objectID, checkpointID, rowKey string
}

// publicationPriority 用途 将规则和覆盖回执统一到业务结论优先级。
// 参数 status 为内部结论或对外回执状态。
// 返回值 确证缺陷、通过、不适用、待核的递减优先级。
func publicationPriority(status string) int {
	switch status {
	case "issue_found", "confirmed":
		return 3
	case "checked":
		return 2
	case "not_applicable":
		return 1
	default:
		return 0
	}
}

// publicationCheckpointKey 用途 生成可安全关联同一对象、职责及登记行的发布键。
// 参数 owners 为本批对象索引，rule、check、scope 为职责与已登记位置，target 和 refs 为原件依据。
// 返回值 三元键，归属或登记行均无法证明时为空。
func publicationCheckpointKey(owners objectEvidenceIndex, rule, check, scope string,
	target Evidence, refs []Evidence,
) publicationCheckpoint {
	if rule == "" || check == "" {
		return publicationCheckpoint{}
	}
	if target.AttachmentID == "" && len(refs) != 0 {
		target = refs[0]
	}
	if target.AttachmentID == "" {
		return publicationCheckpoint{}
	}
	if !publicationEvidenceHasOneOwner(owners, append(slices.Clone(refs), target)) {
		return publicationCheckpoint{}
	}
	ownerRef := target
	ownerRef.Quote = ""
	owner := owners.evidenceOwner(ownerRef)
	material, _ := fingerprint(target.AttachmentID, target.FileName, target.ScopeID)
	row := scope
	if row == "" {
		row = publicationPhysicalRow(refs)
		if row == "" {
			row = publicationPhysicalRow([]Evidence{target})
		}
	}
	if row == "" {
		return publicationCheckpoint{}
	}
	// 范围键由服务端生成。仍绑定原件身份，防止历史批次的同名范围串用。
	return publicationCheckpoint{cmp.Or(owner, material), rule + ":" + check, material + ":" + row}
}

// publicationPhysicalRow 用途 以同一组可定位出处识别没有登记范围的历史结果。
// 参数 refs 为某条结果的实际原件位置。
// 返回值 稳定位置摘要。附件、原件位置或格位不足时为空。
func publicationPhysicalRow(refs []Evidence) string {
	positions := make([]string, 0, len(refs))
	for _, ref := range refs {
		if !hasPlaceholderSourceLocation(ref) {
			return ""
		}
		pos := issuePhysicalOccurrence(ref, false)
		if pos == "" {
			return ""
		}
		positions = append(positions, pos)
	}
	if len(positions) == 0 {
		return ""
	}
	slices.Sort(positions)
	row, _ := fingerprint(slices.Compact(positions))
	return row
}

// publicationKey 用途 输出不含对象编号和原件成员路径的同职责位置标识。
// 参数 key 为已证明对象、检查点及行的三元键。
// 返回值 跨审阅与导出的稳定键。无法证明时为空。
func publicationKey(key publicationCheckpoint) string {
	if key == (publicationCheckpoint{}) {
		return ""
	}
	id, _ := fingerprint("filing-checkpoint-publication-v1", key.objectID, key.checkpointID, key.rowKey)
	return id
}

// settleCoverageCheckpoints 用途 对同一登记位置的覆盖回执应用业务结论优先级。
// 参数 coverage 为待发布账本，owners 为当前原件的对象索引。
// 返回值 无。等优先级的独立事实保留，同一事实的原件出处合并。
func settleCoverageCheckpoints(coverage *Coverage, owners objectEvidenceIndex) {
	if coverage == nil {
		return
	}
	index := make(map[publicationCheckpoint]int)
	settled := make([]AuditSubcheck, 0, len(coverage.Subchecks))
	for _, item := range coverage.Subchecks {
		key := publicationCheckpointKey(owners, item.RuleID, item.Key, item.ScopeKey, item.target, item.Evidence)
		item.PublicationKey = publicationKey(key)
		pos, exists := index[key]
		if item.PublicationKey == "" || item.partial {
			settled = append(settled, item)
			continue
		}
		if !exists {
			index[key] = len(settled)
			settled = append(settled, item)
			continue
		}
		prior := &settled[pos]
		rank, previous := publicationPriority(item.Status), publicationPriority(prior.Status)
		switch {
		case rank > previous:
			*prior = item
		case rank == previous && auditIssueTextKey(item.Message) == auditIssueTextKey(prior.Message):
			prior.Evidence = mergeAuditIssueCitations(prior.Evidence, item.Evidence, false)
		case rank == previous && item.Status == "issue_found":
			settled = append(settled, item)
		}
	}
	interconnection := pairedInterconnectionScopes(settled, owners)
	// 独立失败可以共用检查点，仍须拥有各自的事实和原件引文。
	coverage.Subchecks = slices.DeleteFunc(settled, func(item AuditSubcheck) bool {
		return item.Status == "insufficient_evidence" && item.RuleID == "business_description" &&
			item.Key == interconnectionConsistencyField && isFieldReceiptPlaceholder(item.Key, item.Message) &&
			interconnection[item.target.materialKey()][item.ScopeKey] &&
			!slices.ContainsFunc(item.Evidence, func(ref Evidence) bool {
				return !interconnection[ref.materialKey()][item.ScopeKey]
			})
	})
	priorities := make(map[string]int, len(settled))
	for _, item := range settled {
		if item.PublicationKey != "" && !item.partial {
			priorities[item.PublicationKey] = max(priorities[item.PublicationKey], publicationPriority(item.Status))
		}
	}
	settlePublicationGaps(coverage, owners, priorities)
}

// settlePublicationGaps 用途 去除已结清原子位置的待核缺口并标记剩余覆盖记录。
// 参数 coverage、owners、priorities 为覆盖账本、对象索引及已验证结论优先级。
// 返回值 无。批次级、材料级和其他位置的覆盖缺口继续保留。
func settlePublicationGaps(coverage *Coverage, owners objectEvidenceIndex, priorities map[string]int) {
	if coverage == nil {
		return
	}
	original := len(coverage.Gaps)
	interconnection := pairedInterconnectionScopes(coverage.Subchecks, owners)
	coverage.Gaps = slices.DeleteFunc(coverage.Gaps, func(gap CoverageGap) bool {
		if priorities[coveragePublicationKey(owners, gap)] > 0 {
			return true
		}
		material := materialKey{gap.AttachmentID, gap.FileName, gap.ScopeID}
		return gap.Kind == GapKindFieldUnverified && gap.SubcheckRuleID == "business_description" &&
			gap.SubcheckKey == interconnectionConsistencyField && isFieldReceiptPlaceholder(gap.SubcheckKey, gap.Reason) &&
			interconnection[material][gap.SubcheckScopeKey]
	})
	unexecuted := slices.ContainsFunc(coverage.RuleExecutions, func(item RuleExecution) bool {
		return item.Status == "execution_failed"
	})
	if original > 0 && len(coverage.Gaps) == 0 && !unexecuted {
		coverage.Status = "complete"
	}
}

// coveragePublicationKey 用途 使用缺口所登记的字段及原件范围生成发布键。
// 参数 owners、gap 为对象索引和覆盖待核项。
// 返回值 同一已登记位置的发布键。普通材料或技术缺口可以没有检查点。
func coveragePublicationKey(owners objectEvidenceIndex, gap CoverageGap) string {
	if gap.Reason == contradictoryEvidenceMessage {
		return "" // 独立的原件证据冲突仍需核证，不能当作待核回执的复述。
	}
	target := Evidence{AttachmentID: gap.AttachmentID, FileName: gap.FileName, ScopeID: gap.ScopeID,
		Location: gap.Location, VisualRegionID: gap.visualRegion}
	return publicationKey(publicationCheckpointKey(owners, gap.SubcheckRuleID, gap.SubcheckKey,
		gap.SubcheckScopeKey, target, nil))
}

// settlePublicationIssues 用途 用已发布问题和覆盖回执对账同一个原子位置。
// 参数 issues、coverage、owners 为原件约束后的问题、覆盖账本与对象索引。
// 返回值 仅消除被同一位置更高优先级结论覆盖的机器待核。
func settlePublicationIssues(issues []Issue, coverage *Coverage, owners objectEvidenceIndex) []Issue {
	priorities := make(map[string]int)
	failures := make(map[string]Issue)
	actionable := make(map[string]bool)
	if coverage != nil {
		for _, item := range coverage.Subchecks {
			if item.PublicationKey != "" && !item.partial {
				priorities[item.PublicationKey] = max(priorities[item.PublicationKey], publicationPriority(item.Status))
			}
		}
	}
	for i := range issues {
		issue := &issues[i]
		if issue.Source == "human" {
			continue
		}
		issue.PublicationKey = issuePublicationKey(*issue, coverage, owners)
		if issue.PublicationKey == "" {
			continue
		}
		priorities[issue.PublicationKey] = max(priorities[issue.PublicationKey], publicationPriority(issue.Status))
		if issue.Status == "confirmed" && failures[issue.PublicationKey].ID == "" {
			failures[issue.PublicationKey] = *issue
		}
		if issue.Source != "coverage" && strings.TrimSpace(issue.Message) != "" {
			actionable[issue.PublicationKey] = true
		}
	}
	settlePublicationGaps(coverage, owners, priorities)
	if coverage != nil {
		for i := range coverage.Gaps {
			coverage.Gaps[i].PublicationKey = coveragePublicationKey(owners, coverage.Gaps[i])
		}
		for i := range coverage.Subchecks {
			item := &coverage.Subchecks[i]
			if issue := failures[item.PublicationKey]; issue.ID != "" && item.Status != "issue_found" && !item.partial {
				item.Status, item.Message = "issue_found", issue.Message
				item.Evidence = slices.Clone(issue.Evidence)
			}
		}
	}
	return slices.DeleteFunc(issues, func(issue Issue) bool {
		return issue.Source != "human" && (strings.TrimSpace(issue.Message) == "" ||
			issue.Status == "pending" && (priorities[issue.PublicationKey] > 0 ||
				issue.Source == "coverage" && actionable[issue.PublicationKey]))
	})
}

// issuePublicationKey 用途 对齐问题的真实原文和同一检查点的已登记范围。
// 参数 issue、coverage、owners 为当前问题、覆盖账本及可验证的对象索引。
// 返回值 唯一匹配的登记位置。未登记时仍可按同一组物理原文关联。
func issuePublicationKey(issue Issue, coverage *Coverage, owners objectEvidenceIndex) string {
	if issue.FindingType == contradictoryEvidenceFinding ||
		issue.Source == "coverage" && issue.Message == contradictoryEvidenceMessage {
		return ""
	}
	field := issuePublicationCheckpointID(issue)
	fallback := publicationKey(publicationCheckpointKey(owners, issue.RuleID, field, issue.publicationScope,
		Evidence{}, issue.Evidence))
	if field == "" || coverage == nil || len(issue.Evidence) == 0 ||
		!publicationEvidenceHasOneOwner(owners, issue.Evidence) {
		return fallback
	}
	if issue.Source == "coverage" && issue.publicationScope != "" {
		return fallback
	}
	var match string
	for _, item := range coverage.Subchecks {
		if item.PublicationKey == "" || item.RuleID != issue.RuleID ||
			item.Key != field || len(item.Evidence) == 0 ||
			!issueEvidenceMatches(issue.Evidence, item.Evidence, false) {
			continue
		}
		if match != "" && match != item.PublicationKey {
			return fallback
		}
		match = item.PublicationKey
	}
	if match != "" {
		return match
	}
	for _, gap := range coverage.Gaps {
		if gap.SubcheckRuleID != issue.RuleID || gap.SubcheckKey != field ||
			!gapMatchesPublicationLocation(gap, issue.Evidence) {
			continue
		}
		key := coveragePublicationKey(owners, gap)
		if key == "" {
			continue
		}
		if match != "" && match != key {
			return fallback
		}
		match = key
	}
	return cmp.Or(match, fallback)
}

// issuePublicationCheckpointID 用途 读取真实的核验职责并兼容旧请求的范围后缀。
// 参数 issue 为已解析的独立问题。
// 返回值 原始检查点，无检查点时沿用字段标识。
func issuePublicationCheckpointID(issue Issue) string {
	field := cmp.Or(issue.CheckKey, issue.Field)
	if issue.Field != "" && strings.HasPrefix(field, issue.RuleID+"."+issue.Field+"@") {
		return issue.Field
	}
	return field
}

// publicationEvidenceHasOneOwner 用途 检查全部引文一致归属到同一备案对象或同一原件范围。
// 参数 owners、refs 为当前对象索引和候选引文。
// 返回值 没有串对象、同名歧义或未知对象之间混用时为真。
func publicationEvidenceHasOneOwner(owners objectEvidenceIndex, refs []Evidence) bool {
	var owner string
	var material materialKey
	for _, ref := range refs {
		ref.Quote = "" // 公共字段的事实可共享，原件登记位置仍属于各自备案对象。
		next := owners.evidenceOwner(ref)
		if next == ambiguousObjectOwner || ref.AttachmentID == "" {
			return false
		}
		if material.attachmentID != "" && ref.materialKey() != material &&
			(owner == "" || next != owner) {
			return false
		}
		owner, material = next, ref.materialKey()
	}
	return material.attachmentID != ""
}

// gapMatchesPublicationLocation 用途 验证缺口记载了问题的一处实际原件位置。
// 参数 gap、refs 为已登记的缺口和问题的真实引文。
// 返回值 同一材料范围有一致的物理位置和可区分的图像区域时为真。
func gapMatchesPublicationLocation(gap CoverageGap, refs []Evidence) bool {
	place := Evidence{AttachmentID: gap.AttachmentID, FileName: gap.FileName, ScopeID: gap.ScopeID,
		Location: gap.Location, VisualRegionID: gap.visualRegion}
	if !hasPlaceholderSourceLocation(place) {
		return false
	}
	return slices.ContainsFunc(refs, func(ref Evidence) bool {
		return typedIssueAnchor(ref) == typedIssueAnchor(place)
	})
}
