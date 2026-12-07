package filingaudit

import (
	"regexp"
	"slices"
	"strings"
)

var topologyCountGapNames = regexp.MustCompile(
	`(?:拓扑图中|图中|图上|图内|拓扑图[^，。；：]{0,20}列出)` +
		`([^，,。；：\n]+?)(?:等)?[，,]?\s*(?:均)?(?:未标注|未注明|未列明|未给出|没有标注)` +
		`(?:实际|设备)?(?:节点数|台数|数量)`)

var topologyCountTextLocation = regexp.MustCompile(
	`正文\s*第\s*([0-9]+)\s*段|第\s*([0-9]+)\s*段\s*正文`)

var topologyCountFigureLocation = regexp.MustCompile(`第\s*([0-9]+)\s*段(?:的)?(?:内嵌)?(?:拓扑图|图中|图上)`)
var topologyCountFigureZone = regexp.MustCompile(
	`拓扑图[ ·]*([\p{Han}A-Za-z0-9_-]{1,13}?(?:区域|分区|网段|机房|区)|DMZ)(?:内|中)?(?:列出|列|[,，。:：]|$)`)
var topologyCountGenericPosition = regexp.MustCompile(`(?:实际)?(?:设备)?(?:台数|数量)和部署位置待人工核对[。.]?$`)

var topologyCountZoneLabel = regexp.MustCompile(
	`(?:^|[ ·：:，,；;。、|\n(（])((?:[\p{Han}A-Za-z0-9_-]{1,13}(?:区域|分区|网段|机房|区)|DMZ))(?:$|[（(：:，,])`)

var topologyInventoryNodeCount = regexp.MustCompile(`(?:等)?\s*[0-9]+\s*(?:个)?(?:节点|类设备)$`)

var topologyCountInventoryZone = regexp.MustCompile(
	`^([\p{Han}A-Za-z0-9_-]{1,13}?(?:区域|分区|网段|机房|区)|DMZ)(?:内)?(?:包含|包括)([^，,。；;：:\n]+)[。.]?$`)
var topologyCountInventoryNamedGap = regexp.MustCompile(
	`^(?:(?:定级)?报告第\s*[1-9][0-9]*\s*段)?(?:拓扑图中(?:的)?|图中)([^，,。；]+?)等(?:节点|设备|组件)(?:的)?` +
		`(?:实际)?(?:数量|台数)(?:不可辨|无法辨认|未标注|不清)[，,](?:需|须)(?:人工)?(?:确认|复核)` +
		`(?:实际)?(?:资产|设备|节点)?(?:数量|台数)[。.]?$`)
var topologyCountInventoryGenericGap = regexp.MustCompile(
	`^(?:拓扑图中|图中)(?:仅|只)(?:标出|列出|标明)(?:资产|设备)(?:组)?名称(?:与|和|及)(?:组件名|设备名)[，,]` +
		`(?:未见可逐一辨认的数量|未标注实际数量)[，,](?:需|须)(?:人工)?(?:复核|核对|确认)(?:实际)?(?:台数|数量)[。.]?$`)

var topologyObservedCountNames = regexp.MustCompile(
	`^(?:(?:定级)?报告)?(?:第\s*[1-9][0-9]*\s*段(?:的)?)?(?:内嵌)?(?:拓扑图(?:中|上)?|图中|图上)` +
		`(?:(?:标注|显示|注明|记载)[^，,。；;]+[，,]\s*)?([^，,。；;]+?)等(?:实际)?(?:节点)?` +
		`(?:数量|台数)(?:(?:无法确认|不可辨|未读清|无法辨认|未注明)[，,]\s*` +
		`(?:需|须)(?:人工)?(?:复核|核实|确认)(?:实际|图中)?(?:设备|资产)?(?:名称与)?(?:节点)?(?:数量|台数)|` +
		`待(?:人工)?(?:复核|核实|确认))[。.]?$`)
var topologyObservedZoneName = regexp.MustCompile(
	`^(?:内|外|边界|终端|[\p{Han}A-Za-z0-9_-]{1,13}(?:区|网段|机房))` +
		`(?:[（(][\p{Han}A-Za-z0-9_-]{1,8}[）)])?$`)

type topologyCountGap struct {
	position   int
	image      Evidence
	names      []string
	key        string
	zone       string
	textSource string
	originals  []reviewFinding
}

