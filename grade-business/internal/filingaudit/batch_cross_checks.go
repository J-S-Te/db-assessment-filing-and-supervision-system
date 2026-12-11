package filingaudit

import (
	"regexp"
	"slices"
	"strings"
)

const (
	crossNewTechKey  = "CROSS_NEW_TECH_CONFLICT"
	crossDataFlowKey = "CROSS_DATA_FLOW_CONFLICT"
)

type batchReportClause struct {
	section, text string
	ref           Evidence
}

var (
	batchSpeculation = regexp.MustCompile(`是否|请(?:描述|说明|填写)|拟(?:采用|使用|部署|开展|委托|建设)|计划|预计|未来|待(?:采用|部署|建设)|` +
		`未(?:实际|对外|与|向|采用|使用|部署|托管|运行|发生|委托|提供|交换|接入|启用|披露|发现)|` +
		`不(?:涉及|存在|与|向|采用|使用|部署|依托|委托|提供|接收|共享|支持|进行|发生|再)|` +
		`无(?:任何|对外|外部|数据交换|数据共享|数据流转|第三方运维)|没有|不再|尚未|禁止|无需`)
	batchExample = regexp.MustCompile(`^[【\[（(]?(?:描述参考|参考|填写|填表|描述)?(?:示例|样例)`)
	batchTechUse = map[string]*regexp.Regexp{
		"cloud": regexp.MustCompile(`(?:采用|使用|基于|部署(?:于|在)|运行(?:于|在)|托管(?:于|在)|依托)` +
			`[^，,；;。]{0,18}(?:云计算|[政专公私混合务有行业]*云(?:服务|计算|平台|资源|环境)|政务云)`),
		"mobile":     regexp.MustCompile(`(?:采用|使用|基于|部署|接入|提供|支持)[^，,；;。]{0,18}(?:移动互联|移动终端|移动应用|手机APP|小程序)`),
		"iot":        regexp.MustCompile(`(?:采用|使用|基于|部署|接入)[^，,；;。]{0,18}(?:物联网|传感网络)`),
		"industrial": regexp.MustCompile(`(?:采用|使用|基于|部署|接入)[^，,；;。]{0,18}(?:工业控制|工控系统|SCADA)`),
		"bigdata":    regexp.MustCompile(`(?:采用|使用|基于|部署(?:于|在)?|依托)[^，,；;。]{0,18}(?:大数据)`),
	}
	batchHiddenTechMention = regexp.MustCompile(`(?i)\bAI\b|人工智能|大模型|智能助手|云平台|云计算|物联网|大数据|工业控制`)
	batchDataExchange      = regexp.MustCompile(`(?:与[^，,；;。]{1,28}(?:进行|开展|实现|存在|发生|有)?(?:数据交换|数据共享|接口调用|数据传输|数据同步|数据交互)|` +
		`(?:向|从|由|接收来自|通过)[^，,；;。]{1,24}(?:推送|同步|共享|交换|传输|发送|提供|获取|接收|调用|流入|流出)[^，,；;。]{0,18}(?:数据|信息|记录|接口)|` +
		`(?:开展|进行|发生|存在|实现|已启用)(?:了)?(?:数据交换|数据共享|数据传输|数据同步|数据交互))`)
)

// planBatchCrossChecks 用途 对每个匹配一份报告的备案对象分别核对新技术、移动应用和数据流转。
// 参数 objects 为能追溯到物理表二、关联表及报告的批次对象。
// 返回值 独立的对象检查点，未能唯一关联的报告不会形成跨材料结论。
func planBatchCrossChecks(objects []filingBatchObject) []AuditSubcheck {
	var plan []AuditSubcheck
	for _, object := range objects {
		if len(object.reports) != 1 {
			continue
		}
		clauses := batchReportClauses(object.reports[0])
		plan = append(plan, planBatchNewTechnology(object, clauses), planBatchDataFlow(object, clauses))
		if check, ok := planBatchMobileApplication(object); ok {
			plan = append(plan, check)
		}
	}
	return plan
}

// batchReportClauses 用途 按原件章节收集可定位实文，剔除模板说明、示例段和未实施情形。
// 参数 doc 为已经唯一关联的定级报告。
// 返回值 每条正文分句及所属章节、对应物理原文引用。
func batchReportClauses(doc Document) []batchReportClause {
	var out []batchReportClause
	current := ""
	example := false
	for i, code := range semanticSectionCodes(doc) {
		line := doc.Lines[i]
		raw := fieldText(line.Text)
		if code != current || (line.Structure == nil || line.Structure.Table == 0) && semanticReportHeading(raw) != "" {
			current, example = code, false
		}
		if line.Location == "" || line.Matrix != nil || !strings.HasPrefix(code, "R") {
			continue
		}
		if batchExample.MatchString(raw) {
			example = true
		}
		if example {
			continue
		}
		for _, item := range strings.FieldsFunc(raw, func(ch rune) bool { return strings.ContainsRune("。；;！？!?\n", ch) }) {
			item = strings.TrimSpace(item)
			if item == "" || nonActualProtectionText.MatchString(item) || batchSpeculation.MatchString(item) {
				continue
			}
			ref := filingLineEvidence(doc, line, item)
			if locatedFilingCountEvidence(ref) {
				out = append(out, batchReportClause{section: code, text: item, ref: ref})
			}
		}
	}
	return out
}

