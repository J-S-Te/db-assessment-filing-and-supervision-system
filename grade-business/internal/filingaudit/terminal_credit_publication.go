package filingaudit

import (
	"regexp"
	"slices"
	"strings"
)

var terminalCreditSubject = regexp.MustCompile(
	`^(?:备案表)?(?:表一(?:02)?)?(?:单位)?(?:统一社会)?信用代码(?:实填|填报|填写|填)?(?:为)?$|^信用代码表一02(?:实填|填报|填写|填)?(?:为)?$`)
var terminalCreditComparisonHeading = regexp.MustCompile(
	`^(?:单位)?(?:统一社会)?信用代码(?:与|和)(?:本地)?单位名录不一致备案表实填$`)
var terminalCreditMismatchTerms = regexp.MustCompile(`(?:逐位)?(?:不一致|不相符|不符|不同)`)
var terminalCreditFollowupTerms = regexp.MustCompile(
	`^(?:且|并|两值|代码|现有|差异|较大|材料|提供|未|没有|登记查询值|登记查询结果|登记依据|登记结果|外部|缺|` +
		`登记信息|根据|无法|需|需要|请|确认|核实|核对|同一|正确值|正确|真实|待|究竟|哪一方|哪一个|哪一值|为|以|` +
		`准|法人|信用代码|统一社会信用代码|代码|后|进行|同步|统一|更正|修改|对应|记录|相关|有效|该)+$`)

const terminalCreditEvidence = `(?:(?:有效|可核实|一致|相符|权威)?(?:法人|单位)?(?:登记|名录|代码)?` +
	`(?:来源|依据|佐证|凭证|证明)|(?:更正|修改|修订)(?:说明|依据|凭证))`

var terminalCreditEvidenceRequest = regexp.MustCompile(
	`^(?:尚|仍|还|并|且)?(?:缺少?|缺乏|未见|未提供|需(?:要)?(?:核实|补充)|请(?:补充|提供|提交))` +
		terminalCreditEvidence + `(?:(?:或|及|和|与)` + terminalCreditEvidence + `)*$`)
var terminalCreditDirectoryAdvice = regexp.MustCompile(
	`^(?:如|若|如果)(?:本地|当前|单位|系统)?名录(?:有误|错误|不准确)(?:请|需|应)?` +
		`(?:提交|补充|提供)(?:名录)?(?:更正|修改|修订)(?:说明|依据|凭证)$`)

var terminalCreditNamedDirectory = regexp.MustCompile(`名录[[:space:]]*[“"「『]([^”"」』]+)[”"」』]`)

// reconcileTerminalFilingCredit 用途 用同一实填值格和目录值回执发布唯一的信用代码差异。
// 参数 check 为单位信息结果，docs 为原件，receipts 为本次审核的确定性字段回执。
// 返回值 无。其他原件、独立核对事项与人工意见不参与收拢。
func reconcileTerminalFilingCredit(check *Result, docs []Document, receipts []AuditSubcheck) {
	doc, ok := issueReviewDocument(docs, form)
	if !ok || len(filingSubcheckTables(doc, 1)) != 1 {
		return
	}
	receipt, values := currentCreditDiscrepancy(doc, receipts)
	if receipt.Key == "" {
		return
	}
	name := unitSelectionNameOnForm(doc)
	if !unitSelectionNameVerified(name, receipts) {
		name = identityFieldReading{}
	}
	heading := terminalCreditHeading(doc, receipt.Evidence[0])
	object := terminalCreditObjectSubject(doc, docs, receipts)
	reconcileTerminalCreditClaims(check, receipt, values, name, object, heading)
}

// currentCreditDiscrepancy 用途 校验审批回执明确引用了本案表一02的真实实填代码。
// 参数 doc 为唯一备案表，receipts 为按原件核对得到的字段结果。
// 返回值 可信差异回执和双方实际值，无唯一同一值格时返回空。
func currentCreditDiscrepancy(doc Document, receipts []AuditSubcheck) (AuditSubcheck, issueCreditDifference) {
	readings := identityFieldReadings(doc, filingUnitCreditSpec)
	if len(readings) != 1 || len(readings[0].evidence) != 1 {
		return AuditSubcheck{}, issueCreditDifference{}
	}
	var found AuditSubcheck
	for _, receipt := range receipts {
		if receipt.RuleID != UnitInformationRuleID || receipt.Key != unitCreditField {
			continue
		}
		if found.Key != "" || receipt.Status != "issue_found" ||
			len(receipt.Evidence) != 1 || !issueEvidenceMatches(receipt.Evidence, readings[0].evidence, true) {
			return AuditSubcheck{}, issueCreditDifference{}
		}
		found = receipt
	}
	values := terminalCreditClaimValues(found.Message, found.Evidence)
	if values.actual == "" || filingCreditCodeValue(readings[0].text) != values.actual {
		return AuditSubcheck{}, issueCreditDifference{}
	}
	return found, values
}