// publishTopologyCountFindings 用途 在最终发布时用明确的原件数量结案，并收拢同一图的重复待核。
// 参数 check 为待发布资产规则，docs 为本次实际比对的原件。
// 返回值 无。调整后的逐项、问题卡和规则说明共用同一结论。
func publishTopologyCountFindings(check *Result, docs []Document) {
	check.findings = slices.Clone(check.findings)
	var changes []filingAdjustment
	paragraphs := make(map[materialKey][]topologyAssetParagraph)
	for i, finding := range check.findings {
		if !isPendingTopologyCount(finding) {
			continue
		}
		refs := pairedTopologyAssetEvidence(finding.Evidence, finding.Subject)
		if !topologyPendingCountHasSharedScope(finding.Subject, refs) {
			refs = fullReportTopologyCountEvidence(finding, docs, paragraphs)
			if len(refs) == 0 {
				continue
			}
		}
		resolved := verifyTopologyAssetCount(finding, refs)
		if resolved.Kind != "pending" {
			check.findings[i] = resolved
			changes = append(changes, filingAdjustment{original: finding.Text, finding: resolved})
		}
	}
	gaps := groupTopologyCountGaps(check.findings)
	var dropped []string
	for _, gap := range gaps {
		if !topologyImageNames(gap.image, gap.names) {
			continue
		}
		published := gap.originals[0]
		published.Subject, published.Place = strings.Join(gap.names, "、"), gap.zone
		published.Text = published.Subject + "缺少同范围、同口径的图文数量。请在定级报告的设备部署说明及拓扑图中注明设备台数、集群节点数或逻辑节点的统计口径。"
		published.Evidence = topologyCountContext(gap, docs)
		check.findings[gap.position] = published
		for _, original := range gap.originals {
			dropped = append(dropped, original.Text)
		}
		changes = append(changes, filingAdjustment{finding: published})
	}
	if len(changes) != 0 {
		check.findings = slices.DeleteFunc(check.findings, func(finding reviewFinding) bool { return finding.Kind == "" })
		reconcilePublishedTopologyCounts(check, changes, dropped, gaps, docs)
	}
	publishReportTopologyCount(check, docs)
}

// isPendingTopologyCount 用途 限定可由原件进一步核验的设备数量待核项。
// 参数 finding 为已通过引用门禁的资产发现。
// 返回值 有单项设备对象且只涉及本规则数量时为真。
func isPendingTopologyCount(finding reviewFinding) bool {
	return finding.Field == topologyAssetCountField && finding.Subject != "" && finding.ForRule == "" &&
		(finding.Kind == "pending" || finding.Kind == "compare")
}

// topologyPendingCountHasSharedScope 用途 核实从待核转为确定结论的范围证据。
// 参数 subject 为实际核对的设备名，refs 为同一报告中通过来源核验的图文引文。
// 返回值 双方的确定数量均明确归属于同一设备分区时为真。
func topologyPendingCountHasSharedScope(subject string, refs []Evidence) bool {
	image, _, imageOK := topologyAmountSide(refs, subject, "image")
	text, _, textOK := topologyAmountSide(refs, subject, "")
	return imageOK && textOK && image.zone != "" && image.zone == text.zone
}

// groupTopologyCountGaps 用途 以同一原图、实际设备集及已知范围归并相同补证要求。
// 参数 findings 为发布中的结构化结果，确认能归并的重复项置空。
// 返回值 保留首次出现位置及各组原始说明，范围有歧义时继续分别发布。
func groupTopologyCountGaps(findings []reviewFinding) []topologyCountGap {
	var candidates []topologyCountGap
	for i, finding := range findings {
		if gap, ok := pendingTopologyCountGap(i, finding); ok {
			candidates = append(candidates, gap)
		}
	}
	var groups []topologyCountGap
	for _, gap := range candidates {
		match := -1
		for j, prior := range groups {
			if !sameTopologyCountImageAssets(prior, gap) || !compatibleTopologyCountScope(prior, gap, candidates) {
				continue
			}
			if match >= 0 {
				match = -1
				break
			}
			match = j
		}
		if match < 0 || !topologyImageNames(groups[match].image, gap.names) && !topologyImageNames(gap.image, gap.names) {
			groups = append(groups, gap)
			continue
		}
		prior := &groups[match]
		prior.originals = append(prior.originals, gap.originals...)
		if !topologyImageNames(prior.image, prior.names) {
			prior.image = gap.image
		}
		if prior.zone == "" {
			prior.zone = gap.zone
		}
		if prior.textSource == "" {
			prior.textSource = gap.textSource
		}
		findings[gap.position] = reviewFinding{}
	}
	return groups
}

