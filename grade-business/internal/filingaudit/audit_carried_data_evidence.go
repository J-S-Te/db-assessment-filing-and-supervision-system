package filingaudit

import (
	"regexp"
	"slices"
	"strings"
)

const storageComparisonPending = "表六 12 与报告 R04 的存储位置待核，请确认同一定级对象、同一数据范围和相同存储用途。"
const callFlowComparisonPending = "报告 R03-06 与 R04 的对应关系待核，请核对同一报告中的调用系统和数据范围。"

type storageReading struct {
	data, site string
	role       storageUse
}

var storageReadingPattern = regexp.MustCompile(
	`^([^：:；;，,。]*?)(?:业务主库|主库|备份(?:库)?)(?:存储位置|存储于|存储在|存放于|存放在|存储|位置|位于|在)?[：:]?(.*)$`)
var storageSentencePattern = regexp.MustCompile(`^(.+?)(?:存储在|存储于|位于|放在|在)(.+)$`)

var flowCallSentence = regexp.MustCompile(`^(?:本系统)?从(.+?)(?:调用|调取|获取)(.+)$`)
var flowTransferSentence = regexp.MustCompile(
	`^(.+?)(?:由|从)(.+?)(?:流入|流出|提供|推送|传输|交换)$`)

// carriedDataClaimField 用途 从旧式结论识别两项明确的承载数据比对。
// 参数 text 为结论原文，cross 为调用方是否已确认处于跨材料对照阶段。
// 返回值 两项受证据门禁保护的字段之一，或空值。
func carriedDataClaimField(text string, cross bool) string {
	text = comparable(text)
	hasComparison := containsOne(text, []string{"比对", "对照", "一致", "不符", "冲突", "矛盾", "不同", "对应"})
	if hasComparison && containsOne(text, []string{"r0306", "数据调用", "跨系统调用", "r03"}) &&
		containsOne(text, []string{"r04", "数据流转", "数据交换"}) {
		return dataCallFlowField
	}
	if (cross || strings.Contains(text, "表六") && containsOne(text, []string{"r04", "报告"})) &&
		containsOne(text, []string{"存储位置", "存储平台", "数据存储", "主库", "备份"}) {
		return dataStorageField
	}
	return ""
}

// storageComparisonClaim 用途 识别普通跨材料回包中的存储比较，包括只有结构化字段的回包。
// 参数 item 为模型本轮跨材料比较。
// 返回值 涉及承载数据存储位置时为真。
func storageComparisonClaim(item aiItem) bool {
	return item.RuleID == carriedDataRuleID &&
		(carriedDataClaimField(item.Message, true) == dataStorageField ||
			slices.ContainsFunc(item.Findings, func(finding aiFinding) bool {
				return strings.EqualFold(strings.TrimSpace(finding.Field), dataStorageField)
			}))
}

// verifiedStoragePair 用途 在同对象及同一数据用途下核对两份材料的实际存储值。
// 参数 refs、index 为已核实的引文和本轮来源，conflict 表示是否主张两处值冲突。
// 返回值 双侧同口径且明确实填的值支持该结论时为真。
func verifiedStoragePair(refs []Evidence, index map[string]preparedSource, conflict bool) bool {
	formDoc, reportDoc := uniqueFilingReportPair(citedFilingDocuments(index, refs))
	if formDoc == nil || reportDoc == nil || !sameDateComparisonObject(*formDoc, *reportDoc) {
		return false
	}
	left := documentStorageReading(*formDoc, refs, index)
	right := documentStorageReading(*reportDoc, refs, index)
	if left.data == "" || left.data != right.data || left.role != right.role {
		return false
	}
	return (left.site != right.site) == conflict
}

