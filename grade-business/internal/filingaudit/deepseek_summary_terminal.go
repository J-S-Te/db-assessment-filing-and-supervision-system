package filingaudit

import (
	"errors"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

const terminalSummaryTextLimit = 240

var errTerminalSummaryReference = errors.New("终审引用超出本次原文范围")

type terminalSummaryPlan struct {
	deterministic []Result
	semantic      []Rule
	dateRoute     string
}

// planTerminalSummary 用途 按当前规则职责和真实材料区分本地核对与模型终审。
// 参数 files、rules 为本次已读取的主材料、前序审核结果和待收口规则。
// 返回值 已有业务规则可以完整确定的结果，其余规则继续独立终审。
func (d *DeepSeek) planTerminalSummary(files []reviewedDocument, rules []Rule) terminalSummaryPlan {
	plan := terminalSummaryPlan{semantic: rules, dateRoute: "semantic_unresolved"}
	localDateRule := ""
	for _, rule := range rules {
		if terminalStrategyFor(rule.ID) == "local_date" {
			localDateRule = rule.ID
			break
		}
	}
	if localDateRule == "" {
		return plan
	}
	if d.config.OptimizeTerminalSummary && terminalDateNeedsReview(files) {
		plan.dateRoute = "semantic_prior_obligation"
		return plan
	}
	if dates, ok := resolvedSummaryDates(files); ok {
		plan.deterministic = []Result{dates}
		plan.semantic = slices.DeleteFunc(slices.Clone(rules), func(rule Rule) bool {
			return rule.ID == dates.RuleID
		})
		plan.dateRoute = "local_date_comparison"
	}
	return plan
}

// terminalDateNeedsReview 用途 判断现有日期比较是否仍有前序义务或不可用材料。
// 参数 files 为当前两份主材料及已核验的单件与跨材料结论。
// 返回值 尚有不在完整本地比较内的内容时返回真。
func terminalDateNeedsReview(files []reviewedDocument) bool {
	for _, file := range files {
		if file.doc.UnreadableReason != "" || len(file.checks) == 0 {
			return true
		}
		for _, check := range file.checks {
			if check.RuleID == "classification_date" && (check.Status != "pass" ||
				len(check.Evidence) == 0 || check.Message == invalidEvidenceMessage ||
				slices.ContainsFunc(check.findings, func(finding reviewFinding) bool {
					return finding.Kind != "checked"
				})) {
				return true
			}
		}
	}
	return false
}

const terminalFindingProtocolPrompt = `
【终审发现编号】
为每条新增或独立发现提供 findingId，用本响应内稳定的英文、数字、连字符或下划线编号。
一项原有问题重复出现时使用同一个编号。不同对象、缺陷和待核事项各自编号并保留各自完整出处。
待核事项使用原有 manual 或 pending 格式，说明尚未核实的义务及其原因。`

const terminalSourceProtocolPrompt = `
【终审短原文引用】
本轮支持对已明确属于当前规则的纯文字短摘录，仅返回 evidence 中的 sourceId。
仅当编号来自下面列出的短摘录，且实际原文和 ruleId 或用途标记对应本次判断时，才使用这一格式。
引文须能证明当前规则或本条发现。跨材料比较仍须各自提供双方出处。
其余来源或需要精准引用时继续使用原有 sourceId 和逐字 quote 格式。纠错时给出逐字 quote。
可按编号还原的本轮来源
`

// terminalSummarySourcePrompt 用途 启用可按编号还原原文的终审响应格式。
// 参数 sources 为本轮实际提交给模型的来源表。
// 返回值 可追加到现有终审要求的指令，关闭配置时为空。
func (d *DeepSeek) terminalSummarySourcePrompt(sources []preparedSource) string {
	if !d.config.OptimizeTerminalSummary {
		return ""
	}
	var eligible []string
	for _, source := range sources {
		if terminalShortSource(source) {
			eligible = append(eligible, source.Prompt.ID)
		}
	}
	if len(eligible) == 0 {
		return terminalFindingProtocolPrompt
	}
	return terminalFindingProtocolPrompt + terminalSourceProtocolPrompt + strings.Join(eligible, " ") + "\n"
}

// terminalShortSource 用途 判定能完整还原的短文字来源是否与当前原件摘录一致。
// 参数 source 为请求内的已脱敏出处及对应真实位置。
// 返回值 可从该来源无损还原纯文字引文时为真。
func terminalShortSource(source preparedSource) bool {
	text := strings.Join(strings.Fields(source.Prompt.Text), " ")
	return plainSummaryExcerpt(source) && utf8.RuneCountInString(text) <= terminalSummaryTextLimit &&
		!strings.HasSuffix(text, "…") && text == evidenceQuote(source.Ref.Quote) &&
		(source.Prompt.RuleID != "" || source.Prompt.AssetContext || source.Prompt.DataSection != "")
}

// normalizeTerminalSummaryItem 用途 按本轮不可变来源表恢复紧凑引文并标记可重新计算身份的发现。
// 参数 item、sources 为响应中的规则项和该请求实际送出的可验证来源。
// 返回值 一项中的任意引文无效时返回引用错误，其他规则继续验证。
func normalizeTerminalSummaryItem(item *aiItem, sources map[string]preparedSource) error {
	if len(item.Findings) > 64 {
		return modelInvalid
	}
	if !restoreTerminalCitations(item.RuleID, item.Evidence, sources, terminalCitationLimit) {
		return errors.Join(modelInvalid, errTerminalSummaryReference)
	}
	for i := range item.Findings {
		finding := &item.Findings[i]
		switch finding.Kind {
		case "checked":
		case "defect", "cross_defect", "pending", "compare":
			if item.Status == "pass" || item.Status == "not_applicable" {
				return modelInvalid
			}
		default:
			return modelInvalid
		}
		if strings.TrimSpace(finding.Text) == "" {
			return modelInvalid
		}
		if !restoreTerminalFindingCitations(item.RuleID, *finding, sources) ||
			finding.Kind == "cross_defect" && !terminalHasBothMaterials(finding.Evidence, sources) {
			return errors.Join(modelInvalid, errTerminalSummaryReference)
		}
		finding.terminal = true
	}
	return nil
}

const terminalCitationLimit = 8

// restoreTerminalFindingCitations 用途 为每份报告的流转回执保留足够的可验证引文配额。
// 参数 rule、finding、sources 为终审规则、职责回执及本轮送审原文。
// 返回值 引文数量在该职责的可用范围内且所有原文核验通过时为真。
func restoreTerminalFindingCitations(rule string, finding aiFinding, sources map[string]preparedSource) bool {
	limit := terminalCitationLimit
	if rule == carriedDataRuleID && finding.Kind == "checked" && finding.Field == terminalDataFlowsField {
		available := 0
		for _, source := range sources {
			if terminalReportFlowSource(source) || terminalReportCallSource(source) {
				available++
			}
		}
		limit = max(limit, available)
	}
	return restoreTerminalCitations(rule, finding.Evidence, sources, limit)
}

// restoreTerminalCitations 用途 用请求内真实原文补全引用，再核验规则归属与引文。
// 参数 rule、citations、sources、limit 为规则、待核引文、本次来源表和允许的引文数量。
// 返回值 所有引用均能用本轮原文和规则证实才返回真。
func restoreTerminalCitations(rule string, citations []aiCitation, sources map[string]preparedSource, limit int) bool {
	if len(citations) > limit {
		return false
	}
	for i := range citations {
		citation := &citations[i]
		source, known := sources[citation.SourceID]
		if !known {
			return false
		}
		if citation.Quote == "" && terminalShortSource(source) && source.Prompt.supportsRule(rule) {
			citation.Quote = source.Prompt.Text
		}
		if !modelCitationInRule(rule, *citation, source) {
			return false
		}
	}
	return true
}

// terminalHasBothMaterials 用途 核对跨材料缺陷的引文是否明确来自双方原件。
// 参数 citations、sources 为本条已核验的引文及实际请求的来源表。
// 返回值 至少存在一对分别可取证的主材料引用时为真。
func terminalHasBothMaterials(citations []aiCitation, sources map[string]preparedSource) bool {
	for i, citation := range citations {
		first := sources[citation.SourceID].Ref
		if first.Kind == "image_location" {
			continue
		}
		for _, other := range citations[:i] {
			second := sources[other.SourceID].Ref
			if second.Kind != "image_location" && separateMaterialSources(first, second) {
				return true
			}
		}
	}
	return false
}

var terminalModelFindingID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,80}$`)

// terminalFindingIdentity 用途 将本轮发现编号绑定到已验证的业务事项和全部原件证据。
// 参数 rule、id、finding 为正式规则、模型建议编号和已核验的独立发现。
// 返回值 可重复计算的独立事项摘要，不能用模型提供的编号覆盖其他发现。
func terminalFindingIdentity(rule, id string, finding reviewFinding) string {
	if !terminalModelFindingID.MatchString(id) {
		id = ""
	}
	proofs := make([]string, 0, len(finding.Evidence))
	for _, ref := range finding.Evidence {
		proof, _ := fingerprint(ref)
		proofs = append(proofs, proof)
	}
	slices.Sort(proofs)
	finding.Evidence = nil
	finding.TerminalIdentity = ""
	key, _ := fingerprint("terminal-summary-finding-v1", rule, id, finding, slices.Compact(proofs))
	return key
}

// identifyPriorTerminalFindings 用途 为已有核验事项补充精确身份，供终审去重和发布。
// 参数 files 为本轮材料、单件审核和检查点恢复的跨材料结果。
// 返回值 专用于终审的材料副本，前序结果可继续安全复用。
func identifyPriorTerminalFindings(files []reviewedDocument) []reviewedDocument {
	result := slices.Clone(files)
	for i := range result {
		file := &result[i]
		file.checks = slices.Clone(file.checks)
		for j := range file.checks {
			check := &file.checks[j]
			check.findings = slices.Clone(check.findings)
			for k := range check.findings {
				finding := &check.findings[k]
				if finding.TerminalIdentity != "" {
					continue
				}
				identity := terminalFindingIdentity(check.RuleID, "", *finding)
				if len(finding.Evidence) == 0 {
					doc := file.doc
					identity, _ = fingerprint(identity, doc.AttachmentID, doc.FileName, doc.ScopeID)
				}
				finding.TerminalIdentity = identity
			}
		}
	}
	return result
}
