package filingaudit

import (
	"slices"
	"strings"
)

// ApplyVisualRecheck 用途 发布一个获准裁切的新证据，仅关闭命中的图像缺口。
// 参数 checks、coverage、issues 为原批次的结论、覆盖和逐条问题，target、result 为补审范围及新证据。
// 返回值 保留原有问题标识的结果，以及是否成功关闭目标图像覆盖。
func ApplyVisualRecheck(checks []Result, coverage *Coverage, issues []Issue,
	target VisualRecheckTarget, result VisualRecheckResult,
) ([]Issue, bool) {
	index := slices.IndexFunc(checks, func(check Result) bool { return check.RuleID == "assets" })
	if index < 0 || coverage == nil || !target.matchesEvidence(result.Observation) ||
		!topologyImageObservation(result.Observation) || !slices.ContainsFunc(coverage.Gaps, target.MatchesGap) {
		return issues, false
	}
	check := &checks[index]
	if slices.ContainsFunc(check.Evidence, func(ref Evidence) bool {
		return target.matchesEvidence(ref) && ref.VisualRegionID != "" &&
			ref.VisualRegionID != result.Observation.VisualRegionID
	}) {
		return issues, false
	}

	coverage.Gaps = slices.DeleteFunc(slices.Clone(coverage.Gaps), target.MatchesGap)
	if len(coverage.Gaps) == 0 {
		coverage.Status = "complete"
	}
	check.Evidence = appendUniqueTopologyEvidence(check.Evidence, redactEvidence(result.Observation))
	updateRecheckedTopologyStatus(check, coverage.Gaps)
	issues = removeRecheckedVisualIssues(issues, target, result.Observation)
	newIssues := mergeRecheckedAssets(check, result)
	if !result.Compared && !slices.ContainsFunc(newIssues, func(issue Issue) bool { return issue.Status == "pending" }) {
		newIssues = append(newIssues, RedactIssue(IdentifyIssue(Issue{
			RuleID: "assets", Field: "topology_visual_comparison_pending", Kind: "pending",
			Status: "pending", Source: "local_rules",
			Message:  "此处已有图像观察，设备图文关系仍缺少可独立核验的双边证据。",
			Evidence: []Evidence{result.Observation},
		})))
	}
	if check.Status == "pass" && slices.ContainsFunc(newIssues, func(issue Issue) bool { return issue.Status == "pending" }) {
		check.Status = "manual"
	}
	execution := ruleExecutions([]Rule{{ID: "assets"}}, []Result{*check})[0].Status
	for i := range coverage.RuleExecutions {
		if coverage.RuleExecutions[i].RuleID == "assets" {
			coverage.RuleExecutions[i].Status = execution
		}
	}
	for _, issue := range newIssues {
		if !slices.ContainsFunc(issues, func(prior Issue) bool { return prior.ID == issue.ID }) {
			issues = append(issues, issue)
		}
	}
	return issues, true
}

// updateRecheckedTopologyStatus 用途 更新资产项图像标记并清除已经证实过时的通用提示。
// 参数 check 为原资产规则和新证据，gaps 为本批尚未覆盖的范围。
// 返回值 无。还有其他图像定位待核时保留部分覆盖。
func updateRecheckedTopologyStatus(check *Result, gaps []CoverageGap) {
	for _, ref := range check.Evidence {
		if ref.Kind == "image_location" &&
			!slices.ContainsFunc(check.Evidence, func(observed Evidence) bool {
				return topologyImageObservation(observed) && observed.materialKey() == ref.materialKey() &&
					visualLocationIncludes(ref.Location, observed.Location) &&
					(ref.VisualRegionID == "" || ref.VisualRegionID == observed.VisualRegionID)
			}) {
			check.TopologyStatus = topologyPartial
			return
		}
	}
	if slices.ContainsFunc(gaps, func(gap CoverageGap) bool {
		return strings.Contains(gap.Location, " · assets 图像区域 (") ||
			strings.Contains(gap.Reason, "拓扑") || gap.Reason == approvedImageCoverageReason
	}) {
		check.TopologyStatus = topologyPartial
		return
	}
	check.TopologyStatus = topologyObserved
	clearStaleTopologyNotices(check, nil, true)
}