// sameTopologyCountImageAssets 用途 限制待核归并到同一原件、裁切和同一设备集合。
// 参数 first、second 为两个数量待核的定位及对象。
// 返回值 物理图源和实际设备集合完全对应时为真。
func sameTopologyCountImageAssets(first, second topologyCountGap) bool {
	return first.key == second.key && typedIssueAnchor(first.image) == typedIssueAnchor(second.image)
}

// compatibleTopologyCountScope 用途 检查同图同名设备的分区及原文是否唯一对应。
// 参数 first、second 为待比较范围，candidates 为同图所有可能的数量待核。
// 返回值 已知范围与原文不冲突，缺少限定的一侧可唯一归属时为真。
func compatibleTopologyCountScope(first, second topologyCountGap, candidates []topologyCountGap) bool {
	zoneA, zoneB := comparable(first.zone), comparable(second.zone)
	scopeA, scopeB := first.textSource, second.textSource
	if zoneA != "" && zoneB != "" && zoneA != zoneB ||
		scopeA != "" && scopeB != "" && scopeA != scopeB {
		return false
	}
	return !slices.ContainsFunc(candidates, func(other topologyCountGap) bool {
		if !sameTopologyCountImageAssets(first, other) {
			return false
		}
		zone := comparable(other.zone)
		scope := other.textSource
		return zoneA != zoneB && zone != "" && zone != zoneA && zone != zoneB ||
			scopeA != scopeB && scope != "" && scope != scopeA && scope != scopeB
	})
}

// pendingTopologyCountGap 用途 读取明确点名的数量缺证设备及唯一原图出处。
// 参数 position、finding 为量核明细在终态中的下标及内容。
// 返回值 有明确原图与设备范围时返回可比较的待核项。
func pendingTopologyCountGap(position int, finding reviewFinding) (topologyCountGap, bool) {
	if !isPendingTopologyCount(finding) || topologyCountHasIndependentPosition(finding.Text) {
		return topologyCountGap{}, false
	}
	names, key := namedTopologyCountGap(finding.Text)
	gap := topologyCountGap{position: position, originals: []reviewFinding{finding}}
	for _, ref := range finding.Evidence {
		if !topologyImageObservation(ref) {
			continue
		}
		if gap.image.Location != "" && typedIssueAnchor(gap.image) != typedIssueAnchor(ref) {
			return topologyCountGap{}, false
		}
		if gap.image.Location == "" || len(names) != 0 && topologyImageNames(ref, names) {
			gap.image = ref
		}
	}
	if key == "" {
		names, key, gap.zone = matchingTopologyInventory(gap.image, finding.Text)
		if key == "" {
			names, key = topologyDeviceSet(finding.Subject)
			if key == "" || !topologyImageNames(gap.image, names) {
				return topologyCountGap{}, false
			}
		}
	}
	gap.names, gap.key = names, key
	if zone := topologyCountFigureZone.FindStringSubmatch(finding.Place); len(zone) > 0 {
		gap.zone = zone[1]
	} else if gap.zone == "" {
		if zone := topologyCountZoneLabel.FindStringSubmatch(finding.Place); len(zone) > 0 {
			gap.zone = zone[1]
		}
	}
	if zones := topologyCountZoneLabel.FindAllStringSubmatch(gap.image.Quote, 2); gap.zone == "" &&
		len(zones) == 1 && topologyImageNames(gap.image, names) {
		gap.zone = zones[0][1]
	}
	if where := topologyCountTextLocation.FindStringSubmatch(finding.Text); len(where) > 0 {
		gap.textSource = "第 " + where[1] + where[2] + " 段"
	}
	for _, ref := range finding.Evidence {
		if ref.Kind != "" || ref.Location == "" || ref.materialKey() != gap.image.materialKey() {
			continue
		}
		if gap.textSource != "" && gap.textSource != ref.Location {
			return topologyCountGap{}, false
		}
		gap.textSource = ref.Location
	}
	return gap, gap.image.Location != ""
}

