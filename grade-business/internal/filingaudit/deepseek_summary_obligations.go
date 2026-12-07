package filingaudit

import (
	"errors"
	"slices"
	"strings"
)

type terminalSummaryDuty struct {
	field, description string
	evidence           terminalDutyEvidence
}

type terminalDutyEvidence uint8

const (
	terminalFormText terminalDutyEvidence = 1 << iota
	terminalReportText
	terminalR04Text
	terminalR06Text
	terminalTopologyPair
	terminalDataFlowPair
)

var terminalAssetDuties = []terminalSummaryDuty{
	{"terminal_asset_object", "同一对象、材料范围与同名资产关联", terminalFormText | terminalReportText},
	{"terminal_asset_topology", "R02 图文的同设备名称、数量、位置及关系", terminalTopologyPair},
	{"terminal_asset_network", "R02 网络结构、互联、边界及防护", terminalReportText},
	{"terminal_asset_deployment", "表二、表四与报告中的实际部署、适用技术及平台角色", terminalFormText | terminalReportText},
	{"terminal_asset_independent", "独立复核资产的遗漏、内部矛盾及业务影响", terminalReportText},
}

const terminalDataFlowsField = "terminal_data_flows"

var terminalDataDuties = []terminalSummaryDuty{
	{"terminal_data_scope", "同对象、同分类单元、个人信息范围及表六与报告的对应关系", terminalFormText | terminalR04Text},
	{"terminal_data_storage_roles", "数据级别、主库与备份、存储用途及责任归属", terminalR04Text},
	{terminalDataFlowsField, "R04 数据使用、流转、外部处理及实际处理环节，关联同份报告的 R03-06 数据调用", terminalR04Text | terminalDataFlowPair},
	{"terminal_data_volume", "R06 规模、个人信息条数及计量单位", terminalR06Text},
	{"terminal_data_survey", "表六适用性、字段和数据分类单元的独立复核", terminalFormText},
	{"terminal_data_independent", "独立复核数据范围的遗漏、排除声明、内部矛盾及业务影响", terminalR04Text},
}

const terminalSummaryDutiesPrompt = `
【资产与数据终审职责回执】
下列职责仍需独立终审核对。localChecks 只关闭自己标记的单件原格或确定性比较，不能代替整项职责或独立复核。
规则为 pass 时，每项列明的职责须在 findings 中恰好返回一条 checked，field 取该职责编号，
text 简述实际核对范围，evidence 按本轮格式附实际依据。需要比对的附双方原文。图文提供同报告的真实图像观察和文字，
subject 填两侧实际出现的同一资产。R04、R06 使用相应章节原文。
数据流转回执须为每份送审的 R04 报告保留流转原文。有同份报告的 R03-06 实际数据调用时，同时引用该调用和关联流转。
缺少证据、不能判断适用性或仍有独立待核时，
以原有 manual 或 fail、pending 和实际发现格式保留问题。明确缺陷继续按原字段和原件分别输出。`

// terminalSummaryDuties 用途 获取资产或数据规则独立终审所负责的语义义务。
// 参数 rule 为本轮的正式规则标识。
// 返回值 该规则的职责清单，其他规则没有新增回执要求。
func terminalSummaryDuties(rule string) []terminalSummaryDuty {
	switch rule {
	case "assets":
		return terminalAssetDuties
	case carriedDataRuleID:
		return terminalDataDuties
	default:
		return nil
	}
}

// terminalSummaryObligationsPrompt 用途 在当前请求明示适用的资产、数据终审义务。
// 参数 rules 为本次实际送审的规则范围。
// 返回值 仅包含当前规则的职责说明，试验关闭时返回空字符串。
func (d *DeepSeek) terminalSummaryObligationsPrompt(rules []Rule) string {
	if !d.config.RequireTerminalObligationReceipts {
		return ""
	}
	var prompt strings.Builder
	for _, rule := range rules {
		duties := terminalSummaryDuties(rule.ID)
		if len(duties) == 0 {
			continue
		}
		if prompt.Len() == 0 {
			prompt.WriteString(terminalSummaryDutiesPrompt)
		}
		prompt.WriteString("\n" + rule.ID)
		for _, duty := range duties {
			prompt.WriteString("\n" + duty.field + " " + duty.description)
		}
	}
	return prompt.String()
}

// validateTerminalSummaryObligations 用途 核验资产和数据欲判通过时的独立义务、角色和证据。
// 参数 item 为本轮规则回包，sources 为当前请求内实际可引用的原件表。
// 返回值 缺项、重复和证据范围错误交给原路径补查，业务缺陷与待核意见继续按既有规则处理。
func validateTerminalSummaryObligations(item *aiItem, sources map[string]preparedSource) error {
	duties := terminalSummaryDuties(item.RuleID)
	if item.Status != "pass" || len(duties) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(duties))
	for _, finding := range item.Findings {
		if finding.Kind != "checked" {
			return modelInvalid
		}
		if !strings.HasPrefix(finding.Field, "terminal_asset_") && !strings.HasPrefix(finding.Field, "terminal_data_") {
			continue
		}
		at := slices.IndexFunc(duties, func(duty terminalSummaryDuty) bool { return duty.field == finding.Field })
		if at < 0 || seen[finding.Field] || strings.TrimSpace(finding.Text) == "" {
			return modelInvalid
		}
		if !restoreTerminalFindingCitations(item.RuleID, finding, sources) ||
			!terminalDutyProof(duties[at].evidence, finding, sources) {
			return errors.Join(modelInvalid, errTerminalSummaryReference)
		}
		seen[finding.Field] = true
		for _, citation := range finding.Evidence {
			if len(item.Evidence) < terminalCitationLimit && !slices.Contains(item.Evidence, citation) {
				item.Evidence = append(item.Evidence, citation)
			}
		}
	}
	if len(seen) != len(duties) {
		return modelInvalid
	}
	return nil
}