// documentStorageReading 用途 取得同一原件中本次引用的唯一实填存储口径。
// 参数 doc、refs、index 为原件、核实引文和本轮出处索引。
// 返回值 唯一数据及用途的实际存储值，存在多处矛盾或来源不清时返回空值。
func documentStorageReading(doc Document, refs []Evidence, index map[string]preparedSource) storageReading {
	var verified storageReading
	for _, ref := range refs {
		if !sameFilingEvidenceDocument(ref, doc.evidenceAt("", "")) {
			continue
		}
		source, ok := auditFactSource(ref, index)
		if !ok || source.Prompt.DataSection != "" && source.Prompt.DataSection != reportCarriedData {
			continue
		}
		reading := actualStorageReading(source.Prompt.Text)
		if doc.Kind == form && reading.role != 0 {
			if name, structured := storageDataFromForm(doc, ref); structured {
				if name == "" || reading.data != "" && reading.data != name {
					return storageReading{}
				}
				reading.data = name
			}
		}
		if reading.data == "" || reading.site == "" || reading.role == 0 ||
			!strings.Contains(comparable(ref.Quote), reading.site) {
			continue
		}
		if verified != (storageReading{}) && verified != reading {
			return storageReading{}
		}
		verified = reading
	}
	return verified
}

// storageDataFromForm 用途 只从当前存储引用所在的同一张表六读取 01 数据名称。
// 参数 doc、ref 为已定位的备案表及存储原文。
// 返回值 可比较的实际数据名称，以及原件是否存在已识别的物理表六。
func storageDataFromForm(doc Document, ref Evidence) (string, bool) {
	tables := filingSubcheckTables(doc, 6)
	for _, group := range tables {
		cell, ok := findFilingConditionCell(group, "数据存储")
		value := cell.value
		if !ok || value.Line < 0 || value.End <= value.Line || value.End > len(doc.Lines) ||
			!slices.ContainsFunc(doc.Lines[value.Line:value.End], func(line Line) bool {
				return line.Location == ref.Location
			}) {
			continue
		}
		name, ok := filingTableSixData(doc, group)
		if ok {
			return comparable(name.text), true
		}
	}
	return "", len(tables) != 0
}

// actualStorageReading 用途 从原文拆分明确的数据范围、单一存储用途及对应值。
// 参数 text 为实际送审并有原文锚点的字段或段落。
// 返回值 可核对的存储口径，含主备混述、多值或不明字段时返回空值。
func actualStorageReading(text string) storageReading {
	role := explicitStorageUse(text)
	if role != storagePrimary && role != storageBackup {
		return storageReading{}
	}
	var reading storageReading
	data := explicitDataScope(text)
	for _, part := range auditFactClauses(text) {
		match := storageReadingPattern.FindStringSubmatch(part)
		if match == nil {
			continue
		}
		name, site := comparable(match[1]), strings.TrimSpace(match[2])
		if slices.Contains([]string{"存储位置", "数据存储", "数据存储位置", "存储平台"}, name) {
			name = ""
		}
		if name == "" {
			if sentence := storageSentencePattern.FindStringSubmatch(site); sentence != nil {
				name, site = comparable(sentence[1]), sentence[2]
			}
		}
		if !filled(site) || containsOne(site, []string{"待填", "不明", "或", "以及", "、", "分别", "等地", "不在", "未存储", "不适用"}) ||
			reading.role != 0 || name != "" && data != "" && name != data {
			return storageReading{}
		}
		if name == "" {
			name = data
		}
		reading = storageReading{data: name, site: comparable(site), role: role}
	}
	return reading
}

// explicitDataScope 用途 读取完整的数据名称或范围标签，防止宽泛子串代替具体数据。
// 参数 text 为同一可定位段落中的实际原文。
// 返回值 同一段落只明确指向一种数据时返回其比较值。
func explicitDataScope(text string) string {
	return auditFactLabeledValue(text, "数据名称", "数据范围", "数据类别", "数据类型", "调用数据", "流转数据")
}

// auditFactLabeledValue 用途 识别段落内同一含义的唯一实际填写值。
// 参数 text、labels 为可定位原文与允许的等义标签。
// 返回值 明确且无歧义的完整标签值。
func auditFactLabeledValue(text string, labels ...string) string {
	var selected string
	for _, part := range auditFactClauses(text) {
		label, value, explicit := labeledCitation(part)
		if !explicit || !slices.Contains(labels, label) || !filled(value) {
			continue
		}
		normalized := comparable(value)
		if selected != "" && selected != normalized {
			return ""
		}
		selected = normalized
	}
	return selected
}

