package filingaudit

import (
	"slices"
	"strings"

	"grade-business/internal/creditcode"
)

type checkpointState string

const (
	checkpointCleared checkpointState = "CLEARED"
	checkpointDefect  checkpointState = "DEFECT"
	checkpointPending checkpointState = "PENDING"
	checkpointNeedAI  checkpointState = "NEED_AI"
)

type checkpointPhysicalRow struct {
	table, row int
}

type checkpointInstance struct {
	rule, field, scope string
}

type checkpointBoard struct {
	entries map[checkpointInstance]checkpointState
	private map[materialKey]map[string][]AuditSubcheck
	rows    map[materialKey]map[checkpointPhysicalRow][]AuditSubcheck
}

var codeCheckpointKeys = func() map[string]string {
	keys := make(map[string]string)
	for _, check := range checkpointRegistry {
		if check.Mode == codeOnly {
			keys[check.CheckpointID] = check.RuleID
		}
	}
	return keys
}()

// newCheckpointBoard 用途 根据原件本地回执标识本轮的已核、缺陷、待核和模型职责。
// 参数 plan、docs 为同一批次的字段回执和原件位置。
// 返回值 供并发模型请求读取的不可变看板。
func newCheckpointBoard(plan []AuditSubcheck, docs []Document) *checkpointBoard {
	board := &checkpointBoard{
		entries: make(map[checkpointInstance]checkpointState),
		private: make(map[materialKey]map[string][]AuditSubcheck),
		rows:    make(map[materialKey]map[checkpointPhysicalRow][]AuditSubcheck),
	}
	for _, check := range plan {
		state := checkpointNeedAI
		if codeCheckpointKeys[check.Key] == check.RuleID {
			state = localCheckpointState(check)
		}
		board.entries[phase2CheckpointInstance(check)] = state
		if state != checkpointNeedAI && codePrivateFilingField(check.Key) {
			for _, ref := range append(slices.Clone(check.Evidence), check.target) {
				if ref.AttachmentID == "" || ref.Location == "" {
					continue
				}
				key := ref.materialKey()
				if board.private[key] == nil {
					board.private[key] = make(map[string][]AuditSubcheck)
				}
				board.private[key][ref.Location] = append(board.private[key][ref.Location], check)
			}
		}
	}
	for _, doc := range docs {
		locations := board.private[doc.materialKey()]
		if len(locations) == 0 {
			continue
		}
		rows := make(map[checkpointPhysicalRow][]AuditSubcheck)
		for _, line := range doc.Lines {
			at := line.Structure
			if at != nil && at.Table > 0 && at.Row > 0 && len(locations[line.Location]) != 0 {
				row := checkpointPhysicalRow{table: at.Table, row: at.Row}
				rows[row] = append(rows[row], locations[line.Location]...)
			}
		}
		board.rows[doc.materialKey()] = rows
	}
	return board
}

// phase2CheckpointInstance 用途 用完整范围隔离同一字段的原件实例。
// 参数 check 为当前物理位置的回执。
// 返回值 不截断的规则、字段和范围键。
func phase2CheckpointInstance(check AuditSubcheck) checkpointInstance {
	return checkpointInstance{rule: check.RuleID, field: check.Key, scope: pendingCheckScope(check)}
}

// localCheckpointState 用途 将本地回执转换为确定性任务的最终分流状态。
// 参数 check 为同一物理实例的核验结果。
// 返回值 已结清、缺陷或待核。部分已核的范围仍待核，已证实的缺陷继续发布。
func localCheckpointState(check AuditSubcheck) checkpointState {
	if check.Status == "issue_found" {
		return checkpointDefect
	}
	if check.Status == "checked" && !check.partial || check.Status == "not_applicable" {
		return checkpointCleared
	}
	return checkpointPending
}

// codePrivateFilingField 用途 识别完全由备案表本地检查消费的独立字段。
// 参数 key 为注册表中的字段标识。
// 返回值 专属原文可以按物理位置排除时为真，业务共读的对象名、等级等仍可使用。
func codePrivateFilingField(key string) bool {
	switch key {
	case unitCreditField, "district_code", "filing_form_dates",
		filingCurrentCount, filingTotalCount, filingCountRelation, filingDataCaptionField:
		return true
	}
	return false
}