// terminalDutyProof 用途 按义务检查本轮引用中的实际材料角色、章节和图文证据。
// 参数 required 为当前义务所需证据，finding 为逐字核验回执，sources 为当前请求的来源。
// 返回值 已定位所需各侧、章节或同设备图文证据时返回真。
func terminalDutyProof(required terminalDutyEvidence, finding aiFinding, sources map[string]preparedSource) bool {
	if required&terminalDataFlowPair != 0 {
		if !terminalDataFlowProof(finding.Evidence, sources) {
			return false
		}
		required &^= terminalDataFlowPair
	}
	var present terminalDutyEvidence
	var formRefs, reportRefs, topology []Evidence
	for _, citation := range finding.Evidence {
		source := sources[citation.SourceID]
		ref := source.Ref
		ref.Quote = citation.Quote
		if ref.AttachmentID == "" || ref.Location == "" {
			continue
		}
		if source.Prompt.Category == report {
			topology = append(topology, ref)
		}
		if ref.Kind != "" || source.Prompt.Matrix != nil {
			continue
		}
		switch source.Prompt.Category {
		case form:
			present |= terminalFormText
			formRefs = append(formRefs, ref)
		case report:
			present |= terminalReportText
			if required&terminalR04Text == 0 || source.Prompt.DataSection == reportCarriedData {
				reportRefs = append(reportRefs, ref)
			}
			switch source.Prompt.DataSection {
			case reportCarriedData:
				present |= terminalR04Text
			case reportBusinessInfo:
				present |= terminalR06Text
			}
		}
	}
	if required == terminalTopologyPair {
		return len(pairedTopologyAssetEvidence(topology, finding.Subject)) != 0
	}
	if present&required != required {
		return false
	}
	if required&terminalFormText == 0 || required == terminalFormText {
		return true
	}
	return slices.ContainsFunc(formRefs, func(formRef Evidence) bool {
		return slices.ContainsFunc(reportRefs, func(reportRef Evidence) bool {
			return separateMaterialSources(formRef, reportRef)
		})
	})
}

// terminalDataFlowProof 用途 检查本轮发送的每份 R04 报告是否有流转及适用的调用引文。
// 参数 citations、sources 为流转回执引用和本轮实际送出的来源索引。
// 返回值 每份可定位的 R04 均有引文且适用的 R03 同报告配齐时为真。
func terminalDataFlowProof(citations []aiCitation, sources map[string]preparedSource) bool {
	citedCalls := make(map[materialKey]bool)
	citedFlows := make(map[materialKey]bool)
	for _, citation := range citations {
		source := sources[citation.SourceID]
		if terminalReportFlowSource(source) {
			citedFlows[source.Ref.materialKey()] = true
		}
		if terminalReportCallSource(source) {
			citedCalls[source.Ref.materialKey()] = true
		}
	}
	if len(citedFlows) == 0 {
		return false
	}
	for _, source := range sources {
		key := source.Ref.materialKey()
		if terminalReportFlowSource(source) && !citedFlows[key] {
			return false
		}
		if terminalReportCallSource(source) && citedFlows[key] && !citedCalls[key] {
			return false
		}
	}
	return true
}

// terminalReportFlowSource 用途 识别本轮实际可定位的 R04 报告正文。
// 参数 source 为终审送入的一条来源。
// 返回值 原件身份及正文位置齐备且确属 R04 时为真。
func terminalReportFlowSource(source preparedSource) bool {
	return source.Prompt.Category == report && source.Prompt.DataSection == reportCarriedData &&
		source.Ref.AttachmentID != "" && source.Ref.Location != "" && source.Ref.Kind == "" && source.Prompt.Matrix == nil
}

// terminalReportCallSource 用途 识别本轮已经按 R03 归属登记的实际数据调用来源。
// 参数 source 为终审实际上送入且可定位的原件文字。
// 返回值 可参与 R03 和 R04 同报告核对时为真。
func terminalReportCallSource(source preparedSource) bool {
	return source.Prompt.Category == report && source.Prompt.DataSection == reportDataCall &&
		source.Ref.AttachmentID != "" && source.Ref.Location != "" && source.Ref.Kind == "" && source.Prompt.Matrix == nil
}

// normalizeTerminalSummaryResponse 用途 分别应用紧凑引文及终审职责回执两个试验开关。
// 参数 item 为当前回包规则，index 为本轮可引用原件索引。
// 返回值 校验错误由现有终审补查链路处理。
func (d *DeepSeek) normalizeTerminalSummaryResponse(item *aiItem, index map[string]preparedSource) error {
	if d.config.OptimizeTerminalSummary {
		if err := normalizeTerminalSummaryItem(item, index); err != nil {
			return err
		}
	} else {
		fillGroupShortQuotes(item.Evidence, index)
		for i := range item.Findings {
			fillGroupShortQuotes(item.Findings[i].Evidence, index)
		}
	}
	if d.config.RequireTerminalObligationReceipts {
		return validateTerminalSummaryObligations(item, index)
	}
	return nil
}
