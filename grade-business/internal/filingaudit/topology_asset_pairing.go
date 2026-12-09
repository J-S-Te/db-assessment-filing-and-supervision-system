package filingaudit

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
)

const topologyAssetComparisonPrompt = `
【定级报告拓扑资产图文对照】
` + topologyAssetReviewRule + `
在 items.assets.findings 按实际资产或图例明确标注的资产组逐项填写。code 用 R02，subject 填可辨的资产名称或双方共有的稳定编号，place 仅作图中位置。
资产名称、数量和位置分别用 topology_asset_identity、topology_asset_count 和 topology_asset_location。网络结构、互联和边界按结构化字段分别提交，各自引用同一份报告的原图观察及其网络拓扑相关描述。
比对名称时，分别记录图和正文实填资产名。名称有差异时须引用双方共有的资产编号，并额外返回 diagramAssetName 和 descriptionAssetName，分别填写图和正文原文中的名称。
数量逐项引用该资产名称或编号以及实际数量。写清图中与正文各多少。按已确认范围核对资产位置及分区，子项独立提交。
双方同口径内容一致写 checked，有明确且可定位的差异写 defect。证据不足时逐项写 pending，并保留已核项目。
`

const topologyAssetIdentityField = "topology_asset_identity"

// isTopologyAssetComparisonField 用途 确认发现属于当前图文资产的名称或数量核对。
// 参数 field 为结构化发现的字段标识。
// 返回值 名称或数量使用的正式字段时为真。
func isTopologyAssetComparisonField(field string) bool {
	return field == topologyAssetIdentityField || field == topologyAssetCountField
}

const topologyAssetPromptTextLimit = 6

type topologyAssetParagraph struct {
	location string
	text     string
}

// topologyAssetTextSources 用途 为同一报告的图文核对准备有界的 R02 请求摘录。
// 参数 doc 为来源报告，ordinal 为新证据编号的起点。
// 返回值 最多六条优先引用的脱敏文本，完整原件核对另用报告段落索引。
func topologyAssetTextSources(doc Document, ordinal int) []preparedSource {
	paragraphs := topologyAssetParagraphs(doc)
	var sources []preparedSource
	for i, paragraph := range paragraphs[:min(len(paragraphs), topologyAssetPromptTextLimit)] {
		source := aiSource(0, doc, paragraph.location)
		source.Prompt.ID = "TS" + strconv.Itoa(ordinal+i+1)
		source.Prompt.RuleID = "assets"
		source.Prompt.Text = findingText(paragraph.text, 360)
		source.Ref.Quote = source.Prompt.Text
		sources = append(sources, source)
	}
	return sources
}

// topologyAssetParagraphs 用途 从完整报告识别可核实的 R02 拓扑设备正文。
// 参数 doc 为带原文位置的定级报告。
// 返回值 先列明确拓扑段落，再列其他 R02 资产段落，不受送审条数限制。
func topologyAssetParagraphs(doc Document) []topologyAssetParagraph {
	if doc.Kind != report {
		return nil
	}
	sections := proofSectionsFor(doc)
	var specific, r02 []topologyAssetParagraph
	inTopology := false
	for i, text := range maskedLineTexts(doc.Lines) {
		line := doc.Lines[i]
		heading := comparable(headingPrefix.ReplaceAllString(text, ""))
		if slices.Contains([]string{"网络拓扑描述", "网络拓扑结构描述", "网络结构及拓扑描述",
			"网络拓扑结构", "网络拓扑", "网络设备部署", "设备部署"}, heading) {
			inTopology = true
			continue
		}
		if proofMainHeading.MatchString(text) || proofReportCode.MatchString(text) {
			inTopology = false
		}
		explicit := inTopology || strings.Contains(text, "网络拓扑")
		if line.Location == "" || (!explicit && sections[i] != "02") || !topologyAssetNarrative(text) {
			continue
		}
		paragraph := topologyAssetParagraph{location: line.Location, text: text}
		if explicit {
			specific = append(specific, paragraph)
		} else {
			r02 = append(r02, paragraph)
		}
	}
	return slices.Concat(specific, r02)
}