// reconcileTerminalCreditClaims 用途 从说明与结构化结果归并同一已证实的信用代码事实。
// 参数 check 为单位规则，receipt、values 为本地核对结果和双方值。
// name、object、heading 为同表已核法人、同一对象名称和同行题签。
// 返回值 无。只有使用同值格、同名录值的单一差异会被本地回执替代。
func reconcileTerminalCreditClaims(check *Result, receipt AuditSubcheck, values issueCreditDifference,
	name identityFieldReading, object string, heading Evidence,
) {
	proof := receipt.Evidence[0]
	verifiedSubject := name.text != "" || object != ""
	sameClaim := func(text string, refs []Evidence, allowEvidenceRequest bool) bool {
		return terminalCreditClaimValues(text, receipt.Evidence) == values &&
			terminalCreditClaimScope(refs, proof, name, heading) &&
			terminalCreditDirectoryInScope(text, name.text, values.directory) &&
			terminalCreditOnlyMismatch(text, allowEvidenceRequest)
	}
	var folded []string
	check.findings = slices.DeleteFunc(slices.Clone(check.findings), func(finding reviewFinding) bool {
		if !terminalCreditFindingInScope(finding, receipt.Key, name, object) {
			return false
		}
		typed := finding.Field == receipt.Key
		text := finding.Text
		if typed && !strings.Contains(text, "信用代码") {
			text = "信用代码 " + text
		}
		redundant := sameClaim(text, finding.Evidence, verifiedSubject && typed)
		if redundant {
			folded = append(folded, auditIssueTextKey(finding.Text))
		}
		return redundant
	})
	reconcileTerminalCreditSummary(check, verifiedSubject, folded, func(line string) bool {
		return sameClaim(line, issueEvidence(check.Evidence, line, false), verifiedSubject)
	})
	publishTerminalCreditClaim(check, receipt, values)
}

// terminalCreditDirectoryInScope 用途 核对摘要明示的名录主体是否属于本次信用代码差异。
// 参数 text 为核验说明，name 为已核法人名，directory 为当前名录代码。
// 返回值 未明示其他名录主体，或所引内容确为当前法人名或名录代码时为真。
func terminalCreditDirectoryInScope(text, name, directory string) bool {
	for _, match := range terminalCreditNamedDirectory.FindAllStringSubmatch(text, -1) {
		label := match[1]
		if comparable(label) != comparable(name) && filingCreditCodeValue(label) != directory {
			return false
		}
	}
	return true
}

// terminalCreditFindingInScope 用途 检查当前机器意见是否可归入表一02的本案字段。
// 参数 finding、field 为候选事项和信用代码字段，name、object 是已核法人和对象。
// 返回值 仅当前范围、同字段且可参与终态对账的意见返回真。
func terminalCreditFindingInScope(finding reviewFinding, field string, name identityFieldReading, object string) bool {
	currentSubject := terminalUnitSubjectMatches(finding.Subject, name) ||
		(object != "" && comparable(finding.Subject) == object)
	return currentSubject && finding.Source != "human" && finding.ForRule == "" && finding.TerminalIdentity == "" &&
		(finding.Kind == "defect" || finding.Kind == "pending" || finding.Kind == "compare") &&
		(finding.Field == "" || finding.Field == field)
}

// reconcileTerminalCreditSummary 用途 把同一信用代码差异及无歧义的补正提示收回主卡。
// 参数 check 为终态单位结果，verifiedSubject 表示有同法人或同对象凭据。
// folded 为已归并的结构化意见文本，sameClaim 核对摘要是否重复。
// 返回值 无。保护结构化异议及其他名录事项，不消除有独立事实的摘要。
func reconcileTerminalCreditSummary(check *Result, verifiedSubject bool, folded []string, sameClaim func(string) bool) {
	lines := protectionMessageLines(check.Message)
	competing := slices.ContainsFunc(check.findings, func(finding reviewFinding) bool {
		return finding.Field == unitCreditField || strings.Contains(finding.Text, "名录")
	})
	remaining := slices.DeleteFunc(lines, func(line string) bool {
		key := auditIssueTextKey(line)
		if slices.Contains(folded, key) {
			return true
		}
		protected := slices.ContainsFunc(check.findings, func(finding reviewFinding) bool {
			return auditIssueTextKey(finding.Text) == key
		})
		return !protected && sameClaim(line)
	})
	competing = competing || slices.ContainsFunc(remaining, func(line string) bool {
		return !skipIssueLine(line) && strings.Contains(line, "名录") &&
			!terminalCreditDirectoryAdvice.MatchString(auditIssueTextKey(line))
	})
	if verifiedSubject && !competing {
		remaining = slices.DeleteFunc(remaining, func(line string) bool {
			return terminalCreditDirectoryAdvice.MatchString(auditIssueTextKey(line))
		})
	}
	check.Message = strings.Join(remaining, "\n")
}

