package filingaudit

import (
	"regexp"
	"slices"
	"strings"
)

var postcodeMissing = regexp.MustCompile(
	`^(?:备案表)?表一04(?:邮政编码|邮编)(?:(?:在|从)?(?:本件|本轮|本次|当前)?(?:摘录|原文|资料)(?:中|内)?)?` +
		`(?:未见|未读到|未定位到|没有|缺少|未填(?:写)?)(?:实填值|实填|填报值|填写内容)?` +
		`(?:(?:需|请|待)(?:核对|核实|确认)(?:是否)?(?:已)?填写)?$`)
var postcodeFillingAdvice = regexp.MustCompile(`^(?:请|需)?补(?:填|充)(?:表一04)?(?:邮政编码|邮编)$`)
var leadFieldPrefix = regexp.MustCompile(`^(?:备案表)?表一06单位负责人`)
var leadTitlePrefix = regexp.MustCompile(`^(?:职务职称|职务|职称)`)
var leadResponsibilityGap = regexp.MustCompile(
	`^(?:是否|能否)(?:为|是)?(?:本单位|该单位)?(?:分管|负责)网络安全(?:工作)?(?:的)?(?:领导|负责人)` +
		`(?:尚|还)?(?:缺少|缺乏|不足|未见)(?:相应|相关|独立)?(?:佐证|证明|依据)(?:材料|文件)?$`)
var leadResponsibilityAdvice = regexp.MustCompile(
	`^(?:请|需)?(?:提供|补充)(?:网络安全)?分管(?:文件|依据|佐证)(?:并)?(?:核对|确认|核实)?(?:单位负责人|其职责)?$`)

// reconcileTerminalUnitProfile 用途 按已核物理栏处理邮编实填和负责人分管职责的待核。
// 参数 check 为单位规则，docs 为同批原件，receipts 为本批实际实填回执。
// 返回值 无。缺少真实物理字段、异法人及有独立证据的意见不参与替换。
func reconcileTerminalUnitProfile(check *Result, docs []Document, receipts []AuditSubcheck) {
	doc, ok := issueReviewDocument(docs, form)
	if !ok {
		return
	}
	name := unitSelectionNameOnForm(doc)
	for _, actual := range planFilingUnitProfileSubchecks(doc) {
		if !hasCurrentUnitProfileReceipt(actual, receipts) {
			continue
		}
		switch actual.Key {
		case unitPostcodeField:
			matches := func(text string) bool {
				return postcodeMissing.MatchString(text) || postcodeFillingAdvice.MatchString(text)
			}
			if foldTerminalUnitProfile(check, actual, name, matches, postcodeFillingAdvice.MatchString) {
				appendVerifiedPostcodeSummary(check, actual)
			}
		case unitLeadIdentityField:
			if !unitSelectionNameVerified(name, receipts) {
				continue
			}
			matches := func(text string) bool { return isCurrentUnitLeadGap(text, actual.Evidence) }
			if foldTerminalUnitProfile(check, actual, name, matches, leadResponsibilityAdvice.MatchString) {
				publishUnitLeadResponsibility(check, actual)
			}
		}
	}
	discardUnitDraftMarker(check, doc)
}

// discardUnitDraftMarker 用途 移除已发布单位规则中的纯填写框架标记。
// 参数 check 为终态单位信息规则，doc 为本案唯一备案表。
// 返回值 无。只处理独立标记行，保留具体填写建议、原文和结构化事项。
func discardUnitDraftMarker(check *Result, doc Document) {
	const marker = "填写框架，需确认后使用"
	canonical := slices.ContainsFunc(check.findings, func(finding reviewFinding) bool {
		return finding.Source == "local_rules" && finding.Field != "" &&
			slices.ContainsFunc(finding.Evidence, func(ref Evidence) bool {
				return ref.materialKey() == doc.materialKey() && locatedFilingCountEvidence(ref)
			})
	})
	if !canonical {
		return
	}
	lines := protectionMessageLines(check.Message)
	keep := slices.DeleteFunc(lines, func(line string) bool {
		return auditIssueTextKey(line) == auditIssueTextKey(marker)
	})
	if len(keep) != len(lines) {
		check.Message = strings.Join(keep, "\n")
	}
}

// hasCurrentUnitProfileReceipt 用途 检查发布实填证据来自当前唯一物理字段核验。
// 参数 actual 为可从实际原件复算的值格，receipts 为本次保存结果。
// 返回值 唯一已核回执的业务范围和原文完全对应时为真。
func hasCurrentUnitProfileReceipt(actual AuditSubcheck, receipts []AuditSubcheck) bool {
	found := false
	for _, receipt := range receipts {
		if receipt.RuleID != actual.RuleID || receipt.Key != actual.Key || receipt.ScopeKey != actual.ScopeKey {
			continue
		}
		if found || receipt.Status != "checked" || len(receipt.Evidence) != len(actual.Evidence) ||
			!issueEvidenceMatches(receipt.Evidence, actual.Evidence, true) {
			return false
		}
		found = true
	}
	return found
}