// firstBatchClause 用途 在指定章节中查找首条可证明当前事实的实际原文。
// 参数 clauses、sections、pattern 为已定位的分句、允许章节和明确条件。
// 返回值 首条符合条件的实文，找不到时返回空值。
func firstBatchClause(clauses []batchReportClause, sections []string, pattern *regexp.Regexp) batchReportClause {
	for _, clause := range clauses {
		if slices.Contains(sections, clause.section) && pattern.MatchString(clause.text) {
			return clause
		}
	}
	return batchReportClause{}
}

// batchCrossReceipt 用途 使用表二物理位置确定回执范围并保留人审、通过、缺陷三种结论。
// 参数 object、rule、key、title、message、status、refs 为对象、规则标识与实际证据。
// 返回值 可直接进入现有覆盖和发布流程的检查点。
func batchCrossReceipt(object filingBatchObject, rule, key, title, message, status string, refs []Evidence) AuditSubcheck {
	var outcome evaluation
	outcome.addEvidence(refs...)
	switch status {
	case "issue_found":
		outcome.Failed = []string{message}
		outcome.findings = []reviewFinding{{Kind: "cross_defect", Field: key, Subject: object.identity.label}}
	case "insufficient_evidence":
		outcome.Manual = []string{message}
	default:
		outcome.Notes = []string{message}
	}
	check := plannedFieldSubcheck(*object.primary.doc, rule, key, title+" · "+object.identity.label, outcome)
	setFieldOccurrence(&check, *object.primary.doc, object.primary.ref.Location)
	if status == "not_applicable" {
		check.Status, check.Message = status, message
	}
	return check
}

// planBatchNewTechnology 用途 比较报告 R01 至 R03 的实际采用与同对象表四对应技术的明确否定。
// 参数 object、clauses 为已归集备案对象及报告中可定位的真实分句。
// 返回值 两侧冲突转人工复核，其他情况不构成自动缺陷。
func planBatchNewTechnology(object filingBatchObject, clauses []batchReportClause) AuditSubcheck {
	var out evaluation
	for _, field := range filingBranchTechnology {
		clause := firstBatchClause(clauses, []string{"R01", "R02", "R03"}, batchTechUse[field.key])
		if clause.text == "" {
			continue
		}
		var choice string
		var refs []Evidence
		for _, sheet := range object.sheets[4] {
			input := branchFieldInput(*sheet.doc, sheet.group.rows, field.labels)
			if input.known {
				choice, refs = addInventoryFact(choice, refs, technologyChoice(input.text), input.evidence)
			}
		}
		if choice == filingTechNotAdopted {
			out.Manual = append(out.Manual, strings.Split(field.labels, "|")[0])
			out.addEvidence(clause.ref)
			out.addEvidence(refs...)
		}
	}
	if clause := firstBatchClause(clauses, []string{"R01", "R02", "R03"}, batchHiddenTechMention); clause.text != "" {
		if allNo, refs := batchTableFourAllNotAdopted(object); allNo {
			out.Manual = append(out.Manual, "报告正文记载新技术关键词，表四各项均明确填否："+clause.text)
			out.addEvidence(clause.ref)
			out.addEvidence(refs...)
		}
	}
	message, status := "未发现报告实际采用与同对象表四明确填否的冲突", "not_applicable"
	if len(out.Manual) > 0 {
		message = "报告实文记载采用相关技术，表四对应选项明确填否，需人工核对：" + strings.Join(out.Manual, "、")
		status = "insufficient_evidence"
	}
	return batchCrossReceipt(object, "assets", crossNewTechKey, "报告新技术与表四选择", message, status, out.Evidence)
}

// batchTableFourAllNotAdopted 用途 确认同对象表四所有已识别新技术项均明确填否。
// 参数 object 为已关联对象的表四。
// 返回值 至少一项明确填否且没有采用或未知项时为真，同时返回填否证据。
func batchTableFourAllNotAdopted(object filingBatchObject) (bool, []Evidence) {
	var refs []Evidence
	known := false
	for _, sheet := range object.sheets[4] {
		for _, field := range filingBranchTechnology {
			input := branchFieldInput(*sheet.doc, sheet.group.rows, field.labels)
			if !input.known {
				continue
			}
			known = true
			if technologyChoice(input.text) != filingTechNotAdopted {
				return false, nil
			}
			refs = appendUniqueEvidence(refs, input.evidence...)
		}
	}
	return known && len(refs) > 0, refs
}