// matchingTopologyInventory 用途 核对案语描述的范围是否对应同一裁切的设备清单。
// 参数 ref 为真实图像观察，message 为只描述数量缺证的案语。
// 返回值 设备名称、比较键及实际分区。无法确认同一清单时均为空。
func matchingTopologyInventory(ref Evidence, message string) ([]string, string, string) {
	names, key, zone := citedTopologyInventory(ref.Quote, message)
	if key != "" || ref.VisualRegionID == "" {
		return names, key, zone
	}
	if names, key, zone = topologyNamedCountInObservedZone(ref, message); key != "" {
		return names, key, zone
	}
	inventory := topologyCountInventoryZone.FindStringSubmatch(strings.TrimSpace(ref.Quote))
	if len(inventory) == 0 {
		return nil, "", ""
	}
	names, key = topologyDeviceSet(strings.TrimSuffix(strings.TrimSpace(inventory[2]), "."))
	if len(names) < 2 {
		return nil, "", ""
	}
	message = strings.TrimSpace(message)
	named := topologyCountInventoryNamedGap.FindStringSubmatch(message)
	if topologyCountInventoryGenericGap.MatchString(message) || len(named) != 0 &&
		slices.ContainsFunc(names, func(name string) bool { return comparable(name) == comparable(named[1]) }) {
		return names, key, inventory[1]
	}
	return nil, "", ""
}

// topologyNamedCountInObservedZone 用途 通过原图列明的设备名和分区确认数量待核的范围。
// 参数 ref、message 为真实区域观察及只针对数量无法辨认的案语。
// 返回值 同一分区明确点名的设备、比较键和分区名称，不把图上总数当成实际台数。
func topologyNamedCountInObservedZone(ref Evidence, message string) ([]string, string, string) {
	message = issueStatusPrefix.ReplaceAllString(strings.TrimSpace(message), "")
	message = issueNumber.ReplaceAllString(message, "")
	match := topologyObservedCountNames.FindStringSubmatch(message)
	if len(match) != 2 {
		return nil, "", ""
	}
	names, key := topologyDeviceSet(match[1])
	if len(names) < 2 {
		return nil, "", ""
	}
	zone := ""
	for _, clause := range strings.FieldsFunc(ref.Quote, func(r rune) bool {
		return strings.ContainsRune("。；;\n", r)
	}) {
		name, list, found := strings.Cut(strings.ReplaceAll(clause, "：", ":"), ":")
		name = strings.TrimSpace(name)
		if !found || !topologyObservedZoneName.MatchString(name) {
			continue
		}
		observed, _ := topologyDeviceSet(list)
		matches := !slices.ContainsFunc(names, func(device string) bool {
			return !slices.ContainsFunc(observed, func(candidate string) bool {
				return comparable(device) == comparable(candidate)
			})
		})
		if matches && zone != "" {
			return nil, "", ""
		}
		if matches {
			zone = name
		}
	}
	if zone == "" {
		return nil, "", ""
	}
	return names, key, zone
}

// citedTopologyInventory 用途 以原图观察中的设备清单对照模型点名的同组设备。
// 参数 quote 为原图观察，message 为数量证据不足的说明。
// 返回值 双方都列出的原图设备、比较键与实际分区，图示节点总数不作为设备数量。
func citedTopologyInventory(quote, message string) ([]string, string, string) {
	if !containsOne(message, []string{"台数", "数量", "节点数"}) ||
		!containsOne(message, []string{"未列", "待核", "无法辨认", "需核实", "未说明", "无法确认", "不明"}) {
		return nil, "", ""
	}
	zone, raw, found := strings.Cut(strings.ReplaceAll(quote, "：", ":"), ":")
	if !found {
		return nil, "", ""
	}
	prefix := strings.TrimSuffix(strings.TrimSpace(zone), "定级")
	area := topologyCountZoneLabel.FindStringSubmatch(prefix)
	end := strings.IndexAny(raw, ",，。；;\n")
	if len(area) == 0 || end < 0 {
		return nil, "", ""
	}
	names, _ := topologyDeviceSet(topologyInventoryNodeCount.ReplaceAllString(strings.TrimSpace(raw[:end]), ""))
	if len(names) < 2 {
		return nil, "", ""
	}
	names = slices.DeleteFunc(names, func(name string) bool {
		return !containsTopologyAssetSubject(message, name)
	})
	names, key := topologyDeviceSet(strings.Join(names, "、"))
	return names, key, area[1]
}

