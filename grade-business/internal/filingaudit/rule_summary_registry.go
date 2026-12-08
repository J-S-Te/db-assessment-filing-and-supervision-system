package filingaudit

// terminalSummaryStrategy 是一个规则的终态说明/回执加工策略。
type terminalSummaryStrategy func(*Result, []AuditSubcheck, *Coverage, []Document) []AuditSubcheck

// ruleTerminalSummaryStrategies 登记终审摘要的规则专属加工；空值表示无需额外加工。
var ruleTerminalSummaryStrategies = map[string]terminalSummaryStrategy{
	"assets": func(check *Result, _ []AuditSubcheck, _ *Coverage, docs []Document) []AuditSubcheck {
		observed := check.TopologyStatus == topologyObserved && allReportTopologiesObserved(docs, *check)
		reconcileTopologySourceNotices(check, docs, observed)
		return nil
	},
	"classification_date": func(check *Result, receipts []AuditSubcheck, _ *Coverage, docs []Document) []AuditSubcheck {
		return reconcileDateTerminalSummary(check, receipts, docs)
	},
	"business_description": func(check *Result, receipts []AuditSubcheck, _ *Coverage, docs []Document) []AuditSubcheck {
		return reconcileInterconnectionTerminalSummary(check, receipts, docs)
	},
	"protection_level": reconcileTerminalCarriedGradeSummary,
	carriedDataRuleID:  reconcileTerminalCarriedGradeSummary,
	UnitInformationRuleID: func(check *Result, receipts []AuditSubcheck, _ *Coverage, docs []Document) []AuditSubcheck {
		reconcileUnitSelectionTerminalSummary(check, docs, receipts)
		reconcileTerminalFilingCredit(check, docs, receipts)
		reconcileTerminalUnitProfile(check, docs, receipts)
		return nil
	},
	"object_number": func(check *Result, _ []AuditSubcheck, coverage *Coverage, docs []Document) []AuditSubcheck {
		reconcileTerminalR14Summary(check, coverage, docs)
		return nil
	},
}

// terminalSummaryStrategyFor 用途 读取规则的终审摘要加工策略。
func terminalSummaryStrategyFor(ruleID string) terminalSummaryStrategy {
	return ruleTerminalSummaryStrategies[ruleID]
}