// phase2LocalPlan 用途 在既有本地计划上补齐代码格式和两套等级矩阵的独立回执。
// 参数 docs、plan 为同一快照和已有字段结果。
// 返回值 已补全明确原件判定的回执，仍缺证据的可读范围维持待核。
func phase2LocalPlan(docs []Document, plan []AuditSubcheck) []AuditSubcheck {
	codes := make(map[Evidence]string)
	for _, doc := range docs {
		if doc.Kind != form {
			continue
		}
		for _, reading := range identityFieldReadings(doc, filingUnitCreditSpec) {
			if len(reading.evidence) == 1 && reading.text != "" {
				codes[reading.evidence[0]] = reading.text
			}
		}
	}
	for i := range plan {
		if plan[i].Key == unitCreditField && len(plan[i].Evidence) == 1 {
			finishCreditCodeFormat(&plan[i], codes[plan[i].Evidence[0]])
		}
	}
	for _, doc := range docs {
		if doc.Kind == report && !hasAmbiguousObjectNumbers([]Document{doc}) && unambiguousMatrixDocument(doc) {
			plan = append(plan, planLocalReportMatrices(doc)...)
		}
	}
	return append(plan, planPhase2GradePairs(docs)...)
}

// finishCreditCodeFormat 用途 只对能从原件证明的信用代码校验 18 位字符格式。
// 参数 check、raw 为本地名录对照回执和同一原件实填值。
// 返回值 无。格式缺陷独立于名录是否提供。
func finishCreditCodeFormat(check *AuditSubcheck, raw string) {
	code := filingCreditCodeValue(raw)
	if !filled(code) {
		return
	}
	if creditcode.ValidCharacters(code) {
		return
	}
	const message = "表一 02 统一社会信用代码应为 18 位规定字符"
	if check.Status == "issue_found" && check.Message != "" {
		check.Message = strings.TrimRight(check.Message, "。") + "。" + message
		return
	}
	check.Status, check.Message = "issue_found", message
}

// planLocalReportMatrices 用途 使用本地矩阵复算每个报告分项，并保留实际原件位置。
// 参数 doc 为已按现有对象归属校验的定级报告。
// 返回值 业务信息与系统服务分开登记的矩阵回执。
func planLocalReportMatrices(doc Document) []AuditSubcheck {
	facts := readReportProtection(doc)
	facts.dataFloor = reportBusinessDataFloor(doc, facts)
	names := [2]string{"业务信息", "系统服务"}
	keys := [2]string{"business_matrix", "service_matrix"}
	plan := make([]AuditSubcheck, 0, len(names))
	for i, name := range names {
		var outcome evaluation
		floor := 0
		if i == 0 {
			floor = facts.dataFloor.level
		}
		checkProtectionPart(&outcome, doc, facts.parts[i], i+1, name, floor)
		plan = append(plan, plannedFieldSubcheck(doc, "protection_level", keys[i], name+"等级矩阵", outcome))
	}
	return plan
}

// phase2ModelUnit 用途 保留模型完成单位语义审核所需的名称。
// 参数 unit 为当前备案绑定名录。
// 返回值 信用代码仅在本机使用的名录副本。
func (d *DeepSeek) phase2ModelUnit(unit Unit) Unit {
	if d.board != nil {
		unit.Code = ""
	}
	return unit
}

// phase2Sources 用途 排除代码专属来源，同时保留真实证据编号、坐标和语义共读来源。
// 参数 sources 为请求候选来源。仅对能够按同一原件和位置确认的独立备案字段处理。
// 返回值 用于请求和回包验证的同一来源集合。
func (d *DeepSeek) phase2Sources(sources []preparedSource) []preparedSource {
	if d.board == nil {
		return sources
	}
	kept := make([]preparedSource, 0, len(sources))
	for _, source := range sources {
		if d.board.exclusiveSource(source) {
			continue
		}
		source.checkpointScoped = true
		kept = append(kept, source)
	}
	return kept
}