// publishTerminalCreditClaim 用途 将当前名录的一项确证差异以独立指纹记录。
// 参数 check 为终态规则，receipt 为同表02回执，values 为真实表内和名录值。
// 返回值 无。位置相同、名录值不同的旧意见不会替代当前回执。
func publishTerminalCreditClaim(check *Result, receipt AuditSubcheck, values issueCreditDifference) {
	message := "统一社会信用代码与单位名录不一致（备案表实填 " + values.actual +
		"，单位名录 " + values.directory + "）。请根据有效登记信息核实正确代码后更正对应记录。"
	if slices.ContainsFunc(check.findings, func(finding reviewFinding) bool {
		return finding.Source == "local_rules" && finding.Field == receipt.Key &&
			finding.Text == message && issueEvidenceMatches(finding.Evidence, receipt.Evidence, true)
	}) {
		return
	}
	if check.Status != "fail" {
		check.findings = preservePendingFieldIssues(*check)
		check.Status = "fail"
	}
	check.findings = append(check.findings, reviewFinding{Kind: "defect", Field: receipt.Key,
		Place: receipt.Title, Source: "local_rules", Text: message, Evidence: receipt.Evidence})
	check.Evidence = appendUniqueTopologyEvidence(slices.Clone(check.Evidence), receipt.Evidence...)
	summary := "【明确缺陷】" + message
	if !slices.Contains(protectionMessageLines(check.Message), summary) {
		check.Message = strings.TrimSpace(check.Message + "\n" + summary)
	}
}

// terminalCreditClaimValues 用途 复用现有代码差异识别，取得明确标注双方来源的两个值。
// 参数 text 为可能描述代码差异的说明，proof 为本地已核验代码格。
// 返回值 值与相应来源，语义不足时为零值。
func terminalCreditClaimValues(text string, proof []Evidence) issueCreditDifference {
	values, _ := issueCreditMismatch(Issue{RuleID: UnitInformationRuleID, Kind: "defect", Status: "confirmed",
		Field: unitCreditField, Message: text, Evidence: proof})
	return values
}

// terminalCreditClaimScope 用途 校验唯一差异的实际代码格和允许引用的同法人背景。
// 参数 refs 为事项证据，proof 为表一02真实值格，name、heading 为同份表已核名称和同行题签。
// 返回值 证据含代码格且无其他主体或独立原件证据时为真。
func terminalCreditClaimScope(refs []Evidence, proof Evidence, name identityFieldReading, heading Evidence) bool {
	found := false
	for _, ref := range refs {
		if issueTextCites([]Evidence{ref}, proof) || citesTerminalCreditHeading(ref, heading, proof) {
			found = true
			continue
		}
		if !issueTextCites(name.evidence, ref) {
			return false
		}
	}
	return found
}

// terminalCreditOnlyMismatch 用途 保留在代码差异后附带独立事实或规则义务的意见。
// 参数 text 为同时引用表内及目录代码的说明，allowEvidenceRequest 表示已有匹配的结构化字段及归属。
// 返回值 仅陈述差异或补充如何核实正确代码时为真。
func terminalCreditOnlyMismatch(text string, allowEvidenceRequest bool) bool {
	codes := issueCreditCode.FindAllStringIndex(text, 3)
	if len(codes) != 2 {
		return false
	}
	heading := auditIssueTextKey(text[:codes[0][0]])
	rest := text[codes[1][1]:]
	if !terminalCreditComparisonHeading.MatchString(heading) {
		mismatch := terminalCreditMismatchTerms.FindStringIndex(rest)
		if !terminalCreditSubject.MatchString(heading) || mismatch == nil {
			return false
		}
		rest = rest[mismatch[1]:]
	}
	tail := comparable(rest)
	if tail == "" || terminalCreditFollowupTerms.MatchString(tail) {
		return true
	}
	if !allowEvidenceRequest {
		return false
	}
	clauses := strings.FieldsFunc(rest, func(r rune) bool {
		return strings.ContainsRune("，,。；;！？!?", r)
	})
	return len(clauses) != 0 && !slices.ContainsFunc(clauses, func(clause string) bool {
		key := comparable(clause)
		return key != "" && !terminalCreditEvidenceRequest.MatchString(key)
	})
}
