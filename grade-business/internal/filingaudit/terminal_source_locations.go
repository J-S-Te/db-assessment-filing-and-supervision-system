package filingaudit

import (
	"regexp"
	"slices"
	"strings"
)

var terminalStorageAdvice = regexp.MustCompile(`^(?:请|需|须)(?:确认|核实|核对)实际存储位置主备关系(?:及|和)机房归属$`)
var terminalFlowField = regexp.MustCompile(`^(?:备案表)?表六\s*(?:第\s*)?(10|11|12)\s*(?:[项：:，,]|[\p{Han}])`)
var terminalMatrixAdvice = regexp.MustCompile(
	`^若(?:以)?底纹为准(?:则)?(?:需|应)(?:同步)?(?:修正|修改|调整)(?:第[0-9]+[、和及与]?[0-9]*段(?:及|和|与)结论表等级|正文[rR]08[和及与]?[rR]09(?:及|和|与)最终等级相关表述)$`)
var terminalFlowAdvice = regexp.MustCompile(`^(?:补充|完善)(?:定级)?报告后(?:再)?核对数据调用(?:与|和|及)流转$`)
var terminalFlowConditionalAdvice = regexp.MustCompile(`^如存在([^，,。；;]+?)[和及]([^，,。；;]+)[，,]分别写明数据类别[、，,]位置及调用关系[。]?$`)

// PublishTerminalAuditIssues 用途 为本次终审事项补全原件入口并将附属补正并到对应事项。
// 参数 checks、coverage、docs 为已核验规则、字段回执及同批材料。
// 返回值 可持久化的待办，无法确认归属的独立事项保留原样。
func PublishTerminalAuditIssues(checks []Result, coverage *Coverage, docs []Document) []Issue {
	owners := materialObjectKeys(docs)
	settleCoverageCheckpoints(coverage, owners)
	issues := AuditIssues(checks, coverage)
	issues = suppressContradictedIssues(issues, docs)
	formDoc, _ := issueReviewDocument(docs, form)
	reportDoc, _ := issueReviewDocument(docs, report)
	removed := make(map[string]bool)
	foldTerminalReportCallRecaps(issues, reportDoc, removed)
	foldTerminalTopologyQuantityRecaps(issues, reportDoc, removed)
	for i := range issues {
		issue := &issues[i]
		switch publishStrategyFor(issue.RuleID) {
		case "unit_selection":
			attachTerminalUnitSelectionLocation(issue, formDoc)
		case "topology":
			foldTerminalTopologyLocationRecap(issues, *issue, reportDoc, removed)
		case "matrix":
			foldTerminalMatrixAdvice(issues, *issue, reportDoc, removed)
		case "flow":
			foldTerminalFlowAdvice(issues, *issue, reportDoc, removed)
			foldTerminalFilingAdvice(issues, *issue, formDoc, removed)
			attachTerminalFlowLocation(issue, coverage, formDoc)
			attachTerminalReportFlowLocation(issue, reportDoc)
			attachTerminalReportSummaryLocations(issue, reportDoc)
			repairTerminalDataReportScope(issue, formDoc, reportDoc)
		case "certificate":
			publishCertificateSource(issue, formDoc, removed)
		}
	}
	for _, issue := range issues {
		if issue.RuleID == "filing_certificate" && !removed[issue.ID] {
			foldTerminalCertificateContent(issues, issue, formDoc, removed)
		}
	}
	issues = consolidateSimilarAuditIssues(slices.DeleteFunc(issues, func(issue Issue) bool { return removed[issue.ID] }))
	// 同一事实在逐窗口、终审摘要和补正建议中只保留一条。
	issues = refineTerminalIssues(issues)
	// 问题卡同样受对象作用域约束：越对象引用整体降待核。
	issues = guardObjectIssues(issues, docs, true)
	issues = suppressCheckedPendingIssues(issues, coverage)
	issues = settlePublicationIssues(issues, coverage, owners)
	issues = suppressUnlocatedCoverage(coverage, issues, docs, owners)
	word, pdf := newWordEvidenceIndex(docs), newPDFEvidenceIndex(docs)
	for i, issue := range issues {
		original := issue.Evidence
		issue.Evidence = pdf.anchor(word.anchor(original))
		issues[i] = identifyIssueOccurrence(issue)
		issues[i].Evidence = original
	}
	return consolidateAuditIssues(issues, nil, false)
}