// topologyCountHasIndependentPosition 用途 识别一句数量说明中另有部署位置或分区待核。
// 参数 text 为当前原件案语。
// 返回值 有独立位置描述或核实要求时为真，泛称数量和位置均待人工核对除外。
func topologyCountHasIndependentPosition(text string) bool {
	text = topologyCountGenericPosition.ReplaceAllString(strings.TrimSpace(text), "")
	return containsOne(text, []string{"部署位置", "位置待核", "所在区域", "区域待核", "分区待核"})
}

// namedTopologyCountGap 用途 从明确缺量陈述提取设备原名，按同一组设备比较不同写法。
// 参数 message 为有可定位原图的事项案语。
// 返回值 原名及顺序无关的比对键，未明确点名时无键。
func namedTopologyCountGap(message string) ([]string, string) {
	matches := topologyCountGapNames.FindAllStringSubmatch(message, 2)
	if len(matches) != 1 {
		return nil, ""
	}
	return topologyDeviceSet(matches[0][1])
}

// topologyDeviceSet 用途 保留实际设备原名并生成忽略列举顺序的比较键。
// 参数 value 为明确点名的单个设备或以顿号隔开的设备组。
// 返回值 原名和规范化键，泛称或不能划定范围时返回空。
func topologyDeviceSet(value string) ([]string, string) {
	var names, keys []string
	for _, raw := range strings.Split(value, "、") {
		name := strings.TrimSpace(raw)
		key := comparable(name)
		if len([]rune(key)) < 2 || len([]rune(key)) > 36 ||
			slices.Contains([]string{"设备", "资产", "集群", "节点", "设备资产", "部分设备"}, key) {
			return nil, ""
		}
		if !slices.Contains(keys, key) {
			names, keys = append(names, name), append(keys, key)
		}
	}
	slices.Sort(keys)
	return names, strings.Join(keys, "\x00")
}

// topologyImageNames 用途 核对用于归并的设备名称确实出现在一份原图观察里。
// 参数 ref 为已证实的图像出处，names 为待核的实际设备或设备组。
// 返回值 原图观察同时支持所有设备名时为真。
func topologyImageNames(ref Evidence, names []string) bool {
	return !slices.ContainsFunc(names, func(name string) bool {
		return !containsTopologyAssetSubject(ref.Quote, name)
	})
}

// topologyCountContext 用途 保留已核实的原图和可定位的同报告设备描述。
// 参数 gap 为待核项及已见引用，docs 为同批真实材料。
// 返回值 同图范围及已有的正文引用，按明确段落补入该报告 R02 原文。
func topologyCountContext(gap topologyCountGap, docs []Document) []Evidence {
	refs := []Evidence{gap.image}
	for _, original := range gap.originals {
		for _, ref := range original.Evidence {
			if ref.Kind == "" && ref.materialKey() == gap.image.materialKey() &&
				ref.Location != "" && ref.Quote != "" {
				refs = appendUniqueTopologyEvidence(refs, ref)
			}
		}
	}
	if gap.textSource == "" || slices.ContainsFunc(refs, func(ref Evidence) bool {
		return ref.Kind == "" && ref.Location == gap.textSource
	}) {
		return refs
	}
	for _, doc := range docs {
		if doc.Kind != report || gap.image.materialKey() != doc.materialKey() {
			continue
		}
		for _, paragraph := range topologyAssetParagraphs(doc) {
			if paragraph.location != gap.textSource {
				continue
			}
			return append(refs, doc.evidenceAt(paragraph.location, findingText(paragraph.text, 360)))
		}
	}
	return refs
}

