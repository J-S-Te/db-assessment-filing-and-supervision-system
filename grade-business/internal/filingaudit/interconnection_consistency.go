package filingaudit

import (
	"regexp"
	"slices"
	"strings"
)

const interconnectionConsistencyField = "filing_interconnection_consistency"

const interconnectionReviewPending = "网络互联情况需按同一对象、范围和时点核对无互联声明与实际连接依据。"

var selectedInterconnectionOption = regexp.MustCompile(selectedFilingOptionPrefix)
var filingInterconnectionPeer = regexp.MustCompile("[（(]([^（）()]+)[）)]$")

type interconnectionClaims struct {
	present, absent, related, exchange []Evidence
}

// claimsInterconnectionConflict 用途 识别未标注字段的旧式互联冲突结论。
// 参数 line 为本规则的一条模型结论。
// 返回值 结论明确涉及互联事实冲突时为真。
func claimsInterconnectionConflict(line string) bool {
	return containsOne(line, []string{"R03-05", "互联", "联网", "连接", "专线", "接入互联网", "接口调用"}) &&
		containsOne(line, []string{"矛盾", "冲突", "不一致", "不符", "不相符"})
}

// PlanInterconnectionSubchecks 用途 核对同一备案对象的互联实填、报告原文和已核验的拓扑观察。
// 参数 docs 为本批原件，observations 为视觉阶段直接返回的完整拓扑观察。
// 返回值 属于现有业务描述规则的证实矛盾或需要补核的回执。
func PlanInterconnectionSubchecks(docs []Document, observations []Evidence) []AuditSubcheck {
	forms, reports := splitFormReports(docs)
	var plan []AuditSubcheck
	paired := make(map[materialKey]bool)
	for _, doc := range forms {
		groups := filingSubcheckTables(doc, 2)
		other := identityReportForForm(doc, forms, reports)
		if semantic := semanticPairedReport(doc, forms, reports); semantic.Kind == report {
			other = semantic
		}
		if len(groups) == 1 && other.Kind != "" {
			claims := reportClaims(other, observations)
			if interconnectionSameObject(doc, other) && !interconnectionDifferentPeriod(doc, other) {
				paired[other.materialKey()] = true
				plan = append(plan, formInterconnectionSubchecks(doc, groups[0], claims, true)...)
				continue
			}
			plan = append(plan, unpairedInterconnectionSubcheck(doc, groups[0], claims)...)
		}
		for _, group := range groups {
			plan = append(plan, formInterconnectionSubchecks(doc, group, interconnectionClaims{}, false)...)
		}
	}
	for _, doc := range reports {
		if paired[doc.materialKey()] || hasAmbiguousObjectNumbers([]Document{doc}) {
			continue
		}
		claims := reportClaims(doc, observations)
		if len(claims.present) != 0 && len(claims.absent) != 0 {
			plan = append(plan, interconnectionConflict(doc, claims.present[0], claims.absent[0]))
		}
	}
	return plan
}

// interconnectionSameObject 用途 验证候选原件有共同的定级对象。
// 参数 left 为备案表，right 为候选定级报告。
// 返回值 双方唯一实填对象编号或全称相同，且材料没有相反归属时为真。
func interconnectionSameObject(left, right Document) bool {
	if !separateMaterialSources(left.evidenceAt("", ""), right.evidenceAt("", "")) ||
		hasAmbiguousObjectNumbers([]Document{left, right}) {
		return false
	}
	formNames, _ := filingTableTwoNames(left)
	leftNames, _ := valuesFor(formNames, comparable)
	rightNames, _ := valuesFor(slices.Concat(reportedLevelFields(right)["system"], reportConclusionNames(right)), comparable)
	if len(leftNames) > 1 || len(rightNames) > 1 {
		return false
	}
	if len(leftNames) == 1 && len(rightNames) == 1 {
		return leftNames[0] == rightNames[0]
	}
	id := identityObjectNumber(left)
	return id != "" && id == identityObjectNumber(right)
}

