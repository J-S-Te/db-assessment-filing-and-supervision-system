package filingaudit

import (
	"regexp"
	"slices"
	"strings"
)

var issueFormEndpoint = regexp.MustCompile(`[（(]([^（）()]+)[）)]`)

var issueReportEndpoint = regexp.MustCompile(
	`(?:与|同|和)[“"「]?([\p{Han}A-Za-z0-9·_-]{1,40}?(?:数据库|系统|平台|应用))[”"」]?(?:建立了?)?互联`)

var issueEndpointIdentityQuestion = regexp.MustCompile(
	`(?:待核(?:实)?|需确认|待确认)(?:两方记载)?是否(?:为)?同一(?:连接|互联对象|对端)$`)

// coalesceInterconnectionIssues 用途 留下业务描述中已有同一表二与报告的互联核对问题卡。
// 参数 issues、coverage 为本批问题及经原件确认的字段范围。
// 返回值 未获证实同源的互联事项、互联业务卡和独立资产问题均保留。
func coalesceInterconnectionIssues(issues []Issue, coverage *Coverage) []Issue {
	if coverage == nil {
		return issues
	}
	return slices.DeleteFunc(slices.Clone(issues), func(issue Issue) bool {
		if !pendingInterconnectionCard(issue, "assets") ||
			!issueEndpointIdentityQuestion.MatchString(auditIssueTextKey(issue.Message)) ||
			strings.ContainsAny(strings.TrimRight(issue.Message, "。.!！"), "。；;！？") ||
			containsOne(issue.Message, []string{"另有", "同时", "部署", "位置", "数量", "边界"}) {
			return false
		}
		return slices.ContainsFunc(issues, func(owner Issue) bool {
			return pendingInterconnectionCard(owner, "business_description") &&
				slices.ContainsFunc(coverage.Subchecks, func(item AuditSubcheck) bool {
					return sameInterconnectionIssuePair(issue, owner, item)
				})
		})
	})
}

// pendingInterconnectionCard 用途 区分待核对端事项、已确认缺陷和独立图文互联问题。
// 参数 issue、rule 为待看问题卡与允许的正式业务归属。
// 返回值 可以参与跨规则去重的机器待核项为真。
func pendingInterconnectionCard(issue Issue, rule string) bool {
	return issue.RuleID == rule && issue.Field == interconnectionConsistencyField &&
		issue.Kind == "pending" && issue.Status == "pending" && !issue.TerminalFinding &&
		issue.Source != "human" && len(issue.Evidence) != 0
}

// sameInterconnectionIssuePair 用途 用字段台账核实两张卡讨论同一对表二、报告及其具名对端。
// 参数 extra、owner、item 为错归候选、业务权威卡及原件核对回执。
// 返回值 双方对象范围、实际对端和报告引文都对应时为真。
func sameInterconnectionIssuePair(extra, owner Issue, item AuditSubcheck) bool {
	if item.RuleID != owner.RuleID || item.Key != owner.Field || item.ScopeKey == "" ||
		item.Status != "insufficient_evidence" || len(item.Evidence) < 2 {
		return false
	}
	var formRef, reportRef Evidence
	for _, ref := range item.Evidence {
		if ref.Kind != "" || ref.AttachmentID == "" || ref.Location == "" {
			continue
		}
		if formRef.Location == "" && issueTextCites(owner.Evidence, ref) &&
			len(filingInterconnectionPeer.FindStringSubmatch(strings.TrimSpace(ref.Quote))) == 2 {
			formRef = ref
			continue
		}
		if reportRef.Location == "" &&
			issueCitesReportEndpoint(owner.Evidence, ref) && issueCitesReportEndpoint(extra.Evidence, ref) {
			reportRef = ref
		}
	}
	if formRef.Location == "" || reportRef.Location == "" || !separateMaterialSources(formRef, reportRef) {
		return false
	}
	if slices.ContainsFunc(extra.Evidence, func(ref Evidence) bool {
		return !issueTextCites([]Evidence{ref}, formRef) && !issueTextCites([]Evidence{ref}, reportRef)
	}) {
		return false
	}
	receiptCard := owner.Source == "local_rules" && strings.TrimSpace(item.Message) != "" &&
		auditIssueTextKey(owner.Message) == auditIssueTextKey(item.Message)
	return issueMentionsInterconnectionPair(extra, formRef, reportRef) &&
		(receiptCard || issueMentionsInterconnectionPair(owner, formRef, reportRef))
}