// exclusiveSource 用途 判断一个原文来源是否只属于一个已在本机处理的物理字段。
// 参数 source 为本轮候选原件证据。
// 返回值 只有字段值及归属足够明确、无图像或报告共同阅读职责时才可移除。
func (board *checkpointBoard) exclusiveSource(source preparedSource) bool {
	if source.Prompt.Category != form || source.Prompt.Kind != "" || source.Prompt.AssetContext ||
		source.Prompt.BusinessSection != "" || source.Prompt.DataSection != "" {
		return false
	}
	key := source.Ref.materialKey()
	for _, item := range board.private[key][source.Ref.Location] {
		if exclusiveFilingText(source.Prompt.Text, item) {
			return true
		}
	}
	if at := source.Prompt.Structure; at != nil {
		row := checkpointPhysicalRow{table: at.Table, row: at.Row}
		return slices.ContainsFunc(board.rows[key][row], func(item AuditSubcheck) bool {
			return exclusiveFilingText(source.Prompt.Text, item)
		})
	}
	return false
}

// exclusiveFilingText 用途 区分相邻语义原文与本地字段自己的值格。
// 参数 text、item 为候选原句及已归属的回执。
// 返回值 同一位置只出现本地值或字段标签时为真。
func exclusiveFilingText(text string, item AuditSubcheck) bool {
	text = comparable(headingPrefix.ReplaceAllString(fieldText(text), ""))
	if text == "" {
		return false
	}
	for _, ref := range item.Evidence {
		quote := comparable(headingPrefix.ReplaceAllString(fieldText(maskPersonalData(ref.Quote)), ""))
		if text == quote {
			return true
		}
		if (item.Key == unitCreditField || item.Key == "district_code") && quote != "" &&
			strings.HasSuffix(text, quote) && slices.ContainsFunc([]string{
			"统一社会信用代码", "单位统一社会信用代码", "行政区划代码", "行政区划码",
		}, func(label string) bool { return strings.HasSuffix(strings.TrimSuffix(text, quote), label) }) {
			return true
		}
	}
	return false
}

// phase2FollowupSources 用途 用同一裁剪后的索引处理跨材料来源、前序引文和回包。
// 参数 input、sources 为原续审输入和本次已组装的候选来源。
// 返回值 实际允许引用的来源集合。
func (d *DeepSeek) phase2FollowupSources(input *reviewFollowup, sources []preparedSource) []preparedSource {
	if d.board == nil {
		return sources
	}
	sources = d.phase2Sources(sources)
	ids := phase2SourceIDs(sources)
	input.Sources = sourcePrompts(sources)
	input.LocalChecks = nil
	input.FormFacts = slices.DeleteFunc(slices.Clone(input.FormFacts), func(fact reviewedFact) bool {
		return !ids[fact.SourceID]
	})
	input.Rules = d.phase2PromptRules(input.Rules)
	input.FormReviews = phase2ReviewReferences(input.FormReviews, ids)
	return sources
}

// phase2ReviewReferences 用途 仅投影模型仍可查询出处的前序结论。
// 参数 reviews、ids 为前序回执和本轮允许的来源编号。
// 返回值 与原结果分离的前序意见，纯本地事项留给后端合并。
func phase2ReviewReferences(reviews []summaryFile, ids map[string]bool) []summaryFile {
	reviews = slices.Clone(reviews)
	for i := range reviews {
		reviews[i].Checks = slices.DeleteFunc(slices.Clone(reviews[i].Checks), func(check aiItem) bool {
			return len(check.Evidence) > 0 && !slices.ContainsFunc(check.Evidence, func(c aiCitation) bool {
				return ids[c.SourceID]
			})
		})
		for j := range reviews[i].Checks {
			check := &reviews[i].Checks[j]
			originalRefs, originalFindings := len(check.Evidence), len(check.Findings)
			check.Evidence = phase2Citations(check.Evidence, ids)
			check.Findings = slices.DeleteFunc(slices.Clone(check.Findings), func(finding aiFinding) bool {
				return codeCheckpointKeys[finding.Field] != "" ||
					len(finding.Evidence) > 0 && !slices.ContainsFunc(finding.Evidence, func(c aiCitation) bool {
						return ids[c.SourceID]
					})
			})
			for k := range check.Findings {
				check.Findings[k].Evidence = phase2Citations(check.Findings[k].Evidence, ids)
			}
			if originalRefs != len(check.Evidence) || originalFindings != len(check.Findings) {
				check.Message = ""
			}
		}
	}
	return reviews
}