// attachTerminalUnitSelectionLocation 用途 为明确指向表一 12 或 13 的未定位复核提供原件入口。
// 参数 issue、doc 为单位信息事项与唯一备案表。
// 返回值 无。以实际选项为入口，不能据此证明法人性质或行业归属。
func attachTerminalUnitSelectionLocation(issue *Issue, doc Document) {
	if doc.AttachmentID == "" || issue.Status != "pending" || issue.Source == "human" ||
		issueHasReviewEvidence(*issue, doc, issueReviewTarget{}) {
		return
	}
	tables := filingSubcheckTables(doc, 1)
	if len(tables) != 1 {
		return
	}
	for _, field := range []unitSelectionField{unitTypeSelection, unitIndustrySelection} {
		if !unitSelectionFieldMatches(issue.Field, field) &&
			(!terminalSummaryNotice(*issue) || !containsOne(issue.Message, field.labels)) {
			continue
		}
		row := readUnitSelectionRow(doc, tables[0], field)
		if len(row.marks) == 0 && row.heading != "" {
			appendTerminalReviewLocation(issue, doc.evidenceAt(row.heading, ""), "核查"+field.title)
		}
		for _, selected := range row.marks {
			appendTerminalReviewLocation(issue, selected, "核查"+field.title+"实填")
		}
	}
}

// terminalSummaryNotice 用途 判断事项是否只是机器从规则摘要拆出的无明确归属文字。
// 参数 issue 为本批待处理事项。
// 返回值 无字段、无独立引文的摘要待核时为真。
func terminalSummaryNotice(issue Issue) bool {
	return issue.Source == "summary" && issue.Status == "pending" && issue.Field == "" &&
		!issue.TerminalFinding && len(issue.Evidence) == 0
}

// terminalParentIssue 用途 寻找唯一带同范围原文的主事项。
// 参数 issues、matches 为本批卡片和对字段与原文的验证函数。
// 返回值 唯一主事项的位置，缺失或不唯一返回负数。
func terminalParentIssue(issues []Issue, matches func(Issue) bool) int {
	i := slices.IndexFunc(issues, matches)
	if i < 0 || slices.ContainsFunc(issues[i+1:], matches) {
		return -1
	}
	return i
}

// addTerminalIssueAdvice 用途 把待办动作写到对应主事项中并保留该事项原标识和出处。
// 参数 issue、advice 为主事项及已确认没有独立结论的建议。
// 返回值 无。
func addTerminalIssueAdvice(issue *Issue, advice string) {
	if !strings.Contains(issue.Message, advice) {
		issue.Message = strings.TrimRight(issue.Message, "。 ") + "。\n补正建议：" + advice
	}
}