// interconnectionDifferentPeriod 用途 排除已明确属于不同定级时点的两份原件。
// 参数 left、right 为拟对照的备案表和定级报告。
// 返回值 双方分别有可比而不同的定级日期或同件定级日期有歧义时为真。
func interconnectionDifferentPeriod(left, right Document) bool {
	formDates, _ := valuesFor(crossMaterialDateFields(left)["classification_date"], strings.TrimSpace)
	reportDates, _ := valuesFor(crossMaterialDateFields(right)["classification_date"], strings.TrimSpace)
	return len(formDates) > 1 || len(reportDates) > 1 ||
		len(formDates) == 1 && len(reportDates) == 1 && formDates[0] != reportDates[0]
}

// unpairedInterconnectionSubcheck 用途 记录貌似相反但还没有共同对象依据的声明。
// 参数 doc、group 为备案表及其表二，other 为候选报告的互联事实。
// 返回值 有双边不同方向原文时保留对象归属待核项。
func unpairedInterconnectionSubcheck(doc Document, group filingSubcheckRows, other interconnectionClaims) []AuditSubcheck {
	claims, target := formInterconnectionClaims(doc, group)
	var refs []Evidence
	if len(claims.present) > 0 && len(other.absent) > 0 {
		refs = []Evidence{claims.present[0], other.absent[0]}
	} else if len(claims.absent) > 0 && len(other.present) > 0 {
		refs = []Evidence{claims.absent[0], other.present[0]}
	}
	if len(refs) == 0 || len(claims.present) > 0 && len(claims.absent) > 0 {
		return nil
	}
	return []AuditSubcheck{interconnectionPending(doc, target.Location,
		"两份材料对互联的记载不同，请先确认是否属于同一定级对象、范围和时点", refs)}
}

// reportClaims 用途 合并同一报告中的现状原文和当前批准拓扑中的确证连线。
// 参数 doc 为报告原件，observations 为视觉阶段直接返回的完整拓扑观察。
// 返回值 可用于本对象核对的正反引文，图像仅可证明明确观察到的连接。
func reportClaims(doc Document, observations []Evidence) interconnectionClaims {
	name, unique := interconnectionReportObject(doc)
	if !unique {
		return interconnectionClaims{}
	}
	claims := reportInterconnectionClaims(doc)
	for _, ref := range observations {
		if ref.materialKey() != doc.materialKey() || !topologyImageObservation(ref) ||
			!currentVisualRegion(doc, "assets", ref) || !currentInterconnectionTopology(doc, ref, name) {
			continue
		}
		if connected, _ := classifyInterconnectionText(ref.Quote); connected {
			claims.present = append(claims.present, ref)
		}
	}
	return claims
}

// currentInterconnectionTopology 用途 确认裁切属于报告中描述当前对象的拓扑段落。
// 参数 doc 为报告，ref 为完整视觉观察，name 为已知的定级对象名称。
// 返回值 观察定位可追溯，且正文范围和附近图题未指明历史、规划、示例或其他对象时为真。
func currentInterconnectionTopology(doc Document, ref Evidence, name string) bool {
	excluded := false
	for index, line := range doc.Lines {
		excluded = interconnectionExcludedSection(line.Text, name, excluded)
		if !visualLocationIncludes(line.Location, ref.Location) {
			continue
		}
		if excluded || !usableInterconnectionReportLine(line, name) {
			return false
		}
		nearby := doc.Lines[max(0, index-2):min(len(doc.Lines), index+2)]
		return !slices.ContainsFunc(nearby, func(near Line) bool {
			text := normalizeInterconnectionText(near.Text)
			return containsOne(text, []string{"拓扑", "图示", "图例"}) &&
				(interconnectionQualification.MatchString(text) || refersToAnotherInterconnectionObject(text, name))
		})
	}
	return false
}

