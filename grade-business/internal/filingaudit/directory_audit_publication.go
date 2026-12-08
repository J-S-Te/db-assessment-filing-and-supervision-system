package filingaudit

import (
	"slices"
	"strings"
)

const legacyDirectoryHistoryPending = "累计总数待人工核实，请核对本单位已备案通过的历史对象及本次对象"

// ApplyDirectoryAuditReceipts 用途 将本机单位档案的独立待核与已核历史结论带入规则摘要。
// 参数 checks 为待发布规则，plan 为本次原件和已授权名录查询生成的回执。
// 返回值 无。只替换由唯一同范围回执覆盖的旧累计待核，保留其他问题。
func ApplyDirectoryAuditReceipts(checks []Result, plan []AuditSubcheck) {
	var history []AuditSubcheck
	for _, receipt := range plan {
		if !strings.HasPrefix(receipt.Key, "filing_directory_") {
			continue
		}
		if receipt.Key == directoryAuditHistoryField {
			history = append(history, receipt)
			continue
		}
		if index := slices.IndexFunc(checks, func(check Result) bool { return check.RuleID == receipt.RuleID }); index >= 0 {
			publishTerminalReceipt(&checks[index], receipt)
		}
	}
	if len(history) == 1 {
		if index := slices.IndexFunc(checks, func(check Result) bool { return check.RuleID == "object_number" }); index >= 0 {
			reconcileDirectoryHistory(&checks[index], history[0])
		}
	} else {
		for _, receipt := range history {
			if index := slices.IndexFunc(checks, func(check Result) bool { return check.RuleID == "object_number" }); index >= 0 {
				publishTerminalReceipt(&checks[index], receipt)
			}
		}
	}
}

// reconcileDirectoryHistory 用途 用同份原件的唯一累计核验更新旧式历史待核。
// 参数 check 为预审对象规则，receipt 为已定位的表一数量和已批准历史的核验。
// 返回值 无。属于其他字段的人工意见和独立确认问题继续保留。
func reconcileDirectoryHistory(check *Result, receipt AuditSubcheck) {
	if len(receipt.Evidence) < 2 || !hasTerminalReceiptProof(receipt) {
		publishTerminalReceipt(check, receipt)
		return
	}
	key := auditIssueTextKey(legacyDirectoryHistoryPending)
	legacy := func(text string) bool { return auditIssueTextKey(text) == key }
	protected := false
	check.findings = slices.DeleteFunc(slices.Clone(check.findings), func(finding reviewFinding) bool {
		if !legacy(finding.Text) {
			return false
		}
		provenanceMatches := len(finding.Evidence) == 0 || currentReportLevelSummaryInScope(finding.Evidence, receipt.Evidence)
		settled := (finding.Kind == "pending" || finding.Kind == "compare") && provenanceMatches
		protected = protected || !settled
		return settled
	})
	if !protected {
		check.Message = strings.Join(slices.DeleteFunc(protectionMessageLines(check.Message), legacy), "\n")
	}
	switch receipt.Status {
	case "checked":
		*check = mergeProvenIssues(*check, Result{Message: "【已核对】" + receipt.Message + "。", Evidence: receipt.Evidence})
		updateR14ReconciledStatus(check)
	case "insufficient_evidence":
		publishTerminalReceipt(check, receipt)
	}
}
