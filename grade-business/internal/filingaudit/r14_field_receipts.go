package filingaudit

import (
	"slices"
	"strings"
)

// reconcileR14FieldReceipts 用途 以同一对象和原件范围的实填回执结清终审的 R14 字段待核。
// 参数 checks 为规则终态，plan 为当前材料直接生成的回执。
// 返回值 无。实填对照回到字段所属规则，未完成的技术核验保持原有状态。
func reconcileR14FieldReceipts(checks []Result, plan []AuditSubcheck) {
	settled := make(map[int]bool)
	for i := range checks {
		if checks[i].RuleID != "object_number" && checks[i].RuleID != "protection_level" {
			continue
		}
		for _, index := range reconcileR14RuleFindings(&checks[i], plan) {
			settled[index] = true
			if checks[i].RuleID == "object_number" && plan[index].Key == finalProtectionComparisonField {
				for position, proof := range plan {
					if proof.Key == filingCurrentReportLevelField && isProvenR14Receipt(proof) &&
						currentReportLevelSummaryInScope(proof.Evidence, plan[index].Evidence) {
						settled[position] = true
					}
				}
			}
		}
	}
	for index, receipt := range plan {
		if !settled[index] || receipt.Status != "checked" {
			continue
		}
		i := slices.IndexFunc(checks, func(check Result) bool { return check.RuleID == receipt.RuleID })
		if i >= 0 {
			checks[i] = mergeProvenIssues(checks[i], Result{Message: "【已核对】" + receipt.Message + "。",
				Evidence: receipt.Evidence})
		}
	}
}

// reconcileR14RuleFindings 用途 移除同范围实填回执已结清的结构化待核及其摘要。
// 参数 result 为编号或保护等级规则，plan 为本轮原件回执。
// 返回值 所结清字段的回执在计划中的位置。未处理的原始问题保留。
func reconcileR14RuleFindings(result *Result, plan []AuditSubcheck) []int {
	var settled []int
	var obsolete []string
	var remaining []reviewFinding
	for _, finding := range result.findings {
		index := scopedR14Receipt(finding, plan)
		if index < 0 {
			remaining = append(remaining, finding)
			continue
		}
		obsolete = append(obsolete, auditIssueTextKey(finding.Text))
		if !slices.Contains(settled, index) {
			settled = append(settled, index)
		}
	}
	if len(settled) == 0 {
		return nil
	}
	result.Message = removeR14FindingSummaries(result.Message, obsolete, remaining)
	result.findings = remaining
	if slices.ContainsFunc(settled, func(index int) bool { return plan[index].RuleID == result.RuleID }) {
		updateR14ReconciledStatus(result)
	}
	return settled
}

// scopedR14Receipt 用途 在有效的本地实填回执中唯一匹配同字段同对象的终态待核。
// 参数 finding 为待对账的问题，plan 为本次材料回执及其原文。
// 返回值 唯一匹配的下标。来源不明、材料范围不同或有独立问题时返回负数。
func scopedR14Receipt(finding reviewFinding, plan []AuditSubcheck) int {
	if !pendingR14FieldClaim(finding) {
		return -1
	}
	matched := -1
	for index, receipt := range plan {
		if receipt.Key != finding.Field || !isProvenR14Receipt(receipt) ||
			!currentReportLevelSummaryInScope(finding.Evidence, receipt.Evidence) ||
			!sameR14FindingObject(finding, receipt) {
			continue
		}
		if matched >= 0 {
			return -1
		}
		matched = index
	}
	return matched
}