// formInterconnectionSubchecks 用途 按同一物理表二核对实际勾选与同对象报告或拓扑证据。
// 参数 doc、group 为当前原件及物理表，other 为报告中的事实，paired 表示已确认同一对象和时点。
// 返回值 可证实的一致、矛盾或有依据的补核项。
func formInterconnectionSubchecks(doc Document, group filingSubcheckRows, other interconnectionClaims, paired bool) []AuditSubcheck {
	claims, target := formInterconnectionClaims(doc, group)
	if len(claims.present) > 0 && len(claims.absent) > 0 {
		return []AuditSubcheck{interconnectionConflict(doc, claims.present[0], claims.absent[0])}
	}
	if !paired {
		return nil
	}
	if len(claims.present) > 0 && len(other.absent) > 0 {
		return []AuditSubcheck{interconnectionConflict(doc, claims.present[0], other.absent[0])}
	}
	if len(claims.absent) > 0 && len(other.present) > 0 {
		return []AuditSubcheck{interconnectionConflict(doc, other.present[0], claims.absent[0])}
	}
	if len(other.present) > 0 && len(other.absent) > 0 {
		return []AuditSubcheck{interconnectionConflict(doc, other.present[0], other.absent[0])}
	}
	if len(claims.present)+len(claims.absent) == 0 && target.Location != "" && len(other.present) != 0 {
		return []AuditSubcheck{interconnectionPending(doc, target.Location,
			"定级报告有明确互联依据，请核对表二 07 的实际勾选或补填互联情况", other.present[:1])}
	}
	if len(claims.present) > 0 && len(other.present) == 0 && len(other.exchange) > 0 && len(other.absent) == 0 &&
		!unresolvedInterconnectionPeer(claims.present, other.exchange) {
		return []AuditSubcheck{interconnectionAgreement(doc, claims.present[0], other.exchange[0],
			"备案表表二 07 已勾选系统连接，定级报告记载与具名系统的实际数据交互，双方关于存在互联的记载一致")}
	}
	if len(claims.present) > 0 && len(other.related) > 0 &&
		unresolvedInterconnectionPeer(claims.present, other.present) {
		var refs evaluation
		refs.addEvidence(claims.present...)
		refs.addEvidence(other.related...)
		refs.addEvidence(other.present...)
		return []AuditSubcheck{interconnectionPending(doc, target.Location,
			"已定位备案表的互联对象及报告的数据库连接，请核对两方记载是否为同一对端。", refs.Evidence)}
	}
	if len(claims.present) > 0 && len(other.present) == 0 && len(other.absent) == 0 && target.Location != "" {
		return []AuditSubcheck{interconnectionPending(doc, target.Location,
			"备案表明确勾选互联，报告中缺少可对照的当前连接依据，请核对对应链路", claims.present[:1])}
	}
	if len(claims.present) > 0 && len(other.present) > 0 {
		return []AuditSubcheck{interconnectionAgreement(doc, claims.present[0], other.present[0], "两份材料均记录当前存在网络互联")}
	}
	if len(claims.absent) > 0 && len(other.absent) > 0 {
		return []AuditSubcheck{interconnectionAgreement(doc, claims.absent[0], other.absent[0], "两份材料均明确记载无网络互联")}
	}
	return nil
}

// unresolvedInterconnectionPeer 用途 判断已发现的数据库连接线索是否还需要核对表中具名的对端。
// 参数 formRefs、reportRefs 为表二实际选项及报告明确的互联陈述。
// 返回值 只有连接线索，或表中具名对端在报告确认的互联陈述中尚无对应时为真。
func unresolvedInterconnectionPeer(formRefs, reportRefs []Evidence) bool {
	if len(reportRefs) == 0 {
		return true
	}
	return slices.ContainsFunc(formRefs, func(formRef Evidence) bool {
		match := filingInterconnectionPeer.FindStringSubmatch(strings.TrimSpace(formRef.Quote))
		if len(match) < 2 || comparable(match[1]) == "" {
			return false
		}
		name := comparable(match[1])
		return !slices.ContainsFunc(reportRefs, func(reportRef Evidence) bool {
			return strings.Contains(comparable(reportRef.Quote), name)
		})
	})
}