// phase2Citations 用途 保留能在裁剪后的原件索引中使用的历史引文。
// 参数 refs、ids 为历史引用和发送给模型的来源集合。
// 返回值 当前请求可用引文的副本。
func phase2Citations(refs []aiCitation, ids map[string]bool) []aiCitation {
	return slices.DeleteFunc(slices.Clone(refs), func(ref aiCitation) bool { return !ids[ref.SourceID] })
}

// phase2SourceIDs 用途 为前序回执生成准确的本轮可引用编号集合。
// 参数 sources 为已经裁剪的模型来源。
// 返回值 按编号查询的集合。
func phase2SourceIDs(sources []preparedSource) map[string]bool {
	ids := make(map[string]bool, len(sources))
	for _, source := range sources {
		ids[source.Prompt.ID] = true
	}
	return ids
}

// phase2SummarySources 用途 在终审请求中按同一模型来源索引裁剪前序资料。
// 参数 input、sources 为原终审输入与证据。
// 返回值 与最终载荷一致的引文索引。
func (d *DeepSeek) phase2SummarySources(input *summaryInput, sources []preparedSource) []preparedSource {
	if d.board == nil {
		return sources
	}
	sources = d.phase2Sources(sources)
	input.Unit = d.phase2ModelUnit(input.Unit)
	input.LocalChecks = nil
	input.Sources = sourcePrompts(sources)
	input.Files = phase2ReviewReferences(input.Files, phase2SourceIDs(sources))
	input.ConfirmedFindings = nil
	input.Rules = d.phase2PromptRules(input.Rules)
	return sources
}

// unambiguousMatrixDocument 用途 确保同一份报告的两个矩阵属于可识别的单一对象。
// 参数 doc 为保有材料归属和表格位置的定级报告。
// 返回值 对象名称唯一且无多个实际编号时为真。
func unambiguousMatrixDocument(doc Document) bool {
	fields := reportedLevelFields(doc)
	names, _ := valuesFor(fields["system"], comparable)
	numbers, _ := valuesFor(fields["object"], comparable)
	return len(names) <= 1 && len(numbers) <= 1 && len(names)+len(numbers) > 0
}

// phase2PromptLocalChecks 用途 对模型隐藏已由看板记录的原文及处理结果。
// 参数 sources、rules 为本轮允许发送的原文和规则。
// 返回值 旧版路径的字段排除提示，启用看板时不发送提示。
func (d *DeepSeek) phase2PromptLocalChecks(sources []preparedSource, rules []Rule) []localAuditPromptCheck {
	if d.board != nil {
		return nil
	}
	return d.localAuditPromptChecks(sources, rules)
}

// checkpointBoardKeys 用途 将启用看板后的批次和独审检查点与旧版请求隔离。
// 参数 batch、docs 为改造前同一材料范围的检查点键。
// 返回值 带请求协议版本的新键及编码错误。
func checkpointBoardKeys(batch string, docs []string) (string, []string, error) {
	const protocol = "atomic-checkpoint-board-v1"
	key, err := fingerprint(protocol, batch)
	if err != nil {
		return "", nil, err
	}
	for i, doc := range docs {
		docs[i], err = fingerprint(protocol, doc)
		if err != nil {
			return "", nil, err
		}
	}
	return key, docs, nil
}

