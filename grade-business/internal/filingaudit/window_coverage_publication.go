package filingaudit

// windowDutyGap 用途 按应审义务经过的阶段返回最早的覆盖缺口。
// 参数 obligation 为同一份原件同一窗口下的规则或独立子项回执。
// 返回值 缺口原因，已完成执行与证据验证时为空。
func windowDutyGap(obligation WindowReviewObligation) string {
	switch {
	case !obligation.Planned:
		return "尚未进入审核计划"
	case !obligation.ContextSent:
		return "完整原文尚未送审"
	case !obligation.Parsed:
		return "模型未返回有效条目"
	case !obligation.Verified || obligation.Outcome == "":
		return "返回条目未通过证据核验"
	default:
		return ""
	}
}

// recordWindowDutyGaps 用途 把窗口及其独立子项的首个间断带到正式覆盖结果。
// 参数 coverage 为当前批次的覆盖记录，windows 为本次要对账的原件窗口。
// 返回值 是否发现未覆盖义务，每个缺口保留原件范围、位置及所属规则。
func recordWindowDutyGaps(coverage *Coverage, windows []WindowReviewCoverage) bool {
	incomplete := false
	for _, window := range windows {
		location := window.First
		if window.Last != "" && window.Last != window.First {
			location += " 至 " + window.Last
		}
		for _, obligation := range window.Obligations {
			if reason := windowDutyGap(obligation); reason != "" {
				incomplete = true
				coverage.recordGap(CoverageGap{
					Kind: GapKindModelIncomplete, AttachmentID: window.AttachmentID,
					FileName: window.FileName, ScopeID: window.ScopeID, Location: location, Reason: reason,
					SubcheckRuleID: obligation.RuleID, SubcheckKey: obligation.SubcheckID,
					SubcheckScopeKey: obligation.ScopeDigest,
				})
			}
		}
	}
	return incomplete
}

// blockUncoveredRulePasses 用途 阻止已审范围的结论替代尚未覆盖的独立范围。
// 参数 checks 为发布前的规则结论，coverage 为该批次独立窗口与字段的正式覆盖结果。
// 返回值 无。保留已证实缺陷和证据，把覆盖不足的规则级通过改为技术缺项。
func blockUncoveredRulePasses(checks []Result, coverage *Coverage) {
	if coverage == nil {
		return
	}
	blocked := make(map[string]bool)
	for _, gap := range coverage.Gaps {
		if gap.Kind == GapKindModelIncomplete && gap.SubcheckRuleID != "" {
			blocked[gap.SubcheckRuleID] = true
		}
	}
	for _, item := range coverage.Subchecks {
		if item.Status == "execution_failed" {
			blocked[item.RuleID] = true
		}
	}
	for i := range checks {
		check := &checks[i]
		if blocked[check.RuleID] && (check.Status == "pass" || check.Status == "not_applicable") {
			check.Status, check.Message = "manual", incompleteReviewMessage
		}
	}
	for i := range coverage.RuleExecutions {
		entry := &coverage.RuleExecutions[i]
		if blocked[entry.RuleID] && entry.Status != "issue_found" {
			entry.Status = "execution_failed"
		}
	}
}