// interconnectionAgreement 用途 记录两份原件对是否存在互联的共同结论。
// 参数 doc 为备案表原件，first 和 second 为同方向的双边引文，message 为一致口径。
// 返回值 已核对的回执，范围限于互联是否存在。
func interconnectionAgreement(doc Document, first, second Evidence, message string) AuditSubcheck {
	out := evaluation{Notes: []string{message}, Evidence: []Evidence{first, second}}
	check := plannedFieldSubcheck(doc, "business_description", interconnectionConsistencyField, "网络互联情况一致性", out)
	setFieldOccurrence(&check, doc, first.Location)
	return check
}

// interconnectionPending 用途 登记证据不足、需要人工核对的互联子项。
// 参数 doc、location 为填写格归属及位置，message 为待核原因，refs 为已确认的原文。
// 返回值 指向实际材料的待核回执。
func interconnectionPending(doc Document, location, message string, refs []Evidence) AuditSubcheck {
	out := evaluation{Manual: []string{message}, Evidence: refs}
	check := plannedFieldSubcheck(doc, "business_description", interconnectionConsistencyField, "网络互联情况一致性", out)
	setFieldOccurrence(&check, doc, location)
	return check
}

// formInterconnectionClaims 用途 从表二 07 正栏提取实际选择与明确无互联实填。
// 参数 doc、group 为备案表原件及另一对象不可混入的物理表二。
// 返回值 属于该栏的可定位双向事实，以及栏存在时的补核位置。
func formInterconnectionClaims(doc Document, group filingSubcheckRows) (interconnectionClaims, Evidence) {
	var claims interconnectionClaims
	var target Evidence
	for _, row := range group.rows {
		field, cells := filingDetailRow(row)
		if field != filingInterconnectionField {
			continue
		}
		if target.Location == "" {
			target = filingCellEvidence(doc, cells[1])
		}
		for _, cell := range cells[1:] {
			readFormInterconnectionCell(&claims, doc, cell)
		}
	}
	return claims, target
}

// readFormInterconnectionCell 用途 识别真实勾选的互联类别和可追溯的明确否定。
// 参数 claims 为当前核对事实，doc 为备案表，cell 为表二 07 原始填写格。
// 返回值 无，模板选项、含混回答或无法定位的文字不作为证明。
func readFormInterconnectionCell(claims *interconnectionClaims, doc Document, cell filingFormCell) {
	if marked := markedFilingOption.FindAllString(cell.Text, -1); len(marked) != 0 {
		for _, raw := range marked {
			choice := strings.TrimSpace(selectedInterconnectionOption.ReplaceAllString(strings.TrimSpace(raw), ""))
			connected := selectedInterconnectionLink(choice)
			appendFormInterconnectionClaim(claims, doc, cell, raw, connected, isFilingNoInterconnection(choice))
		}
		return
	}
	if strings.ContainsAny(cell.Text, "□☐☑☒✓✔√") {
		return
	}
	connected, absent := classifyInterconnectionText(cell.Text)
	appendFormInterconnectionClaim(claims, doc, cell, cell.Text, connected, absent || isFilingNoInterconnection(cell.Text))
}

// selectedInterconnectionLink 用途 确认实际勾选的是明确定义的互联类选项。
// 参数 text 为去除勾选标记和选项编号的原文。
// 返回值 有确定对端类别的连接选项，且之后只有名称等填写内容时为真。
func selectedInterconnectionLink(text string) bool {
	name := strings.TrimSpace(text)
	if end := strings.IndexAny(name, "（(：: "); end >= 0 {
		name = name[:end]
	}
	return slices.Contains([]string{"与其他行业系统连接", "与本行业其他单位系统连接", "与本单位其他系统连接"}, name)
}