// reconcilePublishedTopologyCounts 用途 将结构化数量结论回写到资产汇总并移除同源重复。
// 参数 check 为发布结果，changes、dropped、gaps 为已确认的调整、重复案语及实际待核范围，docs 为原件。
// 返回值 无。其他分项、执行缺口及不可归属的案语继续保留。
func reconcilePublishedTopologyCounts(check *Result, changes []filingAdjustment, dropped []string, gaps []topologyCountGap, docs []Document,
) {
	var reports []Document
	for _, doc := range docs {
		if doc.Kind == report {
			reports = append(reports, doc)
		}
	}
	lines := protectionMessageLines(check.Message)
	for _, statement := range dropped {
		lines = removeRepeatedTopologyClauses(lines, protectionMessageLines(statement))
	}
	if len(reports) == 1 {
		lines = slices.DeleteFunc(lines, func(line string) bool {
			return repeatedTopologyCountSummary(line, gaps, reports[0])
		})
	}
	check.Message = strings.Join(lines, "\n")
	*check = reconcileFilingResult(*check, changes)
	if check.Status == "manual" && !slices.ContainsFunc(check.findings, func(finding reviewFinding) bool {
		return finding.Kind != "checked"
	}) && !slices.ContainsFunc(protectionMessageLines(check.Message), func(line string) bool {
		return IsIncompleteRuleMessage(line) || !skipIssueLine(line)
	}) {
		check.Status = "pass"
	}
}

// removeRepeatedTopologyClauses 用途 归并原结论被分号拆成的连续同源说明。
// 参数 lines 为汇总案语，clauses 为某个已被替换数量事项的全部子句。
// 返回值 仅删除完整匹配的连续说明，保留孤立子句与独立结论。
func removeRepeatedTopologyClauses(lines, clauses []string) []string {
	if len(clauses) == 0 {
		return lines
	}
	for i := 0; i+len(clauses) <= len(lines); {
		if slices.EqualFunc(lines[i:i+len(clauses)], clauses, func(line, clause string) bool {
			return auditIssueTextKey(line) == auditIssueTextKey(clause)
		}) {
			lines = slices.Delete(lines, i, i+len(clauses))
			continue
		}
		i++
	}
	return lines
}

// repeatedTopologyCountSummary 用途 识别同一图段及设备组已经归并的旧汇总案语。
// 参数 line 为原资产汇总，gaps 为仍待核设备，doc 为唯一可归属的原报告。
// 返回值 只有本行纯属已归并数量比较时为真。
func repeatedTopologyCountSummary(line string, gaps []topologyCountGap, doc Document) bool {
	if topologyCountHasIndependentPosition(line) ||
		containsOne(line, []string{"不一致", "不符", "冲突", "一致", "另有", "另外", "同时", "建议"}) {
		return false
	}
	figure := topologyCountSummaryFigure(line, doc)
	if figure == "" {
		return false
	}
	_, named := namedTopologyCountGap(line)
	explicitZone := topologyCountFigureZone.FindStringSubmatch(line)
	written := topologyCountTextLocation.FindStringSubmatch(line)
	return slices.ContainsFunc(gaps, func(gap topologyCountGap) bool {
		zone, key := "", named
		if named == "" {
			_, key, zone = matchingTopologyInventory(gap.image, line)
		}
		if len(explicitZone) != 0 {
			zone = explicitZone[1]
		}
		sameWritten := len(written) == 0 || gap.textSource == "第 "+written[1]+written[2]+" 段"
		return topologyImageNames(gap.image, gap.names) && gap.key == key &&
			comparable(zone) == comparable(gap.zone) && sameWritten &&
			visualLocationIncludes(figure, gap.image.Location)
	})
}

// topologyCountSummaryFigure 用途 将数量摘要归到唯一可信的 Word 拓扑图位置。
// 参数 message 为报告资产摘要，doc 为唯一有归属的报告。
// 返回值 同段仅一图，或者未点段号而整份报告只有一图时返回实际位置。
func topologyCountSummaryFigure(message string, doc Document) string {
	paragraph := ""
	if location := topologyCountFigureLocation.FindStringSubmatch(message); len(location) > 0 {
		paragraph = "第 " + location[1] + " 段"
	}
	var figures []string
	for _, entry := range doc.Lines {
		if paragraph != "" && entry.Location != paragraph {
			continue
		}
		images := entry.TopologyImages
		if paragraph != "" && len(images) == 0 {
			images = entry.WordImages
		}
		for _, name := range images {
			figures = append(figures, entry.Location+" · 内嵌图像 "+name)
		}
	}
	if len(figures) == 1 {
		return figures[0]
	}
	return ""
}