// pendingR14FieldClaim 用途 筛选只涉及实填等级对照的结构化待核。
// 参数 finding 为模型提供的原子事项及其文字。
// 返回值 可由对应实填回执结清时为真，论证、分项及其他问题继续独立核验。
func pendingR14FieldClaim(finding reviewFinding) bool {
	if finding.ForRule != "" || finding.Text == "" ||
		(finding.Field != finalProtectionComparisonField && finding.Field != filingCurrentReportLevelField) ||
		(finding.Kind != "pending" && finding.Kind != "compare") ||
		(finding.Code != "" && finding.Code != "R14") || IsIncompleteRuleMessage(finding.Text) {
		return false
	}
	return !containsOne(comparable(finding.Text), []string{"论证", "判定依据", "确定依据", "定级依据", "专家",
		"业务信息", "系统服务", "矩阵", "表一15", "累计数量", "历史台账", "侵害客体", "侵害程度"})
}

// isProvenR14Receipt 用途 校验两个不同 R14 对照字段的正式归属和双边物理证据。
// 参数 receipt 为从当前备案表和报告计算的候选回执。
// 返回值 对照可由明确的同范围双边实填值判定时为真。
func isProvenR14Receipt(receipt AuditSubcheck) bool {
	if receipt.Key != filingCurrentReportLevelField && receipt.Key != finalProtectionComparisonField {
		return false
	}
	owner, count := "protection_level", 2
	if receipt.Key == filingCurrentReportLevelField {
		owner, count = "object_number", 3
	}
	return receipt.RuleID == owner && receipt.ScopeKey != "" && len(receipt.Evidence) == count &&
		(receipt.Status == "checked" || receipt.Status == "issue_found" && receipt.finding.Kind == "cross_defect") &&
		!slices.ContainsFunc(receipt.Evidence, func(ref Evidence) bool { return !locatedFilingCountEvidence(ref) }) &&
		sameFilingEvidenceDocument(receipt.Evidence[0], receipt.Evidence[count-2]) &&
		separateMaterialSources(receipt.Evidence[0], receipt.Evidence[count-1])
}

// sameR14FindingObject 用途 防止同一物理原件内另一个对象的意见被错误结清。
// 参数 finding 为待核事项，receipt 为已有明确对象和取值位置的回执。
// 返回值 具名对象相同，或泛称且引用命中本字段实填位置时为真。
func sameR14FindingObject(finding reviewFinding, receipt AuditSubcheck) bool {
	subject := r14NamedSubject(finding.Subject)
	if subject != "" {
		return subject == dateObjectName(receipt.finding.Subject)
	}
	return slices.ContainsFunc(finding.Evidence, func(ref Evidence) bool {
		return slices.ContainsFunc(receipt.Evidence, func(proof Evidence) bool {
			return typedIssueAnchor(ref) == typedIssueAnchor(proof)
		})
	})
}

// r14NamedSubject 用途 从事项对象标签中识别具名对象，忽略通用指代。
// 参数 text 为模型结构化待核中的对象标签。
// 返回值 已归一的实际对象名，省略或通用指代时返回空。
func r14NamedSubject(text string) string {
	subject := dateObjectName(text)
	if slices.Contains([]string{"定级对象", "本定级对象", "该定级对象", "当前定级对象", "该对象", "同一定级对象"}, subject) {
		return ""
	}
	return subject
}

// removeR14FindingSummaries 用途 去掉与已结清结构化事项同文的发布摘要。
// 参数 message 为规则原说明，obsolete 为已结清意见键，remaining 为其余结构化事项。
// 返回值 保留其他句子和共享同文但仍未结清的意见。
func removeR14FindingSummaries(message string, obsolete []string, remaining []reviewFinding) string {
	for _, finding := range remaining {
		obsolete = slices.DeleteFunc(obsolete, func(key string) bool { return key == auditIssueTextKey(finding.Text) })
	}
	var lines []string
	for _, line := range protectionMessageLines(message) {
		if slices.Contains(obsolete, auditIssueTextKey(line)) {
			continue
		}
		sentences := strings.SplitAfter(line, "。")
		kept := slices.DeleteFunc(slices.Clone(sentences), func(sentence string) bool {
			return slices.Contains(obsolete, auditIssueTextKey(sentence))
		})
		if text := strings.TrimSpace(strings.Join(kept, "")); text != "" {
			lines = append(lines, text)
		}
	}
	return strings.Join(lines, "\n")
}