// foldTerminalMatrixAdvice 用途 将 R09 已定位选格的附带更正说明并入其原问题。
// 参数 issues、notice、doc、removed 为本批卡片、候选案语、唯一报告和已归并标识。
// 返回值 无。仅归并实际选格有证据的条件性处理说明及重复状态提示。
func foldTerminalMatrixAdvice(issues []Issue, notice Issue, doc Document, removed map[string]bool) {
	if !terminalSummaryNotice(notice) || doc.AttachmentID == "" {
		return
	}
	text := auditIssueTextKey(notice.Message)
	meta := text == "该表一错标已由服务端保留本轮补充备案表对照"
	if !meta && !terminalMatrixAdvice.MatchString(text) {
		return
	}
	selection := readMatrixSelection(doc, 1)
	if selection.ambiguous || len(selection.grades) != 1 {
		return
	}
	selected := doc.evidenceAt(doc.Lines[selection.grades[0]].Location, "")
	parent := terminalParentIssue(issues, func(issue Issue) bool {
		return issue.RuleID == notice.RuleID && issue.Status == "confirmed" &&
			issue.Field == "report_business_matrix_selection" && issue.Source != "human" &&
			terminalIssueCitesLocation(issue, selected) && terminalMatrixAdviceInScope(notice.Message, issue, doc)
	})
	if parent < 0 {
		return
	}
	if !meta {
		addTerminalIssueAdvice(&issues[parent], "核实实际侵害程度后，同步定级报告表一底纹、相关正文和结论表。")
	}
	removed[notice.ID] = true
}

var terminalMatrixAdviceParagraphs = regexp.MustCompile(`第\s*([0-9]+)(?:\s*[、及和与]\s*([0-9]+))?\s*段`)

// terminalMatrixAdviceInScope 用途 校验建议中点名的原文段落归属现有矩阵事项。
// 参数 text、issue、doc 为补正文字、已证实矩阵卡及实际报告。
// 返回值 每个点名的段落均在同一主事项中时为真。
func terminalMatrixAdviceInScope(text string, issue Issue, doc Document) bool {
	for _, matches := range terminalMatrixAdviceParagraphs.FindAllStringSubmatch(text, -1) {
		for _, number := range matches[1:] {
			if number != "" && !terminalIssueCitesLocation(issue, doc.evidenceAt("第 "+number+" 段", "")) {
				return false
			}
		}
	}
	return true
}

// terminalIssueCitesLocation 用途 判断事项是否已有与目标相同原件的实际引文。
// 参数 issue、target 为审核事项和已经定位的目标位置。
// 返回值 同附件及材料范围的所在段有真实引文时为真。
func terminalIssueCitesLocation(issue Issue, target Evidence) bool {
	return slices.ContainsFunc(issue.Evidence, func(ref Evidence) bool {
		return ref.materialKey() == target.materialKey() && ref.Location == target.Location &&
			strings.TrimSpace(ref.Quote) != ""
	})
}

// foldTerminalFlowAdvice 用途 将报告调用和流转的纯补正语附到能核对两侧原文的待核卡。
// 参数 issues、notice、doc、removed 为本批卡片、补正候选、唯一报告和已归并标识。
// 返回值 无。报告的调用和流转位置未对上时保留原案语。
func foldTerminalFlowAdvice(issues []Issue, notice Issue, doc Document, removed map[string]bool) {
	if !terminalSummaryNotice(notice) || doc.AttachmentID == "" {
		return
	}
	conditional := terminalFlowConditionalAdvice.FindStringSubmatch(notice.Message)
	if !terminalFlowAdvice.MatchString(auditIssueTextKey(notice.Message)) && len(conditional) == 0 {
		return
	}
	refs := reportDataExcerpts(doc)
	parent := terminalParentIssue(issues, func(issue Issue) bool {
		return issue.RuleID == notice.RuleID && issue.Status == "pending" && issue.Field == dataCallFlowField &&
			issue.Source != "human" && citesTerminalDataSection(issue, refs, reportDataCall) &&
			citesTerminalDataSection(issue, refs, reportCarriedData) && flowAdviceInScope(issue, conditional)
	})
	if parent >= 0 {
		addTerminalIssueAdvice(&issues[parent], notice.Message)
		removed[notice.ID] = true
	}
}

// citesTerminalDataSection 用途 核验同一报告的指定章节确实有该待办引用的原文。
// 参数 issue、refs、section 为本批事项、已识别章节和需要的章节代码。
// 返回值 真实章内原文与事项引文相符时为真。
func citesTerminalDataSection(issue Issue, refs []reportDataExcerpt, section string) bool {
	return slices.ContainsFunc(refs, func(ref reportDataExcerpt) bool {
		return ref.section == section && issueTextCites(issue.Evidence, ref.ref)
	})
}