// publishCheckpointPending 用途 防止规则在确定性子项仍未核实时标为通过。
// 参数 checks、plan、board 分别为输出、当前原件的本地回执和分流看板。
// 返回值 无。确证缺陷沿用已有本地证据，待核仅降低未经完整验证的通过结论。
func publishCheckpointPending(checks []Result, plan []AuditSubcheck, board *checkpointBoard) {
	for _, entry := range plan {
		if board.entries[phase2CheckpointInstance(entry)] != checkpointPending {
			continue
		}
		for i := range checks {
			if checks[i].RuleID == entry.RuleID && checks[i].Status == "pass" {
				checks[i].Status = "manual"
				checks[i].Message = entry.Message
			}
		}
	}
}

// scopeFilingTableReply 用途 按回包对应的请求协议隔离整表清点的权责。
// 参数 item、index 为模型条目与请求实际发出的原文索引。
// 返回值 剪枝路径仅接收非整表发现，旧路径保留已承诺的自由文本兼容。
func scopeFilingTableReply(item aiItem, index map[string]preparedSource) aiItem {
	for _, source := range index {
		if source.checkpointScoped {
			return dropBoardOwnedFindings(item)
		}
	}
	return releaseFilingTableCountsToLocal(item)
}

// dropBoardOwnedFindings 用途 用结构化字段拒绝模型认领本机独占的整表计数职责。
// 参数 item 为带可验证字段标识的模型结论。
// 返回值 保留独立语义发现。仅由未授权发现支撑的缺陷返回待核。
func dropBoardOwnedFindings(item aiItem) aiItem {
	before := len(item.Findings)
	item.Findings = slices.DeleteFunc(slices.Clone(item.Findings), func(finding aiFinding) bool {
		return finding.Field == "table_missing" ||
			strings.HasPrefix(finding.Field, filingTableCountPrefix) && strings.HasSuffix(finding.Field, "_count")
	})
	if before != len(item.Findings) {
		item.Message = ""
		for _, finding := range item.Findings {
			item.Message = strings.TrimSpace(item.Message + "\n" + finding.Text)
		}
		if !slices.ContainsFunc(item.Findings, func(finding aiFinding) bool {
			return finding.Kind == "defect" || finding.Kind == "cross_defect"
		}) {
			item.Status = "manual"
		}
	}
	return item
}

// phase2PromptRules 用途 只向模型解释确定性规则中尚需语义定位的职责。
// 参数 rules 为服务端仍需接收模型回执的规则信封。
// 返回值 不含模型无权裁决的整表、格式及算式义务的请求规则副本。
func (d *DeepSeek) phase2PromptRules(rules []Rule) []Rule {
	if d.board == nil {
		return rules
	}
	rules = slices.Clone(rules)
	for i := range rules {
		if rules[i].ID == "object_number" {
			rules[i].Method = "只提取定级报告正文中明确写出的本次定级对象编号及可定位原句。未找到时按证据不足返回。"
		}
	}
	return rules
}

// phase2ModelPrompt 用途 标明当前协议允许模型提交的证据和职责。
// 参数 instructions 为既有模板、材料规则及响应格式说明。
// 返回值 保留语义判定指令并明确服务端独占的裁决范围。
func (d *DeepSeek) phase2ModelPrompt(instructions string) string {
	if d.board == nil {
		return instructions
	}
	return instructions + "\n服务端已处理备案表字段格式、对象编号与表张数、确定性数量和日期对账及等级矩阵复算。" +
		"仅按 pendingChecks 执行剩余取证及语义判断；不得报告整表的适用性、数量或缺失，" +
		"也不得复算本地字段。保留有可核对原文的独立语义发现。"
}

