package filingaudit

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
)

const topologyAssetComparisonPrompt = `
【定级报告拓扑设备图文对照】
在 items.assets.findings 按设备或图例明确的同类设备组逐项填写。code 用 R02，subject 填可辨设备名称或实际类别，place 填图中位置。
field 使用 topology_asset_identity、topology_asset_count 或 topology_asset_location。图、文引文中都要带有 subject 指定的实际设备名称或类别。双方同口径内容一致写 checked，有明确差异写 defect。
用 topology_asset_identity 分别核对同一设备的简称和型号，用 topology_asset_location 核对所属区域。每个字段确认一致或有差异时，都要引用原图观察和网络拓扑描述中各自的实际值。
标为“本机 OCR 标签（仅供待核）”的内容只用于定位候选设备和待核字段。只有 OCR 或原图未辨明实际字段值时按 pending 列出，可引用本机标签的原图位置。分开的标签不能推断连线、边界或设备归属。
图例未给出台数、设备只局部可辨或一侧没有实填记载时，在对应设备及字段单列 pending，保留已经核实的其他字段。引用设备组真实标注，图标个数不能当作台数。
核对数量时，两侧逐字引文均须包含设备标识或同类设备组名称、其明确分区以及实际数量和单位。明确设备编号无分区时仍可引用该编号及实数。
`

// topologyAssetTextSources 用途 为同一报告的图文核对保留可定位的 R02 设备描述。
// 参数 doc 为来源报告，ordinal 为新证据编号的起点。
// 返回值 分配独立编号的脱敏原文证据，优先保留明确的网络拓扑描述。
func topologyAssetTextSources(doc Document, ordinal int) []preparedSource {
	if doc.Kind != report {
		return nil
	}
	sections := proofSourceSections(doc)
	var specific, r02 []preparedSource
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
		// 续审和终审只需实际设备出处，避免重送整个报告。
		source := aiSource(0, doc, line.Location)
		source.Prompt.RuleID = "assets"
		source.Prompt.Text = findingText(text, 360)
		source.Ref.Quote = source.Prompt.Text
		if explicit && len(specific) < 6 {
			specific = append(specific, source)
		} else if !explicit && len(r02) < 6 {
			r02 = append(r02, source)
		}
	}
	sources := slices.Concat(specific, r02[:min(len(r02), 6-len(specific))])
	for i := range sources {
		sources[i].Prompt.ID = "TS" + strconv.Itoa(ordinal+i+1)
	}
	return sources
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
		"数据库", "探针", "网闸", "审计设备", "密码机", "无线控制器", "接入点", "switch", "router",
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
	return topologyComparisonEvidence(refs)
}

// guardTopologyAssetResult 用途 对模型的逐设备资产结论统一应用真实图文双证要求。
// 参数 item 为通用门禁验证过的规则级结论和逐项引用。
// 返回值 保留证实的逐项双证，不能证实的结论降为待核。
func guardTopologyAssetResult(item Result) Result {
	if item.RuleID != "assets" {
		return item
	}
	var adjustments []filingAdjustment
	for i, finding := range item.findings {
		if !strings.HasPrefix(finding.Field, "topology_asset_") ||
			!slices.Contains([]string{"checked", "defect", "cross_defect"}, finding.Kind) {
			continue
		}
		refs := pairedTopologyAssetEvidence(finding.Evidence, finding.Subject)
		if finding.Field == topologyAssetCountField {
			original := finding.Text
			finding = verifyTopologyAssetCount(finding, refs)
			item.findings[i] = finding
			item.Evidence = appendUniqueTopologyEvidence(item.Evidence, finding.Evidence...)
			adjustments = append(adjustments, filingAdjustment{original, finding})
			continue
		}
		if len(refs) > 0 && !slices.ContainsFunc(finding.Evidence, isTopologyOCRHint) {
			item.findings[i].Evidence = refs
			item.Evidence = appendUniqueTopologyEvidence(item.Evidence, refs...)
			continue
		}
		original := finding.Text
		subject := finding.Subject
		if subject == "" {
			subject = "设备资产"
		}
		finding.Kind = "pending"
		finding.Text = subject + "的图文对应缺少同一报告的可定位原图或设备描述，需复核。"
		item.findings[i] = finding
		adjustments = append(adjustments, filingAdjustment{original, finding})
	}
	return reconcileTopologyAssetClaims(item, adjustments)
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
		if !protectionPendingLine(line) && strings.Contains(line, "拓扑") &&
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
		if !strings.HasPrefix(finding.Field, "topology_asset_") {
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