var topologyAssetModel = regexp.MustCompile(
	`(?i)\b(?:[a-z][a-z0-9]{1,11}[-_][a-z0-9-]{2,25}|[a-z]{2,8}[0-9][a-z0-9-]{1,20})\b`)

// topologyAssetNarrative 用途 区分实际的设备原文与纯章节标题。
// 参数 text 为原件文本或经引用核验的该处摘录。
// 返回值 文本具有可用于设备对照的实质内容时为真。
func topologyAssetNarrative(text string) bool {
	plain := strings.ToLower(strings.TrimSpace(text))
	if len([]rune(plain)) < 4 || containsOne(plain, []string{"请填写", "例如：", "例如:"}) {
		return false
	}
	networkContext := containsOne(plain, []string{"网络", "机房", "出口", "入口", "边界", "区", "台", "套"})
	relation := containsOne(plain, []string{"部署", "连接", "接入", "互联", "位于", "安装"})
	return topologyAssetModel.MatchString(plain) || networkContext && relation || containsOne(plain, []string{"交换机", "路由器", "防火墙", "网关", "服务器", "主机",
		"终端", "虚拟机", "安全设备", "网络设备", "负载均衡", "入侵检测", "堡垒机", "存储设备",
		"数据库", "探针", "网闸", "审计设备", "日志审计", "Web应用防护", "漏洞防护", "密码机", "无线控制器", "接入点", "switch", "router",
		"firewall", "gateway", "server", "waf", "vpn", "ids", "ips", "olt"})
}

// topologyImageObservation 用途 识别已读取的原拓扑区域，以排除 OCR 与其他资产表图像。
// 参数 ref 为已通过原始请求来源校验的图像引文。
// 返回值 是有归属、位置和区域摘要的清晰原图观察时为真。
func topologyImageObservation(ref Evidence) bool {
	return ref.Kind == "image" && ref.AttachmentID != "" && ref.Location != "" &&
		ref.VisualRegionID != "" && strings.TrimSpace(ref.Quote) != ""
}

// applyTopologyAssetFollowup 用途 让现有续审请求对同一报告的可辨资产逐项核对。
// 参数 wire、doc、rules、sources 为原请求、当前报告、剩余规则及本轮证据。
// 返回值 保持档位和配额的请求，或请求格式错误。
func applyTopologyAssetFollowup(wire []byte, doc Document, rules []Rule,
	sources []preparedSource,
) ([]byte, error) {
	if !slices.ContainsFunc(rules, func(rule Rule) bool { return rule.ID == "assets" }) {
		return wire, nil
	}
	var imageSource, written bool
	for _, source := range sources {
		if source.Ref.materialKey() != doc.materialKey() {
			continue
		}
		imageSource = imageSource || topologyImageObservation(source.Ref) || isTopologyOCRHint(source.Ref)
		written = written || strings.HasPrefix(source.Prompt.ID, "TS")
	}
	if !imageSource || !written {
		return wire, nil
	}
	return correctConversationWire(wire, topologyAssetComparisonPrompt)
}

// pairedTopologyAssetEvidence 用途 用同一报告具体设备的原拓扑图和原文核验对照。
// 参数 evidence 为逐字核验的单项证据，subject 为图文共同引用的实际设备名称或类别。
// 返回值 真正组成同设备图文双证的可定位出处。
func pairedTopologyAssetEvidence(evidence []Evidence, subject string) []Evidence {
	name := strings.ToLower(comparable(subject))
	if len([]rune(name)) < 2 || slices.Contains([]string{"设备", "设备组", "网络设备", "资产", "网络资产",
		"节点", "网络", "拓扑", "系统", "核心设备", "安全设备", "硬件设备", "其他设备", "equipment"}, name) {
		return nil
	}
	refs := slices.DeleteFunc(slices.Clone(evidence), func(ref Evidence) bool {
		if !containsTopologyAssetSubject(ref.Quote, subject) {
			return true
		}
		if ref.Kind == "" {
			return ref.Location == ""
		}
		return !topologyImageObservation(ref)
	})
	paired := topologyComparisonEvidence(refs)
	if !oneTopologyDiagram(paired) {
		return nil
	}
	return paired
}