// planPhase2GradePairs 用途 将同对象的结构化业务信息和系统服务等级交给本地比对。
// 参数 docs 为本次实际备案表及定级报告。
// 返回值 明确可双边取证的回执和需要复核的缺证位置。
func planPhase2GradePairs(docs []Document) []AuditSubcheck {
	forms, reports := splitFormReports(docs)
	var plan []AuditSubcheck
	for _, right := range reports {
		if !unambiguousMatrixDocument(right) || hasAmbiguousObjectNumbers([]Document{right}) {
			continue
		}
		matches := slices.DeleteFunc(slices.Clone(forms), func(formDoc Document) bool {
			return identityReportForForm(formDoc, forms, reports).materialKey() != right.materialKey()
		})
		if len(matches) != 1 || !separateMaterialSources(matches[0].evidenceAt("", ""), right.evidenceAt("", "")) {
			continue
		}
		left := matches[0]
		object := dateComparisonObject(left, right)
		if object == "" {
			continue
		}
		facts := readReportProtection(right)
		for i, item := range gradeComparisonObligations[:2] {
			fromForm := gradeSourceFromFormPart(left, i)
			fromReport := gradeComparisonReportSource(right, object, i, facts)
			plan = append(plan, phase2GradePair(right, item.id, item.label, fromForm, fromReport))
		}
	}
	return plan
}

// phase2GradePair 用途 核对一个清楚归属的分项等级并保留原件双边位置。
// 参数 reportDoc、key、title 为报告、比较职责及名称，left、right 为双方已定位实填。
// 返回值 该报告本轮可发布的回执。
func phase2GradePair(reportDoc Document, key, title string, left, right finalGradeSource) AuditSubcheck {
	var outcome evaluation
	if left.grade != "" {
		outcome.addEvidence(left.value)
	}
	if right.grade != "" {
		outcome.addEvidence(right.value)
	}
	switch {
	case left.grade == "" || right.grade == "" || !separateMaterialSources(left.value, right.value):
		outcome.Manual = append(outcome.Manual, "缺少同对象、同等级分项的双边实填原文")
	case left.grade != right.grade:
		outcome.Failed = append(outcome.Failed, title+"不一致，备案表"+left.grade+"、定级报告"+right.grade)
		outcome.findings = []reviewFinding{{Kind: "cross_defect", Field: key, Place: title, Evidence: outcome.Evidence}}
	default:
		outcome.Notes = append(outcome.Notes, title+"一致")
	}
	return plannedFieldSubcheck(reportDoc, "protection_level", key, title, outcome)
}

// phase2GradeObligations 用途 在模型等级协议中仅发送需取证的职责。
// 参数 plan 为此前的等级复核候选。
// 返回值 过滤本地矩阵和同口径等级比较后的模型义务。
func (d *DeepSeek) phase2GradeObligations(plan []gradeObligationPlan) []gradeObligationPlan {
	if d.board == nil {
		return plan
	}
	return slices.DeleteFunc(plan, func(item gradeObligationPlan) bool {
		return item.compare || item.matrix
	})
}

// publishPhase2GradeCoverage 用途 将本地等级及矩阵实勾核对回执纳入等级覆盖数据。
// 参数 batch、plan 为已审核批次和同一次原件的确定性回执。
// 返回值 无。现有发布结构和报告审核范围键保持一致。
func publishPhase2GradeCoverage(batch *BatchResult, plan []AuditSubcheck) {
	coverage := slices.Clone(batch.GradeSubchecks)
	for _, item := range plan {
		if item.Key == finalProtectionComparisonField {
			item.Key = "compare_final_grade"
		}
		if !slices.Contains([]string{"business_matrix", "service_matrix", "compare_business_grade",
			"compare_service_grade", "compare_final_grade", protectionMatrixPairFields[0].key,
			protectionMatrixPairFields[1].key}, item.Key) {
			continue
		}
		index := slices.IndexFunc(coverage, func(prior AuditSubcheck) bool {
			if prior.Key != item.Key {
				return false
			}
			if prior.ScopeKey == item.ScopeKey {
				return true
			}
			return item.Key == "compare_final_grade" && slices.ContainsFunc(item.Evidence, func(ref Evidence) bool {
				doc := Document{AttachmentID: ref.AttachmentID, FileName: ref.FileName, ScopeID: ref.ScopeID}
				return fieldSubcheckScope(doc, "") == prior.ScopeKey
			})
		})
		if index < 0 {
			coverage = append(coverage, item)
		} else {
			item.ScopeKey = coverage[index].ScopeKey
			coverage[index] = item
		}
	}
	batch.GradeSubchecks = coverage
}
