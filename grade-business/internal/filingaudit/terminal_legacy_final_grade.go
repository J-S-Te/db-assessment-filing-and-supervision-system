package filingaudit

import (
	"regexp"
	"slices"
	"strings"
)

const legacyFormFinalGradePhrase = `(?:备案表)?表三(?:第?0?3(?:项|栏)?)?(?:的)?` +
	`(?:最终(?:安全)?(?:保护)?等级|定级对象安全保护等级)(?:实填值|实填格|实填|值)?`

var legacyMissingFormFinalGrade = regexp.MustCompile(
	`^(?:` + legacyFormFinalGradePhrase + r14SummaryMissing + `|` +
		r14SummaryMissing + legacyFormFinalGradePhrase + `)$`)
var legacyPendingFormFinalGrade = regexp.MustCompile(
	`^(?:仍|尚)?(?:待|需|请)(?:人工)?(?:核实|核对|确认|比对)` + legacyFormFinalGradePhrase + `$`)
var legacyUnableToCompareFormFinalGrade = regexp.MustCompile(
	`^无法(?:与|同)(?:定级)?报告r14(?:结论表)?(?:的)?(?:最终(?:安全)?(?:保护)?等级(?:为)?)?` +
		`(第[一二三四五1-5]级)?(?:核对|比对|比较)$`)

// reconcileTerminalLegacyFinalGrade 用途 以旧版表三实填回执清理错挂编号规则的过期缺填说明。
// 参数 check、coverage、docs 为待发布规则、当前覆盖台账及同批原件。
// 返回值 无。表一14和编号规则的独立问题及执行状态均继续保留。
func reconcileTerminalLegacyFinalGrade(check *Result, coverage *Coverage, docs []Document) {
	actual, ok := legacyFinalProtectionReceipt(docs)
	if !ok || !publishedLegacyFinalGrade(actual, coverage.Subchecks) ||
		!currentReportLevelSummaryInScope(check.Evidence, actual.Evidence) {
		return
	}
	reportGrade := levelValue(actual.Evidence[1].Quote)
	if reportGrade == "" {
		return
	}
	matches := func(text string) bool { return settledLegacyFormFinalGrade(text, reportGrade) }
	var obsolete []string
	check.findings = slices.DeleteFunc(slices.Clone(check.findings), func(finding reviewFinding) bool {
		if !legacyFormFinalFindingInScope(finding, actual) || !matches(finding.Text) {
			return false
		}
		obsolete = append(obsolete, auditIssueTextKey(finding.Text))
		return true
	})
	for _, line := range protectionMessageLines(check.Message) {
		for _, sentence := range strings.SplitAfter(line, "。") {
			if matches(sentence) {
				obsolete = append(obsolete, auditIssueTextKey(sentence))
			}
		}
	}
	if len(obsolete) != 0 {
		check.Message = removeR14FindingSummaries(check.Message, obsolete, check.findings)
	}
}

// publishedLegacyFinalGrade 用途 检查终态仍存在与本批原件同位置、同状态的唯一最终等级回执。
// 参数 actual 为重新从原件取得的证明，receipts 为本次发布的字段台账。
// 返回值 原有回执存在且与同对象双侧实填证据一致时为真。
func publishedLegacyFinalGrade(actual AuditSubcheck, receipts []AuditSubcheck) bool {
	found := false
	for _, item := range receipts {
		if item.Key != actual.Key || item.RuleID != actual.RuleID {
			continue
		}
		if found || item.ScopeKey != actual.ScopeKey || item.Status != actual.Status ||
			len(item.Evidence) != len(actual.Evidence) || !issueEvidenceMatches(item.Evidence, actual.Evidence, true) {
			return false
		}
		found = true
	}
	return found
}

// legacyFormFinalFindingInScope 用途 防止清理他人意见、异对象或独立字段的结构化结果。
// 参数 finding 为候选待核事项，receipt 为本案当前同对象的最终等级实填回执。
// 返回值 只允许同字段、同主体和同来源范围的机器待核参与归并。
func legacyFormFinalFindingInScope(finding reviewFinding, receipt AuditSubcheck) bool {
	subject := r14NamedSubject(finding.Subject)
	return finding.Source != "human" && finding.ForRule == "" && finding.TerminalIdentity == "" &&
		(finding.Kind == "pending" || finding.Kind == "compare") &&
		(finding.Code == "" || finding.Code == "R14") &&
		(finding.Field == "" || finding.Field == finalProtectionComparisonField) &&
		(subject == "" || subject == dateObjectName(receipt.finding.Subject)) &&
		(len(finding.Evidence) == 0 || currentReportLevelSummaryInScope(finding.Evidence, receipt.Evidence))
}

// settledLegacyFormFinalGrade 用途 识别仅声称表三03未填并需再次比较的旧机器摘要。
// 参数 text 为一条完整说明，reportGrade 为同报告实际R14等级。
// 返回值 全句只重复已获证的缺填事项时为真，真实不同值和独立论证继续保留。
func settledLegacyFormFinalGrade(text, reportGrade string) bool {
	clauses := strings.FieldsFunc(text, func(r rune) bool { return strings.ContainsRune("，,。！？", r) })
	if len(clauses) == 0 || !legacyMissingFormFinalGrade.MatchString(auditIssueTextKey(clauses[0])) {
		return false
	}
	for _, clause := range clauses[1:] {
		key := auditIssueTextKey(clause)
		if key == "" || legacyPendingFormFinalGrade.MatchString(key) {
			continue
		}
		other := legacyUnableToCompareFormFinalGrade.FindStringSubmatch(key)
		if other == nil || other[1] != "" && levelValue(other[1]) != reportGrade {
			return false
		}
	}
	return true
}