// oneTopologyDiagram 用途 限定单项资产对照引用同一份报告中的同一图源。
// 参数 refs 为图文预配对的真实原件引用。
// 返回值 只有一个明确拓扑图位置与区域时为真，重复的同图摘录可同时保留。
func oneTopologyDiagram(refs []Evidence) bool {
	var image Evidence
	for _, ref := range refs {
		if ref.Kind != "image" {
			continue
		}
		if image.Location != "" && typedIssueAnchor(image) != typedIssueAnchor(ref) {
			return false
		}
		image = ref
	}
	return image.Location != ""
}

// guardTopologyAssetResult 用途 核对资产名称、数量和本地规则要求的其他 R02 事项的原件引文。
// 参数 item 为通用门禁验证过的规则结论和逐项引用。
// 返回值 只发布证据可复核的图文结论和本规则的其他独立结论。
func guardTopologyAssetResult(item Result) Result {
	if item.RuleID != "assets" {
		return item
	}
	item = verifyTopologyScopeFindings(item)
	var adjustments []filingAdjustment
	for i, finding := range item.findings {
		if !isTopologyAssetComparisonField(finding.Field) ||
			!slices.Contains([]string{"checked", "defect", "cross_defect"}, finding.Kind) {
			continue
		}
		original := finding.Text
		refs := topologyAssetFindingEvidence(finding)
		if finding.Field == topologyAssetCountField {
			finding = verifyTopologyAssetCount(finding, refs)
		} else {
			finding = verifyTopologyAssetName(finding, refs)
		}
		item.findings[i] = finding
		item.Evidence = appendUniqueTopologyEvidence(item.Evidence, finding.Evidence...)
		if finding.Field == topologyAssetCountField || finding.Kind == "pending" || finding.Text != original {
			adjustments = append(adjustments, filingAdjustment{original, finding})
		}
	}
	return reconcileTopologyAssetClaims(item, adjustments)
}

// verifyTopologyAssetName 用途 用原图和正文分别验证原文资产名，核对名称差异时要求双方共用标识。
// 参数 finding 为候选名称结论，refs 为带共同设备标识的双侧原件引用。
// 返回值 可复核的同名、异名或待核事项。
func verifyTopologyAssetName(finding reviewFinding, refs []Evidence) reviewFinding {
	imageName, textName := strings.TrimSpace(finding.DiagramAssetName), strings.TrimSpace(finding.DescriptionAssetName)
	if len(refs) > 0 && !slices.ContainsFunc(finding.Evidence, isTopologyOCRHint) {
		if imageName == "" && textName == "" && finding.Kind == "checked" {
			finding.Evidence = refs
			return finding
		}
		names := []string{imageName, textName}
		var cited []Evidence
		for index, kind := range []string{"image", ""} {
			name := names[index]
			at := slices.IndexFunc(refs, func(ref Evidence) bool {
				return name != "" && ref.Kind == kind && containsTopologyAssetSubject(ref.Quote, name)
			})
			if at >= 0 {
				cited = append(cited, refs[at])
			}
		}
		paired := topologyComparisonEvidence(cited)
		if len(paired) == 2 {
			finding.Kind, finding.Source, finding.Evidence = "checked", "local_rules", paired
			relation := "一致"
			if targetAssetNameKey(imageName) != targetAssetNameKey(textName) {
				finding.Kind, relation = "defect", "不一致"
			} else if strings.TrimSpace(imageName) != strings.TrimSpace(textName) {
				relation = "按同义词归一后一致"
			}
			if finding.Place == "" {
				finding.Place = cited[0].Location
			}
			finding.Text = "资产 " + finding.Subject + " 的名称" + relation + "，图中为「" +
				imageName + "」，正文为「" + textName + "」。"
			return finding
		}
	}
	finding.Kind = "pending"
	subject := finding.Subject
	if subject == "" {
		subject = "资产"
	}
	finding.Text = subject + "缺少可定位的原图资产名称或正文名称，需复核。"
	return finding
}