// isFilingNoInterconnection 用途 按表二 07 的独立填写语境解读无互联选项或简填。
// 参数 text 为实填文字或已勾选项的文字。
// 返回值 明确填写无网络互联时为真。
func isFilingNoInterconnection(text string) bool {
	value := strings.Trim(strings.TrimSpace(text), "。；; ")
	return slices.Contains([]string{"无", "无互联", "无网络互联", "无网络互联情况", "不与其他系统连接"}, value) ||
		slices.Contains([]string{"其它独立系统", "其他独立系统"}, comparable(value))
}

// appendFormInterconnectionClaim 用途 只保留能回到 Word 中实际单段的勾选或填写引文。
// 参数 claims、doc、cell 为事实集合、原件和填写格，raw 为原文，connected 和 absent 为判读结果。
// 返回值 无，确证的引用进入对应的正向或负向集合。
func appendFormInterconnectionClaim(claims *interconnectionClaims, doc Document, cell filingFormCell, raw string, connected, absent bool) {
	if !connected && !absent {
		return
	}
	ref := filingDetailEvidence(doc, cell, raw)
	ref.Quote = evidenceQuote(raw)
	if ref.AttachmentID == "" || ref.Location == "" || ref.Quote == "" || !slices.ContainsFunc(doc.Lines, func(line Line) bool {
		return line.Location == ref.Location && strings.Contains(evidenceQuote(line.Text), ref.Quote)
	}) {
		return
	}
	if connected {
		claims.present = append(claims.present, ref)
	}
	if absent {
		claims.absent = append(claims.absent, ref)
	}
}

// interconnectionConflict 用途 把已证实的同对象互联冲突归入业务描述 R03-05。
// 参数 doc 为回执归属原件，connected 和 absent 为两个方向的真实引文。
// 返回值 含两边材料和原文位置的同规则缺陷。
func interconnectionConflict(doc Document, connected, absent Evidence) AuditSubcheck {
	message := absent.FileName + "「" + absent.Location + "」明确记载无互联，" +
		connected.FileName + "「" + connected.Location + "」有当前互联依据，请核对并统一填报。"
	kind := "defect"
	if connected.materialKey() != absent.materialKey() {
		kind = "cross_defect"
	}
	out := evaluation{Failed: []string{message}, Evidence: []Evidence{absent, connected},
		findings: []reviewFinding{{Kind: kind, Field: interconnectionConsistencyField, Code: "R03", Place: "R03-05"}}}
	if doc.materialKey() != connected.materialKey() && doc.materialKey() != absent.materialKey() {
		doc = Document{AttachmentID: absent.AttachmentID, FileName: absent.FileName, ScopeID: absent.ScopeID}
	}
	check := plannedFieldSubcheck(doc, "business_description", interconnectionConsistencyField, "网络互联情况一致性", out)
	location := absent.Location
	if connected.materialKey() == doc.materialKey() {
		location = connected.Location
	}
	setFieldOccurrence(&check, doc, location)
	return check
}

// coalesceCheckedInterconnection 用途 合并本地与语义包登记的相同双边通过回执。
// 参数 checks 为同一批次已确认的子项。
// 返回值 保留两侧位置不同的独立回执、缺陷和待复核事项。
func coalesceCheckedInterconnection(checks []AuditSubcheck) []AuditSubcheck {
	seen := make(map[[2]Evidence]bool)
	return slices.DeleteFunc(checks, func(item AuditSubcheck) bool {
		if item.Key != interconnectionConsistencyField || item.Status != "checked" || len(item.Evidence) != 2 {
			return false
		}
		pair := [2]Evidence{item.Evidence[0], item.Evidence[1]}
		inverse := [2]Evidence{pair[1], pair[0]}
		if seen[pair] || seen[inverse] {
			return true
		}
		seen[pair] = true
		return false
	})
}