// auditFactClauses 用途 替换排版空白并分开原文中明确分隔的字段。
// 参数 text 为已定位的送审文字。
// 返回值 去除章节及列表前缀的独立片段。
func auditFactClauses(text string) []string {
	parts := strings.FieldsFunc(text, func(r rune) bool { return strings.ContainsRune("；;，,。\n", r) })
	for i := range parts {
		parts[i] = strings.TrimSpace(headingPrefix.ReplaceAllString(strings.TrimSpace(parts[i]), ""))
	}
	return parts
}

// auditFactSource 用途 在同一材料和位置找到承载已核引文的可读文本。
// 参数 ref、index 为引文位置及本轮实际出处。
// 返回值 与引文对应的原文来源，未找到时为假。
func auditFactSource(ref Evidence, index map[string]preparedSource) (preparedSource, bool) {
	var best preparedSource
	if ref.Kind != "" || ref.AttachmentID == "" || ref.Location == "" || ref.Quote == "" {
		return best, false
	}
	for _, source := range index {
		if !sameFilingEvidenceDocument(ref, source.Ref) || ref.Location != source.Ref.Location ||
			source.Ref.Kind != "" || !strings.Contains(source.Prompt.Text, ref.Quote) {
			continue
		}
		if best.Prompt.ID == "" || best.Prompt.DataSection == "" && source.Prompt.DataSection != "" ||
			best.Prompt.DataSection == source.Prompt.DataSection && len(source.Prompt.Text) > len(best.Prompt.Text) {
			best = source
		}
	}
	return best, best.Prompt.ID != ""
}

// literalAuditSourceQuote 用途 核实原件可定位段落含有定向补审引用的原文。
// 参数 source、quote 为本轮引用的来源及逐字摘录。
// 返回值 引文可在原件同位置的脱敏文字中找到时为真。
func literalAuditSourceQuote(source preparedSource, quote string) bool {
	return slices.ContainsFunc(source.OriginalText, func(line Line) bool {
		return line.Location == source.Ref.Location &&
			strings.Contains(strings.Join(strings.Fields(maskPersonalData(line.Text)), " "), quote)
	})
}

type dataFlowReading struct {
	data, system string
}

// verifiedDataCallFlowPair 用途 要求 R03 调用和 R04 流转同时匹配具体数据、对端及实际报告。
// 参数 refs、index 为已核引文和本轮送审来源。
// 返回值 可定位同一报告中对应的两处实际记录时为真。
func verifiedDataCallFlowPair(refs []Evidence, index map[string]preparedSource) bool {
	paired := make(map[string]dataFlowReading, 2)
	var reportKey materialKey
	for _, ref := range refs {
		source, ok := auditFactSource(ref, index)
		if !ok || source.Prompt.Category != report {
			continue
		}
		section := citedReportDataSection(source)
		record := actualDataFlowReading(ref.Quote, section)
		if record.data == "" || record.system == "" {
			continue
		}
		if len(paired) != 0 && ref.materialKey() != reportKey {
			return false
		}
		if previous, exists := paired[section]; exists && previous != record {
			return false
		}
		reportKey, paired[section] = ref.materialKey(), record
	}
	return len(paired) == 2 && paired[reportDataCall] == paired[reportCarriedData]
}

// citedReportDataSection 用途 恢复引用段落的报告章节，兼容通用送审证据。
// 参数 source 为实际报告来源与原始段落。
// 返回值 已标记的章节或从同一原件可核实的章节。
func citedReportDataSection(source preparedSource) string {
	if source.Prompt.DataSection != "" {
		return source.Prompt.DataSection
	}
	doc := Document{Kind: report, Lines: source.OriginalText}
	for _, excerpt := range reportDataExcerpts(doc) {
		if excerpt.ref.Location == source.Ref.Location {
			return excerpt.section
		}
	}
	return ""
}