// planBatchDataFlow 用途 核对报告的实际数据交换与同对象表六 10、11 的双重无流转填写。
// 参数 object、clauses 为已归集对象、同范围表六及报告实文。
// 返回值 仅完全定位报告和两个实际表栏时形成有证据的跨材料缺陷。
func planBatchDataFlow(object filingBatchObject, clauses []batchReportClause) AuditSubcheck {
	claim := firstBatchClause(clauses, []string{"R03", "R04"}, batchDataExchange)
	message, status := "未发现报告实际数据交换与表六 10、11 两栏均明确为无的冲突", "not_applicable"
	var refs []Evidence
	if claim.text != "" {
		for _, sheet := range object.sheets[6] {
			pair := batchExplicitNoFlow(sheet)
			if len(pair) == 0 {
				refs = nil
				break
			}
			if len(refs) == 0 {
				refs = append([]Evidence{claim.ref}, pair...)
			}
		}
		if len(refs) == 3 {
			message = "报告记载实际数据交换，同对象表六 10 和 11 均明确填无流转或无交互，两处填报不一致"
			status = "issue_found"
			if anchored, ok := batchFlowObjectAnchors(object, refs); ok {
				refs = anchored
			} else {
				message += "，需核对原件位置"
				status = "insufficient_evidence"
			}
		}
	}
	return batchCrossReceipt(object, "carried_data", crossDataFlowKey, "报告数据交换与表六流转", message, status, refs)
}

// batchExplicitNoFlow 用途 取得同一张表六第 10 与 11 栏各自明确填无的原文。
// 参数 sheet 为已关联到当前定级对象的物理表六。
// 返回值 两栏各自的证据，存在正面填报、漏填或未勾选时为空。
func batchExplicitNoFlow(sheet filingTableSheet) []Evidence {
	doc := *sheet.doc
	internal, ok := findFilingConditionCell(sheet.group, "单位间数据流转情况", "单位间数据流转", "本单位内部数据流转")
	if !ok {
		return nil
	}
	external, ok := findFilingConditionCell(sheet.group, "与其他数据处理者的交互情况", "与其他数据处理者交互情况")
	if !ok {
		return nil
	}
	inside := comparable(internal.value.Text)
	outside := comparable(external.value.Text)
	insideNone := slices.Contains([]string{"无", "无流转", "无数据流转", "无内部流转", "不涉及内部流转", "无本单位内部流转"}, inside)
	outsideNone := slices.Contains([]string{"无", "无交互", "不涉及"}, outside)
	options := conditionalSelectedOption.FindAllString(external.value.Text, 2)
	if len(options) == 1 {
		choice, value, _ := filingExternalInteractionParty(options[0])
		outsideNone = choice == "无交互" && value == ""
	}
	if !insideNone || !outsideNone {
		return nil
	}
	first, second := filingCellEvidence(doc, internal.value), filingCellEvidence(doc, external.value)
	if !locatedFilingCountEvidence(first) || !locatedFilingCountEvidence(second) {
		return nil
	}
	return []Evidence{first, second}
}

// batchFlowObjectAnchors 用途 核验报告引文和同一张表六 10、11 的真实坐标及对象归属。
// 参数 object、refs 为已绑定对象及三个原件引文。
// 返回值 完整的三条锚定证据，任何一处无法定位或来自其他表时返回假。
func batchFlowObjectAnchors(object filingBatchObject, refs []Evidence) ([]Evidence, bool) {
	if len(refs) != 3 || len(object.reports) != 1 {
		return nil, false
	}
	reportRef, ok := semanticOriginalAnchor(object.reports[0], refs[0])
	if !ok {
		return nil, false
	}
	for _, sheet := range object.sheets[6] {
		expected := batchExplicitNoFlow(sheet)
		if len(expected) != 2 || typedIssueAnchor(expected[0]) != typedIssueAnchor(refs[1]) ||
			typedIssueAnchor(expected[1]) != typedIssueAnchor(refs[2]) || expected[0].Quote != refs[1].Quote || expected[1].Quote != refs[2].Quote {
			continue
		}
		first, hasFirst := semanticOriginalAnchor(*sheet.doc, refs[1])
		second, hasSecond := semanticOriginalAnchor(*sheet.doc, refs[2])
		if hasFirst && hasSecond && separateMaterialSources(reportRef, first) {
			return []Evidence{reportRef, first, second}, true
		}
	}
	return nil, false
}

// batchLocalFlowAnchors 用途 发布时复核本地跨材料缺陷，使用表二归属而非整份备案表的对象假设。
// 参数 subject、refs、docs 为本地缺陷的对象、原件引文和批次材料。
// 返回值 可再次通过对象与物理位置验证的三条证据，否则返回假。
func batchLocalFlowAnchors(subject string, refs []Evidence, docs []Document) ([]Evidence, bool) {
	inventory := readFilingTableInventory(docs, Unit{})
	for _, object := range bindFilingBatchObjects(inventory, docs) {
		if comparable(subject) != object.identity.id.name {
			continue
		}
		if anchored, ok := batchFlowObjectAnchors(object, refs); ok {
			return anchored, true
		}
	}
	return nil, false
}
