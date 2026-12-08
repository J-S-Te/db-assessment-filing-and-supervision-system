package filingaudit

import (
	"slices"
	"strings"
)

// ReconcileTerminalAuditSummary 用途 按本批字段与图像回执统一终态说明及问题来源。
// 参数 checks 为终态规则，coverage 为已计算的字段回执及缺口，docs 为同版材料。
// 返回值 无。保留各字段的原结论、技术缺项及未归属的独立发现。
func ReconcileTerminalAuditSummary(checks []Result, coverage *Coverage, docs []Document) {
	var receipts []AuditSubcheck
	if coverage != nil {
		reconcileTypedReportGrades(coverage, docs)
		removeSettledFieldPlaceholders(coverage)
		receipts = coverage.Subchecks
	}
	for i := range checks {
		check := &checks[i]
		removeFalseSubsystemClaims(check, docs)
		if check.RuleID == "classification_date" {
			reconcileSettledDateSummary(check, coverage, docs)
		}
		var publish []AuditSubcheck
		if strategy := terminalSummaryStrategyFor(check.RuleID); strategy != nil {
			publish = strategy(check, receipts, coverage, docs)
		}
		for _, receipt := range publish {
			publishTerminalReceipt(check, receipt)
		}
		settleTopologyVisualWarnings(check, coverage)
	}
	settleCoverageCheckpoints(coverage, materialObjectKeys(docs))
	blockUncoveredRulePasses(checks, coverage)
	for i := range checks {
		settleRuleSummaryStatus(&checks[i], coverage)
	}
}

// publishTerminalReceipt 用途 让已定位的业务待核字段以同一原文回执进入待办和规则摘要。
// 参数 check 为字段归属规则，receipt 为已核验位置及证据不足状态的原子回执。
// 返回值 无。已有同字段同引文的待核复用原记录，互不相干的观察继续保留。
func publishTerminalReceipt(check *Result, receipt AuditSubcheck) {
	if receipt.RuleID != check.RuleID || receipt.Key == "" || receipt.Status != "insufficient_evidence" ||
		strings.TrimSpace(receipt.Message) == "" || !hasTerminalReceiptProof(receipt) {
		return
	}
	index := slices.IndexFunc(check.findings, func(finding reviewFinding) bool {
		return terminalFindingMatchesReceipt(finding, receipt)
	})
	if index < 0 {
		check.findings = append(slices.Clone(check.findings), reviewFinding{
			Kind: "pending", Source: "local_rules", Field: receipt.Key,
			Text: receipt.Message, Evidence: slices.Clone(receipt.Evidence),
		})
		appendTerminalReceiptLine(check, receipt.Message)
	} else {
		check.findings = slices.Clone(check.findings)
		finding := &check.findings[index]
		finding.Evidence = appendUniqueTopologyEvidence(slices.Clone(finding.Evidence), receipt.Evidence...)
		appendTerminalReceiptLine(check, finding.Text)
	}
	check.Evidence = appendUniqueTopologyEvidence(slices.Clone(check.Evidence), receipt.Evidence...)
}

// hasTerminalReceiptProof 用途 判断字段是否包含可随业务待核发布的实际原文或图像观察。
// 参数 receipt 为已核验的字段回执及附带依据。
// 返回值 至少一条原文具有材料与位置，且不是单纯图像位置时为真。
func hasTerminalReceiptProof(receipt AuditSubcheck) bool {
	return slices.ContainsFunc(receipt.Evidence, func(ref Evidence) bool {
		return ref.AttachmentID != "" && ref.Location != "" && strings.TrimSpace(ref.Quote) != "" &&
			(ref.Kind == "" || ref.Kind == "image")
	})
}

// terminalFindingMatchesReceipt 用途 确认现有待办引用的是同字段的原件范围。
// 参数 finding 为规则当前待办，receipt 为字段回执。
// 返回值 有至少一条可比原文且既有引文均属于该回执时为真。
func terminalFindingMatchesReceipt(finding reviewFinding, receipt AuditSubcheck) bool {
	return finding.Field == receipt.Key && finding.ForRule == "" && len(finding.Evidence) != 0 &&
		(finding.Kind == "pending" || finding.Kind == "compare") &&
		!slices.ContainsFunc(finding.Evidence, func(ref Evidence) bool {
			return !issueTextCites(receipt.Evidence, ref)
		})
}

// appendTerminalReceiptLine 用途 为缺少对应行的规则摘要附上已发布的业务待核说明。
// 参数 check 为终态规则，message 为已经绑定原件的待核事项。
// 返回值 无。保留原有其他结论并避免重复加入同一句。
func appendTerminalReceiptLine(check *Result, message string) {
	key := auditIssueTextKey(message)
	if slices.ContainsFunc(protectionMessageLines(check.Message), func(line string) bool {
		return auditIssueTextKey(line) == key
	}) {
		return
	}
	check.Message = strings.TrimSpace(check.Message + "\n【待核实】" + message)
}
