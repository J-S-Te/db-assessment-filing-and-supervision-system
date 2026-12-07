package filingaudit

// reconcileTerminalR14Summary 用途 在问题发布前用当前对象的物理等级回执替换过时取证说明。
// 参数 check 为编号规则，coverage 为本次覆盖和字段回执，docs 为当前材料。
// 返回值 无。技术缺项及独立问题按原状态存续。
func reconcileTerminalR14Summary(check *Result, coverage *Coverage, docs []Document) {
	if coverage == nil {
		return
	}
	reconcileTerminalLegacyFinalGrade(check, coverage, docs)
	actual := filingCurrentCountLevelSubchecks(docs)
	if len(actual) != 1 || actual[0].Status != "checked" {
		return
	}
	occurrences := 0
	matched := false
	for _, receipt := range coverage.Subchecks {
		if receipt.RuleID != check.RuleID || receipt.Key != filingCurrentReportLevelField {
			continue
		}
		occurrences++
		matched = receipt.Status == "checked" && receipt.ScopeKey == actual[0].ScopeKey &&
			len(receipt.Evidence) == len(actual[0].Evidence) &&
			issueEvidenceMatches(receipt.Evidence, actual[0].Evidence, true) &&
			issueEvidenceMatches(actual[0].Evidence, receipt.Evidence, true)
	}
	if occurrences != 1 || !matched || !currentReportLevelSummaryInScope(check.Evidence, actual[0].Evidence) {
		return
	}
	status, cross := check.Status, check.CrossMaterial
	clearProvenR14Summary(check, actual[0])
	if coverage.Status != "complete" {
		check.Status, check.CrossMaterial = status, cross
	}
}