// flowAdviceInScope 用途 确认附属建议中的具体对象均能从当前待办的原文识别。
// 参数 issue、conditional 为调用流转事项及建议中的主体名称。
// 返回值 通用建议或两处主体都有已定位原文时为真。
func flowAdviceInScope(issue Issue, conditional []string) bool {
	if len(conditional) == 0 {
		return true
	}
	for _, term := range conditional[1:] {
		key := comparable(term)
		if key == "" || !slices.ContainsFunc(issue.Evidence, func(ref Evidence) bool {
			quote := comparable(ref.Quote)
			if strings.Contains(quote, key) {
				return true
			}
			subject, isolated := strings.CutSuffix(key, "独立库")
			return isolated && subject != "" && containsOne(quote, []string{"单独的数据库", "独立数据库"}) &&
				strings.Contains(strings.ReplaceAll(quote, "业务数据", "数据"), subject)
		}) {
			return false
		}
	}
	return true
}

// attachTerminalFlowLocation 用途 在表六已知字段中补上可确认的实填位置供复核。
// 参数 issue、coverage、doc 分别为事项、确定性回执和唯一备案表。
// 返回值 无。位置仅供查阅，不能作为机构归属或存储用途结论。
func attachTerminalFlowLocation(issue *Issue, coverage *Coverage, doc Document) {
	if doc.AttachmentID == "" || issue.Status != "pending" || issue.Source == "human" ||
		issueHasReviewEvidence(*issue, doc, issueReviewTarget{}) {
		return
	}
	field := issue.Field
	if match := terminalFlowField.FindStringSubmatch(issue.Message); field == "" && len(match) == 2 {
		field = map[string]string{"10": filingInternalFlowField, "11": filingExternalInteractionField, "12": dataStorageField}[match[1]]
	}
	switch field {
	case filingInternalFlowField, filingExternalInteractionField:
		attachTerminalFieldReviewRefs(issue, coverage, doc, field)
	case "":
		if terminalStorageAdvice.MatchString(auditIssueTextKey(issue.Message)) {
			attachTerminalStorageReviewRefs(issue, doc)
		}
	case dataStorageField:
		attachTerminalStorageReviewRefs(issue, doc)
	}
}

// attachTerminalFieldReviewRefs 用途 将同一实际字段回执的实填段落作为人工导航。
// 参数 issue、coverage、doc、field 为事项、回执、备案表和精确字段。
// 返回值 无。出现重复物理字段时避免选择错误的原件格。
func attachTerminalFieldReviewRefs(issue *Issue, coverage *Coverage, doc Document, field string) {
	if coverage == nil {
		return
	}
	matches := func(item AuditSubcheck) bool {
		return item.RuleID == issue.RuleID && item.Key == field && item.ScopeKey != "" &&
			slices.ContainsFunc(item.Evidence, func(ref Evidence) bool {
				return ref.materialKey() == doc.materialKey()
			})
	}
	i := slices.IndexFunc(coverage.Subchecks, matches)
	if i < 0 || slices.ContainsFunc(coverage.Subchecks[i+1:], matches) {
		return
	}
	item := coverage.Subchecks[i]
	for _, ref := range item.Evidence {
		if ref.materialKey() == doc.materialKey() && ref.Location != "" &&
			slices.ContainsFunc(doc.Lines, func(line Line) bool { return line.Location == ref.Location }) {
			appendTerminalReviewLocation(issue, ref, "核查"+item.Title+"实填")
		}
	}
}