// verifyTopologyScopeFindings 用途 核实本地规则要求的拓扑范围和报告正文发现。
// 参数 item 为通用引文校验后的资产结论。
// 返回值 保留有原文支持的结论，缺少必要依据时转为具体待核。
func verifyTopologyScopeFindings(item Result) Result {
	var adjustments []filingAdjustment
	item.findings = slices.Clone(item.findings)
	for i, finding := range item.findings {
		if isTopologyAssetComparisonField(finding.Field) {
			continue
		}
		valid, applies := topologyScopeEvidence(finding)
		if !applies {
			continue
		}
		original := finding.Text
		if !valid && finding.Kind != "pending" && finding.Kind != "compare" {
			finding.Kind = "pending"
			finding.Text = "图文或报告原文缺少本项可定位依据，待核：" + original
			item.findings[i] = finding
		}
		adjustments = append(adjustments, filingAdjustment{original, finding})
	}
	return reconcileFilingResult(item, adjustments)
}

// topologyScopeEvidence 用途 判断 R02 新旧子项是否具备对应的报告正文或图文双证。
// 参数 finding 为原件引用已经逐字校验的单条发现。
// 返回值 证据是否完整，以及字段是否属于此处新增的 R02 核验范围。
func topologyScopeEvidence(finding reviewFinding) (valid, applies bool) {
	if finding.Code != "R02" {
		return false, false
	}
	switch finding.Field {
	case "topology_asset_location", "topology_network_structure", "topology_network_interconnection", "topology_network_boundary":
		paired := pairedTopologyAssetEvidence(finding.Evidence, finding.Subject)
		if finding.Kind == "defect" || finding.Kind == "cross_defect" {
			return hasDistinctTopologyFacts(paired), true
		}
		return len(paired) > 0, true
	case "report_physical_environment", "report_network_structure", "report_network_boundary",
		"report_security_measures", "report_equipment_deployment":
		return slices.ContainsFunc(finding.Evidence, func(ref Evidence) bool {
			return ref.Kind == "" && ref.AttachmentID != "" &&
				ref.Location != "" && strings.TrimSpace(ref.Quote) != ""
		}), true
	default:
		return false, false
	}
}

// hasDistinctTopologyFacts 用途 确认明确图文差异至少需要双方有不同实填叙述。
// 参数 paired 为同一报告同一实际设备或区域的图文证据。
// 返回值 任一侧缺失或双侧实际引文归一后相同均返回假。
func hasDistinctTopologyFacts(paired []Evidence) bool {
	for _, image := range paired {
		if image.Kind != "image" {
			continue
		}
		for _, written := range paired {
			if written.Kind == "" && image.materialKey() == written.materialKey() &&
				comparable(image.Quote) != comparable(written.Quote) {
				return true
			}
		}
	}
	return false
}

// topologyReportReferences 用途 排除备案表和其他类别原件对 R02 图文或正文的替代。
// 参数 refs、citations、index 为已核对的引用、本项使用的模型引用与当前来源。
// 返回值 仅保留可追溯到当前请求中定级报告的引用。
func topologyReportReferences(refs []Evidence, citations []aiCitation, index map[string]preparedSource) []Evidence {
	return slices.DeleteFunc(slices.Clone(refs), func(ref Evidence) bool {
		return !slices.ContainsFunc(citations, func(citation aiCitation) bool {
			source, ok := index[citation.SourceID]
			return ok && source.Prompt.Category == report && source.Ref.materialKey() == ref.materialKey() &&
				source.Ref.Location == ref.Location
		})
	})
}

// topologyScopedStatement 用途 区分已结构化的图文事项与无具体字段的整体结论。
// 参数 findings、line 为已核对的发现和相关案语。
// 返回值 案语对应已处理的 R02 事项时为真。
func topologyScopedStatement(findings []reviewFinding, line string) bool {
	return slices.ContainsFunc(findings, func(finding reviewFinding) bool {
		_, applies := topologyScopeEvidence(finding)
		return applies &&
			(strings.Contains(line, strings.TrimRight(finding.Text, "。")) ||
				strings.Contains(finding.Text, strings.TrimRight(line, "。")))
	})
}