// removeRecheckedVisualIssues 用途 只删除能绑定到已补审裁切的旧图像缺口提示。
// 参数 issues、target、observed 为原问题、确切缺口及完整的新观察。
// 返回值 保留其他待核事项、确认缺陷和原问题标识的列表。
func removeRecheckedVisualIssues(issues []Issue, target VisualRecheckTarget, observed Evidence) []Issue {
	preserved := make([]Issue, 0, len(issues))
	for _, issue := range issues {
		eligible := issue.Status == "pending" && (issue.Source == "coverage" &&
			issue.Message == approvedImageCoverageReason || issue.RuleID == "assets" &&
			staleTopologyNotice(issue.Message))
		if eligible && len(issue.Evidence) == 1 && target.matchesEvidence(issue.Evidence[0]) &&
			(issue.Evidence[0].VisualRegionID == "" || issue.Evidence[0].VisualRegionID == observed.VisualRegionID) {
			continue
		}
		preserved = append(preserved, issue)
	}
	return preserved
}

// mergeRecheckedAssets 用途 合并获得真实图文双证的资产事项，保留原规则其他结论。
// 参数 check、result 为前序资产规则和本图新取得的核对。
// 返回值 新发现的独立问题，只有同一设备同一裁切的图文双证可形成确认缺陷。
func mergeRecheckedAssets(check *Result, result VisualRecheckResult) []Issue {
	if result.Assets == nil {
		return nil
	}
	rechecked := Result{RuleID: "assets", Status: "pass"}
	for _, finding := range result.Assets.findings {
		refs := recheckedAssetEvidence(finding, result.Observation)
		if len(refs) == 0 {
			continue
		}
		finding.Evidence = refs
		rechecked.findings = append(rechecked.findings, finding)
		if finding.Kind == "defect" {
			check.Status, rechecked.Status = "fail", "fail"
			if !strings.Contains(check.Message, finding.Text) {
				check.Message = strings.TrimSpace(check.Message + "\n" + finding.Text)
			}
		}
	}
	publishTopologyComparisons(&rechecked)
	for _, item := range rechecked.TopologyComparisons {
		if !slices.ContainsFunc(check.TopologyComparisons, func(prior TopologyComparison) bool {
			return prior.Subject == item.Subject && prior.Status == item.Status &&
				prior.Message == item.Message && slices.EqualFunc(prior.Evidence, item.Evidence, sameEvidenceReference)
		}) {
			check.TopologyComparisons = append(check.TopologyComparisons, item)
		}
	}
	check.Evidence = appendUniqueTopologyEvidence(check.Evidence, rechecked.Evidence...)
	return AuditIssues([]Result{rechecked}, nil)
}

// recheckedAssetEvidence 用途 仅保留本次实际裁切对应的逐设备图文或待核证据。
// 参数 finding、observation 为核验后事项和当前裁切的完整观察。
// 返回值 能归属到该图的合格证据，已有业务结论仍需同设备双证。
func recheckedAssetEvidence(finding reviewFinding, observation Evidence) []Evidence {
	if !strings.HasPrefix(finding.Field, "topology_asset_") {
		return nil
	}
	refs := finding.Evidence
	switch finding.Kind {
	case "checked", "defect":
		refs = pairedTopologyAssetEvidence(refs, finding.Subject)
	case "pending", "compare":
		refs = slices.DeleteFunc(slices.Clone(refs), func(ref Evidence) bool {
			return ref.materialKey() != observation.materialKey()
		})
	default:
		return nil
	}
	if !slices.ContainsFunc(refs, func(ref Evidence) bool { return sameTopologyObservation(ref, observation) }) {
		return nil
	}
	return refs
}