// actualDataFlowReading 用途 绑定同一段调用或流转记载中的数据范围和对端系统。
// 参数 text、section 为可定位原文及报告章节。
// 返回值 两种口径均可核实时的完整值，非调用或流转文字返回空。
func actualDataFlowReading(text, section string) dataFlowReading {
	data := explicitDataScope(text)
	switch section {
	case reportDataCall:
		if !reportDataCallText(text) {
			return dataFlowReading{}
		}
		if system := auditFactLabeledValue(text, "调用系统", "来源系统", "提供系统", "对端系统"); system != "" {
			return dataFlowReading{data, system}
		}
		for _, part := range auditFactClauses(text) {
			if match := flowCallSentence.FindStringSubmatch(part); match != nil {
				return dataFlowReading{comparable(match[2]), comparable(match[1])}
			}
		}
	case reportCarriedData:
		if !containsOne(text, []string{"流入", "流出", "流转", "推送", "交换", "共享", "传输", "接口拉取"}) {
			return dataFlowReading{}
		}
		if system := auditFactLabeledValue(text, "来源系统", "提供系统", "接收系统", "对端系统"); system != "" {
			return dataFlowReading{data, system}
		}
		for _, part := range auditFactClauses(text) {
			if match := flowTransferSentence.FindStringSubmatch(part); match != nil {
				return dataFlowReading{comparable(match[1]), comparable(match[2])}
			}
		}
	}
	return dataFlowReading{}
}

// isCarriedDataPairField 用途 标识必须有同一口径双边原文的承载数据发现。
// 参数 field 为模型输出的结构化字段标识。
// 返回值 只有跨料存储和报告调用流转两类字段返回真。
func isCarriedDataPairField(field string) bool {
	return field == dataStorageField || field == dataCallFlowField
}

// pendingCarriedDataPair 用途 保留可定位原文并提示人工确认缺少的对应关系。
// 参数 field 为核对字段，refs 为本轮可核实的已有引文。
// 返回值 带原文定位和适用核对提示的待核事项。
func pendingCarriedDataPair(field string, refs []Evidence) reviewFinding {
	message := storageComparisonPending
	if field == dataCallFlowField {
		message = callFlowComparisonPending
	}
	return reviewFinding{Kind: "pending", Field: field, Text: message, Evidence: refs}
}

// verifyCarriedDataPairFinding 用途 让独立审核和终审使用相同的同口径证据门禁。
// 参数 finding、index 为结构化发现及本轮已送审来源。
// 返回值 维持有完整证据的结论，证据不足时转为可定位待核。
func verifyCarriedDataPairFinding(finding reviewFinding, index map[string]preparedSource) reviewFinding {
	if finding.Kind == "pending" || finding.Kind == "compare" {
		return finding
	}
	conflict := finding.Kind == "defect" || finding.Kind == "cross_defect"
	if finding.Field == dataStorageField && verifiedStoragePair(finding.Evidence, index, conflict) {
		if conflict {
			finding.Kind = "cross_defect"
		}
		return finding
	}
	if finding.Field == dataCallFlowField && verifiedDataCallFlowPair(finding.Evidence, index) {
		if conflict {
			finding.Kind = "defect"
		}
		return finding
	}
	finding.Kind = "pending"
	finding.Text = pendingCarriedDataPair(finding.Field, finding.Evidence).Text
	return finding
}

// unstructuredCarriedDataPair 用途 校验旧式摘要中的承载数据结论，并优先信任单条发现自身的真实引文。
// 参数 result、line、index 为当前审核结果、单条文字和本轮原文出处。
// 返回值 所需的待核校正，以及是否识别出受保护的比对字段。
func unstructuredCarriedDataPair(result Result, line string, index map[string]preparedSource) (filingAdjustment, bool) {
	field := carriedDataClaimField(line, false)
	if field == "" {
		return filingAdjustment{}, false
	}
	if protectionPendingLine(line) {
		return filingAdjustment{}, true
	}
	kind := "checked"
	if result.Status == "fail" && !skipIssueLine(line) {
		kind = "defect"
	} else if result.Status == "manual" {
		kind = "pending"
	}
	evidence := result.Evidence
	for _, item := range result.findings {
		if item.Field == field && item.ForRule == "" && item.Kind == "pending" {
			evidence = item.Evidence
			kind = "pending"
			break
		}
	}
	check := verifyCarriedDataPairFinding(reviewFinding{Kind: kind, Field: field, Text: line, Evidence: evidence}, index)
	if check.Kind != "pending" {
		return filingAdjustment{}, true
	}
	return filingAdjustment{original: line, finding: pendingCarriedDataPair(field, check.Evidence)}, true
}