// issueCitesReportEndpoint 用途 确保问题卡的报告引文本身可定位所说的互联对端。
// 参数 refs、proof 为候选证据及字段回执的报告原文。
// 返回值 引文位置和明确记载的对端名称均相同时为真。
func issueCitesReportEndpoint(refs []Evidence, proof Evidence) bool {
	peer := uniqueIssueEndpoint(proof.Quote, issueReportEndpoint)
	return peer != "" && slices.ContainsFunc(refs, func(ref Evidence) bool {
		return uniqueIssueEndpoint(ref.Quote, issueReportEndpoint) == peer &&
			issueTextCites([]Evidence{ref}, proof)
	})
}

// issueTextCites 用途 确认真实引文在同一材料的同一位置指向同一段可核文本。
// 参数 refs 为候选原文，proof 为字段台账中的已定位原文。
// 返回值 可包含更长的引文，两段文字和 Word 坐标须相容。
func issueTextCites(refs []Evidence, proof Evidence) bool {
	return slices.ContainsFunc(refs, func(ref Evidence) bool {
		if !issueEvidenceMatches([]Evidence{ref}, []Evidence{proof}, false) {
			return false
		}
		left, right := comparable(ref.Quote), comparable(proof.Quote)
		return left != "" && right != "" && (strings.Contains(left, right) || strings.Contains(right, left))
	})
}

// issueMentionsInterconnectionPair 用途 校验案语讨论的是回执所列的两侧对端。
// 参数 issue 为候选问题，formRef、reportRef 为已定位的表二和报告原文。
// 返回值 两侧具名对端逐一匹配时为真。
func issueMentionsInterconnectionPair(issue Issue, formRef, reportRef Evidence) bool {
	formPeer := uniqueIssueEndpoint(formRef.Quote, filingInterconnectionPeer)
	reportPeer := uniqueIssueEndpoint(reportRef.Quote, issueReportEndpoint)
	return formPeer != "" && reportPeer != "" &&
		uniqueIssueEndpoint(issue.Message, issueFormEndpoint) == formPeer &&
		uniqueIssueEndpoint(issue.Message, issueReportEndpoint) == reportPeer
}

// uniqueIssueEndpoint 用途 提取有唯一可比名称的互联对端。
// 参数 text、pattern 为原件或案语及其明确的对端命名结构。
// 返回值 归一化的唯一名称，存在多种名称时为空。
func uniqueIssueEndpoint(text string, pattern *regexp.Regexp) string {
	var endpoint string
	for _, match := range pattern.FindAllStringSubmatch(text, -1) {
		name := comparable(match[1])
		if name == "" || endpoint != "" && endpoint != name {
			return ""
		}
		endpoint = name
	}
	return endpoint
}

var terminalInterconnectionRecap = regexp.MustCompile(
	`^(?:备案表)?表二\s*0?7与(?:定级)?报告第\s*([1-9][0-9]*)\s*段互联对象(?:待确认|待核实|待核)[：:]\s*` +
		`(?:备案表)?表二\s*0?7(?:为|填|实填)([^，,。；;]+)[，,]\s*(?:定级)?报告(?:为|记载|写明)([^。；;]+)[。]?$`)

const terminalInterconnectionChecklist = "核对表二07与报告互联对象清单"