// reconcileTopologyAssetClaims 用途 用逐项图文证据代替未核验的设备比对概述。
// 参数 item、adjustments 为资产规则结果及已降为待核的具体发现。
// 返回值 保留独立资产缺陷，只用有同设备双证的明细确认图文对照。
func reconcileTopologyAssetClaims(item Result, adjustments []filingAdjustment) Result {
	var kept []string
	var claimedMatch, claimedDefect, claimedCount bool
	for _, line := range protectionMessageLines(item.Message) {
		if !protectionPendingLine(line) && topologyCountComparisonClaim(line) {
			claimedCount = true
			continue
		}
		if !protectionPendingLine(line) && !topologyScopedStatement(item.findings, line) && strings.Contains(line, "拓扑") &&
			containsOne(line, []string{"正文", "图文", "描述"}) {
			switch {
			case containsOne(line, []string{"不一致", "不匹配", "不符", "冲突", "存在差异"}):
				claimedDefect = true
				continue
			case containsOne(line, []string{"一致", "相符", "对应", "已核对"}):
				claimedMatch = true
				continue
			}
		}
		kept = append(kept, line)
	}
	if !claimedMatch && !claimedDefect && !claimedCount {
		return reconcileFilingResult(item, adjustments)
	}
	item.Message = strings.Join(kept, "\n")
	var confirmedMatch, confirmedDefect bool
	for _, finding := range item.findings {
		if !isTopologyAssetComparisonField(finding.Field) {
			continue
		}
		switch finding.Kind {
		case "checked":
			confirmedMatch = true
		case "defect", "cross_defect":
			confirmedDefect = true
		default:
			continue
		}
		if finding.Field != topologyAssetCountField {
			adjustments = append(adjustments, filingAdjustment{finding.Text, finding})
		}
	}
	if claimedCount && !slices.ContainsFunc(adjustments, func(change filingAdjustment) bool {
		return change.finding.Field == topologyAssetCountField
	}) {
		index := slices.IndexFunc(item.findings, func(finding reviewFinding) bool {
			return finding.Field == topologyAssetCountField &&
				(finding.Kind == "pending" || finding.Kind == "compare")
		})
		if index < 0 {
			item.findings = append(item.findings, reviewFinding{
				Kind: "pending", Code: "R02", Field: topologyAssetCountField, Evidence: item.Evidence,
				Text: "设备图文数量缺少逐项对应的实填依据，需复核。",
			})
			index = len(item.findings) - 1
		}
		adjustments = append(adjustments, filingAdjustment{finding: item.findings[index]})
	}
	if (claimedMatch && !confirmedMatch || claimedDefect && !confirmedDefect) && len(adjustments) == 0 {
		finding := reviewFinding{Kind: "pending", Code: "R02", Field: "topology_asset_identity",
			Text:     "拓扑图和报告正文需要逐项核对设备资产，当前缺少同设备的可定位图文双证。",
			Evidence: item.Evidence}
		item.findings = append(item.findings, finding)
		adjustments = append(adjustments, filingAdjustment{finding: finding})
	}
	return reconcileFilingResult(item, adjustments)
}

// topologyCountComparisonClaim 用途 识别需要由逐设备数量证据支持的旧式规则说明。
// 参数 line 为模型返回的单条规则概述。
// 返回值 同时声称图文对应关系和设备数量时为真。
func topologyCountComparisonClaim(line string) bool {
	diagramAndText := strings.Contains(line, "图文") ||
		strings.Contains(line, "拓扑") && containsOne(line, []string{"正文", "描述"})
	return diagramAndText && containsOne(line, []string{"台数", "数量", "设备数"}) &&
		containsOne(line, []string{"一致", "相符", "不符", "对应", "已核对", "不同", "冲突", "差异"})
}

// appendSummaryTopologyAssetSources 用途 让终审继续引用已经读到原图的报告设备原文。
// 参数 files、sources 为前序已审材料和终审的现有引用表。
// 返回值 可供模型请求和服务端统一核验的原文表。
func appendSummaryTopologyAssetSources(files []reviewedDocument, sources []preparedSource) []preparedSource {
	observed := make(map[materialKey]bool)
	for _, source := range sources {
		if source.Prompt.RuleID == "assets" && topologyImageObservation(source.Ref) {
			observed[source.Ref.materialKey()] = true
		}
	}
	for _, file := range files {
		if observed[file.doc.materialKey()] {
			sources = append(sources, topologyAssetTextSources(file.doc, len(sources))...)
		}
	}
	return sources
}