// attachTerminalStorageReviewRefs 用途 从唯一的表六定位数据存储和相邻的机房归属实填。
// 参数 issue、doc 为待核事项及实际备案表。
// 返回值 无。位置只用于查询两栏实填，保留存储口径与用途待核。
func attachTerminalStorageReviewRefs(issue *Issue, doc Document) {
	tables := filingSubcheckTables(doc, 6)
	if len(tables) != 1 {
		return
	}
	table := tables[0]
	cell, ok := findFilingConditionCell(table, "数据存储", "数据存储位置", "数据存储位置名称")
	if !ok {
		return
	}
	attachTerminalSelectedCell(issue, doc, cell.value, "核查表六数据存储实填")
	if room, ok := findFilingConditionCell(table, "机房归属"); ok {
		attachTerminalSelectedCell(issue, doc, room.value, "核查表六机房归属实填")
		return
	}
	if room, ok := terminalStorageRoomContinuation(table, cell.value); ok {
		attachTerminalSelectedCell(issue, doc, room, "核查表六机房归属实填")
	}
}

// terminalStorageRoomContinuation 用途 识别存储值格下一行没有新栏名的机房归属选项。
// 参数 table、storage 为已经唯一确定的表六及数据存储实填格。
// 返回值 同页连续行的机房选项格，出现其他字段、跨页或歧义时无结果。
func terminalStorageRoomContinuation(table filingSubcheckRows, storage filingFormCell) (filingFormCell, bool) {
	index := slices.IndexFunc(table.rows, func(row *filingFormRow) bool { return slices.Contains(row.Cells, storage) })
	if index < 0 || index+1 >= len(table.rows) {
		return filingFormCell{}, false
	}
	row := table.rows[index+1]
	if row.Page != table.rows[index].Page || len(row.Cells) != 2 || strings.TrimSpace(row.Cells[0].Text) != "" {
		return filingFormCell{}, false
	}
	value := row.Cells[1]
	return value, strings.Contains(value.Text, "本单位机房") && strings.Contains(value.Text, "外单位机房")
}

// attachTerminalSelectedCell 用途 从值格中找实际勾选段落，没有可见勾选时仍可打开该格。
// 参数 issue、doc、cell、label 为复核事项、原件、已归属物理格与导航说明。
// 返回值 无。
func attachTerminalSelectedCell(issue *Issue, doc Document, cell filingFormCell, label string) {
	if cell.Line < 0 || cell.End <= cell.Line || cell.End > len(doc.Lines) {
		return
	}
	found := false
	for _, line := range doc.Lines[cell.Line:cell.End] {
		if line.Location != "" && markedFilingOption.MatchString(line.Text) {
			appendTerminalReviewLocation(issue, doc.evidenceAt(line.Location, ""), label)
			found = true
		}
	}
	if !found && cell.Location != "" {
		appendTerminalReviewLocation(issue, doc.evidenceAt(cell.Location, ""), label)
	}
}

var terminalReportFlowRecap = regexp.MustCompile(
	`^(?:定级)?报告R03(?:-06)?(?:称|记载)与([^，,。；;]+?)互联(?:调取|调用|获取)[^，,。；;]+[，,]\s*` +
		`R04第\s*([1-9][0-9]*)\s*段(?:又)?(?:称|记载)(?:访问|连接)([^，,。；;]+?)` +
		`(?:实时)?(?:调取|调用|获取)[^，,。；;]+[，,]调取系统名称待核实[。]?$`)

// attachTerminalReportFlowLocation 用途 将明确提到两侧对照系统的摘要定位到报告自身的两处实填。
// 参数 issue、doc 为原摘要卡和唯一报告。
// 返回值 无。只导航到真实段落，仍需确认调用和流转是否同范围。
func attachTerminalReportFlowLocation(issue *Issue, doc Document) {
	if doc.AttachmentID == "" || !terminalSummaryNotice(*issue) {
		return
	}
	match := terminalReportFlowRecap.FindStringSubmatch(issue.Message)
	if len(match) != 4 {
		return
	}
	var calls, flows []Evidence
	for _, ref := range reportDataExcerpts(doc) {
		quote := comparable(ref.ref.Quote)
		switch {
		case ref.section == reportDataCall && strings.Contains(quote, comparable(match[1])):
			calls = append(calls, ref.ref)
		case ref.section == reportCarriedData && ref.ref.Location == "第 "+match[2]+" 段" &&
			strings.Contains(quote, comparable(match[3])):
			flows = append(flows, ref.ref)
		}
	}
	if len(calls) == 1 && len(flows) == 1 {
		appendTerminalReviewLocation(issue, calls[0], "核查报告 R03 调用原文")
		appendTerminalReviewLocation(issue, flows[0], "核查报告 R04 流转原文")
	}
}