// reconcileInterconnectionTerminalSummary 用途 将同一对端的自由摘要和通用提醒归入业务字段回执。
// 参数 check、receipts、docs 为业务终态、字段台账和送审原件。
// 返回值 可投影为问题卡的真实对端待核回执，未证明同源时保留现有案语。
func reconcileInterconnectionTerminalSummary(check *Result, receipts []AuditSubcheck, docs []Document) []AuditSubcheck {
	formDoc, reportDoc := uniqueFilingReportPair(docs)
	if check.RuleID != "business_description" || formDoc == nil || reportDoc == nil ||
		!interconnectionSameObject(*formDoc, *reportDoc) || interconnectionDifferentPeriod(*formDoc, *reportDoc) {
		return nil
	}
	receipt, formPeer := terminalInterconnectionReceipt(receipts, *formDoc, *reportDoc)
	if formPeer == "" {
		return nil
	}
	lines := protectionMessageLines(check.Message)
	var kept []string
	otherPeer := false
	for _, line := range lines {
		plain := issueStatusPrefix.ReplaceAllString(issueNumber.ReplaceAllString(line, ""), "")
		match := terminalInterconnectionRecap.FindStringSubmatch(plain)
		if len(match) != 0 && comparable(match[2]) == formPeer &&
			terminalInterconnectionReportPeer(match[1], match[3], *reportDoc, receipt.Evidence) {
			continue
		}
		key := auditIssueTextKey(line)
		otherPeer = otherPeer || key != terminalInterconnectionChecklist &&
			containsOne(key, []string{"互联", "对端", "r0305", "表二07"})
		kept = append(kept, line)
	}
	if !otherPeer {
		kept = slices.DeleteFunc(kept, func(line string) bool {
			return auditIssueTextKey(line) == terminalInterconnectionChecklist
		})
	}
	if len(kept) != len(lines) {
		check.Message = strings.Join(kept, "\n")
	}
	return []AuditSubcheck{receipt}
}

// terminalInterconnectionReceipt 用途 确认唯一的业务待核回执及其表二实填的对端。
// 参数 receipts 为字段台账，formDoc、reportDoc 为已配对的同对象原件。
// 返回值 唯一待核回执和其对端名，物理来源或名称不明时为空名称。
func terminalInterconnectionReceipt(receipts []AuditSubcheck, formDoc, reportDoc Document) (AuditSubcheck, string) {
	isInterconnection := func(item AuditSubcheck) bool {
		return item.RuleID == "business_description" && item.Key == interconnectionConsistencyField
	}
	index := slices.IndexFunc(receipts, isInterconnection)
	if index < 0 || slices.ContainsFunc(receipts[index+1:], isInterconnection) {
		return AuditSubcheck{}, ""
	}
	item := receipts[index]
	if item.Status != "insufficient_evidence" || item.ScopeKey == "" || len(item.Evidence) < 2 {
		return AuditSubcheck{}, ""
	}
	ref := item.Evidence[0]
	if ref.Kind != "" || ref.materialKey() != formDoc.materialKey() || !locatedFilingCountEvidence(ref) ||
		!slices.ContainsFunc(item.Evidence[1:], func(reportRef Evidence) bool {
			return reportRef.Kind == "" && reportRef.materialKey() == reportDoc.materialKey() &&
				locatedFilingCountEvidence(reportRef) && uniqueIssueEndpoint(reportRef.Quote, issueReportEndpoint) != ""
		}) {
		return AuditSubcheck{}, ""
	}
	return item, uniqueIssueEndpoint(strings.TrimSpace(ref.Quote), filingInterconnectionPeer)
}

// terminalInterconnectionReportPeer 用途 校验摘要所指的报告段落和实际原文中的明确对端。
// 参数 paragraph、peer 为摘要明确给出的段号及对端，doc、refs 为同版原件和已有引文。
// 返回值 同样的具名对端在同范围同段落原件可定位时为真。
func terminalInterconnectionReportPeer(paragraph, peer string, doc Document, refs []Evidence) bool {
	name := comparable(peer)
	return name != "" && slices.ContainsFunc(refs, func(ref Evidence) bool {
		anchor := originalWordParagraph.FindStringSubmatch(ref.Location)
		return len(anchor) == 2 && anchor[1] == paragraph && ref.Kind == "" &&
			ref.materialKey() == doc.materialKey() && locatedFilingCountEvidence(ref) &&
			uniqueIssueEndpoint(ref.Quote, issueReportEndpoint) == name
	})
}
