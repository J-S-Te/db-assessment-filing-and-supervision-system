package filingaudit

import (
	"slices"
	"strings"
)

// reconcileTerminalCarriedGradeSummary 用途 将数据分类预审结论纳入规则摘要。
// 参数 check 为待发布规则结果，匿名参数是已有字段回执和覆盖，docs 为当前批次原件。
// 返回值 无额外待核回执，已核结果从原件直接发布。
func reconcileTerminalCarriedGradeSummary(check *Result, _ []AuditSubcheck, _ *Coverage, docs []Document) []AuditSubcheck {
	reconcileTerminalCarriedDataGrades(check, docs)
	return nil
}

// reconcileTerminalCarriedDataGrades 用途 由真实原件重算数据级别冲突和最终保护等级下限后再发布。
// 参数 check 为当前规则结果，docs 为这次审核读取的材料。
// 返回值 无。其他独立缺陷或待核事项继续保留。
func reconcileTerminalCarriedDataGrades(check *Result, docs []Document) {
	var proven []reviewFinding
	if check.RuleID == carriedDataRuleID {
		proven = localCarriedGradeConflicts(docs)
	} else {
		proven = carriedFinalGradeFindings(docs)
	}
	clearTerminalCarriedGradeClaims(check)
	if len(proven) == 0 {
		return
	}
	for _, item := range proven {
		check.findings = mergeReviewFindings(check.findings, []reviewFinding{item})
		check.Evidence = appendUniqueTopologyEvidence(check.Evidence, item.Evidence...)
		check.Message = strings.TrimSpace(check.Message + "\n【明确缺陷】" + item.Text)
		check.CrossMaterial = check.CrossMaterial || item.Kind == "cross_defect"
	}
	check.Status = "fail"
}

// clearTerminalCarriedGradeClaims 用途 清除待重新计算的级别判断和摘要，并维持独立缺陷状态。
// 参数 check 为带模型候选及本地回执的终态结果。
// 返回值 无。没有其他可验证缺陷的相关旧结论转为待核。
func clearTerminalCarriedGradeClaims(check *Result) {
	var removed []string
	check.findings = slices.DeleteFunc(slices.Clone(check.findings), func(item reviewFinding) bool {
		if terminalCarriedGradeClaim(check.RuleID, item) {
			removed = append(removed, auditIssueTextKey(item.Text))
			return true
		}
		return false
	})
	lines := protectionMessageLines(check.Message)
	remaining := slices.DeleteFunc(slices.Clone(lines), func(line string) bool {
		return slices.Contains(removed, auditIssueTextKey(line)) ||
			terminalCarriedGradeClaim(check.RuleID, reviewFinding{Text: line})
	})
	if len(removed) == 0 && len(remaining) == len(lines) {
		return
	}
	check.Message = strings.Join(remaining, "\n")
	check.CrossMaterial = slices.ContainsFunc(check.findings, func(item reviewFinding) bool {
		return item.Kind == "cross_defect"
	})
	if check.Status == "fail" && !slices.ContainsFunc(check.findings, func(item reviewFinding) bool {
		return item.Kind == "defect" || item.Kind == "cross_defect"
	}) && !slices.ContainsFunc(remaining, func(line string) bool {
		return strings.HasPrefix(line, "【明确缺陷】")
	}) {
		check.Status = "manual"
	}
}

// terminalCarriedGradeClaim 用途 识别本规则负责裁决的两项数据分级判断。
// 参数 rule 为当前规则，item 为候选发现或摘要单句。
// 返回值 只涉及表六与 R04 级别对照或基于数据分类的最终等级下限时为真。
func terminalCarriedGradeClaim(rule string, item reviewFinding) bool {
	text := comparable(item.Text)
	switch rule {
	case carriedDataRuleID:
		return item.Field == reportDataClassificationField && item.Kind == "cross_defect" ||
			strings.Contains(text, "表六") && containsOne(text, []string{"r04", "定级报告"}) &&
				containsOne(text, []string{"数据级别", "数据等级", "数据分级", "一般数据", "重要及以上数据", "重要数据", "核心数据"}) &&
				containsOne(text, []string{"不一致", "不匹配", "冲突", "矛盾", "不符"})
	case "protection_level":
		return item.Field == finalDataFloorField ||
			containsOne(text, []string{"最终安全保护等级", "最终保护等级", "最终等级"}) &&
				containsOne(text, []string{"重要及以上数据", "重要数据", "核心数据"}) &&
				containsOne(text, []string{"下限", "至少", "低于", "最低"})
	}
	return false
}