// foldTerminalUnitProfile 用途 去掉能由同一字段回执解释的摘要重复及其纯补正提示。
// 参数 check、actual、name 为本次规则、实填及已核法人，matches、advice 判定原子待核和对应动作。
// 返回值 找到并清理了同字段原子事项时为真，手工意见、独立事项和异范围发现继续保留。
func foldTerminalUnitProfile(check *Result, actual AuditSubcheck, name identityFieldReading,
	matches, advice func(string) bool,
) bool {
	lines := protectionMessageLines(check.Message)
	var keep []string
	var protected []string
	removed := false
	check.findings = slices.DeleteFunc(slices.Clone(check.findings), func(finding reviewFinding) bool {
		if !matches(auditIssueTextKey(finding.Text)) {
			return false
		}
		if !terminalUnitProfileFindingMatches(finding, actual, name) {
			protected = append(protected, auditIssueTextKey(finding.Text))
			return false
		}
		removed = true
		return true
	})
	for _, line := range lines {
		key := auditIssueTextKey(line)
		if matches(key) && !slices.Contains(protected, key) {
			removed = true
			continue
		}
		keep = append(keep, line)
	}
	if !removed {
		return false
	}
	if len(protected) == 0 {
		keep = slices.DeleteFunc(keep, func(line string) bool { return advice(auditIssueTextKey(line)) })
	}
	check.Message = strings.Join(keep, "\n")
	return true
}

// terminalUnitProfileFindingMatches 用途 防止误删其他来源、法人或字段中的结构化问题。
// 参数 finding 为原问题，actual 为同表实填，name 为备案表法人。
// 返回值 已定位事项只引用当前已核字段以及同法人时为真。
func terminalUnitProfileFindingMatches(finding reviewFinding, actual AuditSubcheck, name identityFieldReading) bool {
	if finding.Source == "human" || finding.ForRule != "" || finding.TerminalIdentity != "" ||
		!terminalUnitSubjectMatches(finding.Subject, name) || len(finding.Evidence) == 0 ||
		(finding.Field != "" && finding.Field != actual.Key &&
			(actual.Key != unitLeadIdentityField || finding.Field != unitLeadResponsibilityField)) {
		return false
	}
	return !slices.ContainsFunc(finding.Evidence, func(ref Evidence) bool {
		return !issueTextCites(actual.Evidence, ref)
	})
}

// appendVerifiedPostcodeSummary 用途 发布邮政编码的实填原文位置和已填写结果。
// 参数 check 为单位信息规则，actual 为同一备案表04回执。
// 返回值 无。不推断邮编是否与行政地址匹配。
func appendVerifiedPostcodeSummary(check *Result, actual AuditSubcheck) {
	check.Evidence = appendUniqueTopologyEvidence(slices.Clone(check.Evidence), actual.Evidence...)
	text := "【已核对】表一 04 已填写邮政编码（" + actual.Evidence[0].Quote + "）。"
	check.Message = strings.TrimSpace(check.Message + "\n" + text)
}

// isCurrentUnitLeadGap 用途 区分已实填人员的分管缺证与其他人员及真实职责冲突。
// 参数 text 为归一后的条目，refs 为同物理行的姓名、职务实填。
// 返回值 纯粹询问该人是否分管网络安全且缺佐证时为真。
func isCurrentUnitLeadGap(text string, refs []Evidence) bool {
	if !leadFieldPrefix.MatchString(text) {
		return false
	}
	person, found := strings.CutPrefix(leadFieldPrefix.ReplaceAllString(text, ""), comparable(refs[0].Quote))
	if found && leadTitlePrefix.MatchString(person) {
		person, found = strings.CutPrefix(leadTitlePrefix.ReplaceAllString(person, ""), comparable(refs[1].Quote))
	}
	return found && leadResponsibilityGap.MatchString(person)
}

// publishUnitLeadResponsibility 用途 保留表一06分管职责的一张有真实姓名和职务的待核卡。
// 参数 check 为单位规则，actual 为同一负责人两处实际填报的回执。
// 返回值 无。仅把已观察到的职责证据缺口发布在独立字段。
func publishUnitLeadResponsibility(check *Result, actual AuditSubcheck) {
	pending := AuditSubcheck{RuleID: UnitInformationRuleID, Key: unitLeadResponsibilityField,
		Status: "insufficient_evidence", Evidence: actual.Evidence,
		Message: "表一 06 已填写负责人姓名和职务，分管本单位网络安全工作的职责依据待核。请提供可核实的分工材料。"}
	publishTerminalReceipt(check, pending)
}
