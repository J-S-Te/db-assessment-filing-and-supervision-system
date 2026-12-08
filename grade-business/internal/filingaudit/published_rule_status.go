package filingaudit

import (
	"slices"
	"strings"
)

// settleRuleSummaryStatus 用途 用已收口的原子回执决定规则摘要状态和待核首行。
// 参数 check、coverage 为规则原结论和独立收口后的覆盖账本。
// 返回值 无。独立缺陷、技术缺口及证据不足仍保留原有约束。
func settleRuleSummaryStatus(check *Result, coverage *Coverage) {
	if check.Status != "manual" || coverage == nil {
		return
	}
	settled := make(map[string]bool)
	var proof []Evidence
	var reason string
	for _, item := range coverage.Subchecks {
		if item.RuleID != check.RuleID {
			continue
		}
		if item.Status == "checked" || item.Status == "not_applicable" {
			if !item.partial {
				settled[auditIssueTextKey(item.Message)] = true
				if item.Status == "checked" {
					proof = appendUniqueTopologyEvidence(proof, item.Evidence...)
				}
				continue
			}
		}
		reason = firstRuleReason(reason, item.Message, item.Title)
	}
	for _, gap := range coverage.Gaps {
		if gap.SubcheckRuleID == check.RuleID {
			reason = firstRuleReason(reason, gap.Reason, "")
		}
	}
	for _, finding := range check.findings {
		if finding.Kind != "checked" && !settled[auditIssueTextKey(finding.Text)] {
			reason = firstRuleReason(reason, finding.Text, "")
		}
	}
	if reason != "" {
		lines := slices.DeleteFunc(protectionMessageLines(check.Message), func(line string) bool {
			return auditIssueTextKey(line) == auditIssueTextKey(reason)
		})
		check.Message = strings.Join(append([]string{"【待核实】" + reason}, lines...), "\n")
		return
	}
	if !HasDirectQuote(proof) || IsIncompleteRuleMessage(check.Message) ||
		slices.ContainsFunc(protectionMessageLines(check.Message), func(line string) bool {
			return !settled[auditIssueTextKey(line)] && !skipIssueLine(line)
		}) || slices.ContainsFunc(check.TopologyComparisons, func(pair TopologyComparison) bool {
		return pair.Status != "matched"
	}) || slices.ContainsFunc(coverage.RuleExecutions, func(entry RuleExecution) bool {
		return entry.RuleID == check.RuleID && entry.Status == "execution_failed"
	}) {
		return
	}
	check.Status = "pass"
	check.Evidence = appendUniqueTopologyEvidence(slices.Clone(check.Evidence), proof...)
	for i := range coverage.RuleExecutions {
		if coverage.RuleExecutions[i].RuleID == check.RuleID {
			coverage.RuleExecutions[i].Status = "checked"
		}
	}
}

// firstRuleReason 用途 选取第一个有业务内容的未决原因。
// 参数 current、reason、label 为当前原因、候选说明和子项名称。
// 返回值 可用于结论首行的原因或空串。
func firstRuleReason(current, reason, label string) string {
	if current != "" {
		return current
	}
	if reason = strings.TrimSpace(strings.TrimPrefix(reason, "【待核实】")); reason != "" {
		return reason
	}
	if label != "" {
		return label + "尚未核实"
	}
	return ""
}