// appendTerminalReviewLocation 用途 写入不含结论引文的可点开原件坐标。
// 参数 issue、ref、label 为待核事项、实填位置及人工核查动作名称。
// 返回值 无。相同附件、范围及段落只出现一次。
func appendTerminalReviewLocation(issue *Issue, ref Evidence, label string) {
	ref.Quote = ""
	ref = redactEvidence(ref)
	if !slices.ContainsFunc(issue.ReviewLocations, func(prior IssueReviewLocation) bool {
		return prior.materialKey() == ref.materialKey() && prior.Location == ref.Location
	}) {
		issue.ReviewLocations = append(issue.ReviewLocations, IssueReviewLocation{Evidence: ref, Label: label})
	}
}

var terminalCertificatePresence = regexp.MustCompile(`^(?:备案表)?表四已勾选采用云计算技术云平台备案证明适用$`)
var terminalCertificateReview = regexp.MustCompile(`^(?:备案表)?(?:表四)?(云平台|大数据平台)(?:的)?备案证明(?:栏)?已附(?:内嵌)?(?:图|图片)图中(?:关键)?(?:信息|内容)需(?:人工)?复核$`)

// publishCertificateSource 用途 使用原件结构确认已附证明图并给内容待核卡挂真实图段。
// 参数 issue、doc、removed 为事项、唯一备案表和应忽略的重复适用性说明。
// 返回值 无。仅确认存在，证明图里的值和真实性继续交已有规则核验。
func publishCertificateSource(issue *Issue, doc Document, removed map[string]bool) {
	if issue.Status != "pending" || issue.Source == "human" || doc.AttachmentID == "" ||
		issueHasReviewEvidence(*issue, doc, issueReviewTarget{}) {
		return
	}
	text := auditIssueTextKey(issue.Message)
	if terminalSummaryNotice(*issue) && terminalCertificatePresence.MatchString(text) {
		values, _ := valuesFor(collect([]Document{doc})[form]["cloud"], technologyChoice)
		if slices.Equal(values, []string{"yes"}) {
			removed[issue.ID] = true
		}
		return
	}
	technology := terminalCertificateReviewTechnology(*issue, text)
	if technology == "" {
		return
	}
	if refs := certificateImageEvidence(doc, technology); len(refs) == 1 {
		issue.Field = technology + "_certificate_content"
		issue.Evidence = append(slices.Clone(issue.Evidence), redactEvidence(refs[0]))
	}
}

// terminalCertificateReviewTechnology 用途 识别明确指向证明图待核内容的技术类别。
// 参数 issue、text 为已有事项及去除格式后的说明。
// 返回值 云计算或大数据标识，属于存在性、编号比对或不同原件时为空。
func terminalCertificateReviewTechnology(issue Issue, text string) string {
	if field, ok := strings.CutSuffix(issue.Field, "_certificate_content"); ok &&
		(field == "cloud" || field == "bigdata") && containsOne(text, []string{"图中", "图像", "原图", "图片"}) {
		return field
	}
	if match := terminalCertificateReview.FindStringSubmatch(text); terminalSummaryNotice(issue) && len(match) != 0 {
		if match[1] == "大数据平台" {
			return "bigdata"
		}
		return "cloud"
	}
	return ""
}
