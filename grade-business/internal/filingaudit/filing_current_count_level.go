package filingaudit

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

const filingCurrentReportLevelField = "filing_current_report_level"

var reportCountSectionPrefix = regexp.MustCompile(`(?i)^R[0-9]{2}(?:[\s　.．:：、]+|$)`)

// filingCurrentCountLevelSubchecks 用途 核对表一 14 唯一填 1 的级别和同对象报告的 R14 最终等级。
// 参数 docs 为本次预审的原件。
// 返回值 有完整双方证据的回执。定级对象或任一侧实填级别未确认时不生成确定性结论。
func filingCurrentCountLevelSubchecks(docs []Document) []AuditSubcheck {
	formDoc, reportDoc := uniqueFilingReportPair(docs)
	if formDoc == nil || reportDoc == nil || hasAmbiguousObjectNumbers(docs) {
		return nil
	}
	object := dateComparisonObject(*formDoc, *reportDoc)
	if object == "" {
		return nil
	}
	level, refs := filingCurrentCountGrade(*formDoc)
	final, ref := filingCurrentReportGrade(*reportDoc)
	if level == "" || final == "" {
		return nil
	}
	title := "表一 14 分项等级与定级报告 R14 最终安全保护等级"
	statement := fmt.Sprintf("备案表表一 14 中实填 1 的级别为%s，定级报告 R14 最终安全保护等级为%s",
		protectionGradeLabel(level), protectionGradeLabel(final))
	outcome := evaluation{Evidence: append(refs, ref)}
	if level == final {
		outcome.Notes = []string{statement + "，两者一致"}
	} else {
		message := statement + "，两者不一致"
		outcome.Failed = []string{message}
		outcome.findings = []reviewFinding{{
			Kind: "cross_defect", Field: filingCurrentReportLevelField, Code: "R14", Subject: object,
			Place: "表一 14 与报告 R14", Text: message, Source: "local_rules", Evidence: outcome.Evidence,
		}}
	}
	check := plannedFieldSubcheck(*formDoc, "object_number", filingCurrentReportLevelField, title, outcome)
	check.finding.Subject = object
	setFieldOccurrence(&check, *formDoc, refs[1].Location)
	return []AuditSubcheck{check}
}

// filingCurrentCountGrade 用途 从完整的表一 14 数量字段块取得唯一实填 1 所在级别及原件。
// 参数 doc 为带物理单元格信息的备案表。
// 返回值 等级数字和原件中的级别标签与数量值格。栏目重复或分项不完整时为空。
func filingCurrentCountGrade(doc Document) (string, []Evidence) {
	blocks := filingCountBlocks(doc)
	blocks = slices.DeleteFunc(blocks, func(block filingCountBlock) bool { return block.key != filingCurrentCount })
	if len(blocks) != 1 {
		return "", nil
	}
	block := blocks[0]
	total, totalRef, readable := filingPhysicalTotal(doc, block)
	if !readable || total != 1 || !locatedFilingCountEvidence(totalRef) {
		return "", nil
	}
	var outcome evaluation
	counts := filingGradeCounts(doc, &outcome, block)
	if len(counts) != 4 || len(outcome.Manual) != 0 {
		return "", nil
	}
	chosen, sum := 0, 0
	for grade, count := range counts {
		if count > 1 {
			return "", nil
		}
		sum += count
		if count == 1 {
			chosen = grade
		}
	}
	if sum != 1 {
		return "", nil
	}
	return filingCurrentCountGradeEvidence(doc, block.cells, strconv.Itoa(chosen))
}

// filingCurrentCountGradeEvidence 用途 定位已确认级别的标签格和紧随其后的实际数量格。
// 参数 doc、cells、grade 为备案表原件、表一 14 的物理单元格和已核实级别。
// 返回值 有清楚标签和值格的数字级别和两处原文，不能定位时为空。
func filingCurrentCountGradeEvidence(doc Document, cells []filingFormCell, grade string) (string, []Evidence) {
	for i := 2; i < len(cells); i++ {
		label, found := strings.CutSuffix(comparable(cells[i].Text), "定级对象数")
		if !found || levelValue(label) != grade {
			continue
		}
		labelRef := filingCellEvidence(doc, cells[i])
		count, countRef, readable := filingGradeCountCell(doc, cells, i, labelRef)
		if readable && count == 1 && locatedFilingCountEvidence(labelRef) && locatedFilingCountEvidence(countRef) {
			return grade, []Evidence{labelRef, countRef}
		}
	}
	return "", nil
}

// filingCurrentReportGrade 用途 仅从报告 R14 小节读取最终保护等级，优先引用结论表实填格。
// 参数 doc 为带原始段落或表格位置的报告。
// 返回值 唯一最终等级和原件引文，无明确最终值或不同原文冲突时为空。
func filingCurrentReportGrade(doc Document) (string, Evidence) {
	lines := filingCurrentReportConclusionLines(doc)
	fields := append(reportConclusionGrades(doc, lines), readProtectionFields(doc, lines)...)
	var final []value
	for _, field := range fields {
		if field.key != "level" {
			continue
		}
		line := lines[field.line]
		if line.Structure != nil && line.Structure.VerticalMerge == "continue" {
			continue
		}
		if field.line+1 < len(lines) && !strings.Contains(comparable(line.Text), comparable(field.source.Quote)) {
			next := lines[field.line+1]
			if levelValue(next.Text) == field.text && protectionFieldValueFollows(line.Structure, next.Structure) {
				field.source = filingLineEvidence(doc, next, next.Text)
			}
		}
		if locatedFilingCountEvidence(field.source) {
			final = append(final, field.value)
		}
	}
	return uniqueProtectionGrade(final)
}

// filingCurrentReportConclusionLines 用途 从报告正文限定 R14 正式结论小节，排除其它分项。
// 参数 doc 为保留顺序和位置的报告原件。
// 返回值 与原件索引一致的实际 R14 段落，范围外留空。
func filingCurrentReportConclusionLines(doc Document) []Line {
	actual := actualProtectionLines(doc.Lines)
	lines := make([]Line, len(actual))
	var inConclusion bool
	for i, line := range actual {
		if line.Structure == nil || line.Structure.Table == 0 {
			text := strings.TrimSpace(line.Text)
			prefix := headingPrefix.FindString(text)
			code := reportCountSectionPrefix.FindString(text)
			switch {
			case strings.HasPrefix(strings.ToUpper(code), "R14"):
				inConclusion = true
				line.Text = strings.TrimPrefix(text, code)
			case comparable(strings.TrimPrefix(text, prefix)) == reportConclusionTitle:
				inConclusion = true
			case prefix != "" || code != "" || strings.HasPrefix(text, "附录") || strings.HasPrefix(text, "附件"):
				inConclusion = false
			}
		}
		if inConclusion {
			lines[i] = line
		}
	}
	return lines
}

// locatedFilingCountEvidence 用途 确认识别结果同时具有可打开的原件及真实摘录。
// 参数 ref 为表一分项或报告最终等级的候选引用。
// 返回值 附件、位置和摘录均存在时为真。
func locatedFilingCountEvidence(ref Evidence) bool {
	return ref.AttachmentID != "" && ref.Location != "" && ref.Quote != ""
}

const r14SummaryReport = `(?:(?:定级)?报告(?:r14)?(?:结论表)?|r14(?:结论表)?)(?:中|内)?`
const r14SummaryGrade = `最终(?:安全)?(?:保护)?等级(?:实填值|实填格|实填内容|实填|值)?(?:原文|引文|摘录)?`
const r14SummaryMissing = `(?:(?:本轮|本次|当前))?(?:尚)?(?:未(?:见(?:到)?|读到|找到|定位(?:到)?|填(?:写)?|提供|给出|` +
	`列(?:明|出|示)|(?:写|载|注)明|记载|记录|显示|标注|明确|录入)|` +
	`(?:没有|没)(?:给出|提供|填写|列明|记载|写明)|缺少|缺失|为空|空白)`
const r14SummaryRemedy = `(?:(?:请)?(?:补充或核对|补充并核对|补填|补充|核对)` +
	r14SummaryReport + r14SummaryGrade + `(?:后|并与表一14第[一二三四五1-5]级(?:1个?)?核对)?)`

var missingR14Summary = regexp.MustCompile(`^(?:` + r14SummaryReport + `(?:的)?(?:` +
	r14SummaryMissing + r14SummaryGrade + `|` + r14SummaryGrade + r14SummaryMissing + `)|` +
	r14SummaryMissing + r14SummaryReport + `(?:的)?` + r14SummaryGrade + `)$`)

var r14ExcerptEvidenceGap = regexp.MustCompile(`^` + r14SummaryReport + `(?:的)?` +
	r14SummaryGrade + `(?:尚)?(?:未|没有)(?:在|从)?(?:本轮|本次|当前)?(?:摘录|引文|材料片段)(?:中|内)?` +
	`(?:出现|呈现|提供|给出|定位|找到|读到|检出|列出)$`)
var r14UnableToCompareCountGrade = regexp.MustCompile(
	`^无法(?:判断|核对|确认|比对)(?:是否)?与(?:备案表)?表一14(?:的|中)?(第[一二三四五1-5]级)(?:=|为)?1(?:个)?(?:是否)?(?:一致|相符)$`)

var dependentR14Summary = regexp.MustCompile(
	`^(?:无法(?:判断|核对|比对|确认)` + r14SummaryReport + r14SummaryGrade +
		`(?:是否(?:同为|为|一致|相符)(?:第[一二三四五1-5]级)?)?|(?:怎么处理|处理建议|建议)?` +
		r14SummaryRemedy + `)$`)

var sameSentenceR14Comparison = regexp.MustCompile(
	`^(?:(?:仍)?(?:待|需|请)(?:人工)?(?:核对|核实|确认|比对)(?:二者|两者|双方|两处)是否(?:一致|相符|同级)|` +
		`(?:二者|两者|双方|两处)是否(?:一致|相符|同级)(?:仍)?待(?:人工)?(?:核实|核对|确认))$`)

const r14SummaryItem = `(?:(?:备案表)?表一14(?:分项等级|实填1的级别|本次唯一对象等级)?与)?` +
	r14SummaryReport + `(?:的)?` + r14SummaryGrade

var pendingR14Summary = regexp.MustCompile(`^(?:` + r14SummaryItem +
	`(?:的对应关系)?(?:仍|尚)?待(?:确认|核实|核对|比对)|(?:请|待|需)(?:确认|核实|核对|比对)` +
	r14SummaryItem + `(?:是否(?:一致|相符|同级))?)$`)

var r14FollowFormComparison = regexp.MustCompile(
	`^与表一14(?:实填|所填)?(?:第[一二三四五1-5]级|分项等级)?比对$`)

var sameSentenceR14CountComparison = regexp.MustCompile(
	`^(?:仍|尚)?(?:待|需|请)(?:人工)?(?:核对|核实|确认|比对)(?:其|该等级|最终等级)?` +
		`(?:是否)?与(?:备案表)?表一14(?:中)?(?:实填|填写|填|数量为)1(?:个)?(?:的|所对应的)` +
		`(第[一二三四五1-5]级)(?:是否)?(?:一致|相符|同级)$`)

var sameSentenceR14FormLevel = regexp.MustCompile(
	`^(?:备案表)?表一14(?:中)?(?:本次(?:唯一|同一)(?:定级)?对象|实填1的级别)(?:为|是)(第[一二三四五1-5]级)$`)
var sameSentenceR14FormCount = regexp.MustCompile(
	`^(?:[0-9]+)?(?:备案表)?表一14(?:中)?(第[一二三四五1-5]级)定级对象(?:数量|数)(?:实填|填报|填写)1个?$`)
var sameSentenceR14UniqueComparison = regexp.MustCompile(
	`^无法(?:判断|核对|确认|比对)(?:本次)?唯一(?:定级)?对象(?:最终|保护)?等级是否(?:为|是)(第[一二三四五1-5]级)$`)

// reconcileFilingCurrentReportLevel 用途 对账表一 14 已有的本地 R14 回执和模型摘要。
// 参数 checks、plan 为待发布规则和从同一原件快照生成的字段回执。
// 返回值 无，只更新有唯一且可定位的同对象等级回执的编号规则。
func reconcileFilingCurrentReportLevel(checks []Result, plan []AuditSubcheck) {
	var receipt AuditSubcheck
	for _, item := range plan {
		if item.RuleID != "object_number" || item.Key != filingCurrentReportLevelField {
			continue
		}
		if receipt.Key != "" {
			return
		}
		receipt = item
	}
	if !isProvenR14Receipt(receipt) {
		return
	}
	index := slices.IndexFunc(checks, func(check Result) bool { return check.RuleID == "object_number" })
	if index < 0 || !currentReportLevelSummaryInScope(checks[index].Evidence, receipt.Evidence) {
		return
	}
	clearProvenR14Summary(&checks[index], receipt)
}

// currentReportLevelSummaryInScope 用途 防止用同一附件的其他范围或另一份报告证据结清摘要。
// 参数 refs、proof 为原结论的出处与该对对象的已核实双方实填证据。
// 返回值 至少有一处材料引用，且全部引用的材料范围都属于已核对原件时为真。
func currentReportLevelSummaryInScope(refs, proof []Evidence) bool {
	return len(refs) != 0 && !slices.ContainsFunc(refs, func(ref Evidence) bool {
		return ref.AttachmentID == "" || !slices.ContainsFunc(proof, func(actual Evidence) bool {
			return sameFilingEvidenceDocument(ref, actual)
		})
	})
}

// clearProvenR14Summary 用途 结清同一 R14 实填回执已覆盖的缺失或待核说明。
// 参数 check、receipt 为已确认同范围的编号规则和本地等级回执。
// 返回值 无，独立待核、缺陷和技术占位继续保留。
func clearProvenR14Summary(check *Result, receipt AuditSubcheck) {
	gradeLabel := comparable(receipt.Evidence[0].Quote)
	formLevel := levelValue(strings.TrimSuffix(gradeLabel, "定级对象数"))
	var changed bool
	var protected []string
	findings := make([]reviewFinding, 0, len(check.findings))
	for _, finding := range check.findings {
		if !legacyR14FindingInScope(finding, receipt) {
			findings = append(findings, finding)
			if finding.Text != "" {
				protected = append(protected, auditIssueTextKey(finding.Text))
			}
			continue
		}
		if text, removed := removeSettledR14Summary(finding.Text, formLevel); removed {
			changed = true
			finding.Text = text
		}
		if finding.Text != "" {
			findings = append(findings, finding)
		}
	}
	message, summaryChanged := removeScopedLegacyR14Summary(check.Message, formLevel, protected)
	if !changed && !summaryChanged {
		return
	}
	check.Message, check.findings = message, findings
	if receipt.Status == "checked" {
		*check = mergeProvenIssues(*check, Result{Message: "【已核对】" + receipt.Message + "。",
			Evidence: receipt.Evidence})
	}
	updateR14ReconciledStatus(check)
}

// legacyR14FindingInScope 用途 为没有完整字段回执的旧输出限制对象和原件身份。
// 参数 finding、receipt 是旧问题和已核实表一14回执。
// 返回值 同一对象与材料范围内的待核问题为真，已确认问题交给自己的规则。
func legacyR14FindingInScope(finding reviewFinding, receipt AuditSubcheck) bool {
	subject := r14NamedSubject(finding.Subject)
	text := comparable(finding.Text)
	// 旧的误归字段只有明确指向表一14时方可复用本次分项回执。
	ownCount := finding.Field == finalProtectionComparisonField && strings.Contains(text, "表一14") &&
		!strings.Contains(text, "表三03")
	levelField := finding.Field == "" || finding.Field == filingCurrentReportLevelField || ownCount
	return finding.ForRule == "" && finding.Source != "human" && levelField && (finding.Kind == "pending" || finding.Kind == "compare") &&
		(subject == "" || subject == dateObjectName(receipt.finding.Subject)) &&
		(len(finding.Evidence) == 0 || currentReportLevelSummaryInScope(finding.Evidence, receipt.Evidence))
}

// removeScopedLegacyR14Summary 用途 清理旧的 R14 缺失摘要并保留归属不同的结构化说明。
// 参数 message、level、protected 是规则原说明、本次实填级别和不得删除的问题文字指纹。
// 返回值 重写后的说明及是否删去了明确归属的旧待核。
func removeScopedLegacyR14Summary(message, level string, protected []string) (string, bool) {
	if len(protected) == 0 {
		return removeSettledR14Summary(message, level)
	}
	var updated []string
	changed := false
	for _, line := range protectionMessageLines(message) {
		key := auditIssueTextKey(line)
		if slices.ContainsFunc(protected, func(claim string) bool { return claim != "" && strings.Contains(key, claim) }) {
			updated = append(updated, line)
			continue
		}
		text, removed := removeSettledR14Summary(line, level)
		changed = changed || removed
		if text != "" {
			updated = append(updated, text)
		}
	}
	if !changed {
		return message, false
	}
	return strings.Join(updated, "\n"), true
}

// removeSettledR14Summary 用途 仅删除明确指向 R14 最终等级的缺失、待核和相应的后续说明。
// 参数 message、formLevel 为同一规则或问题卡的文字和已由物理表一 14 确认的级别。
// 返回值 保留其余可独立判断的说明，以及是否移除了已结清的旧结论。
func removeSettledR14Summary(message, formLevel string) (string, bool) {
	clauses := strings.FieldsFunc(message, func(r rune) bool { return strings.ContainsRune("，,。；;\n", r) })
	if !slices.ContainsFunc(clauses, func(clause string) bool {
		return settledR14Claim(plainR14SummaryClause(clause))
	}) {
		return message, false
	}
	var sentences []string
	lines := strings.FieldsFunc(message, func(r rune) bool { return strings.ContainsRune("。；;！？\n", r) })
	for _, line := range lines {
		next := removeSettledR14SentenceClauses(line, formLevel)
		if next != "" {
			sentences = append(sentences, next+"。")
		}
	}
	return strings.Join(sentences, "\n"), true
}

// removeSettledR14SentenceClauses 用途 对同一句中的明确等级事实、错误缺项与依赖该缺项的待比对进行归并。
// 参数 sentence、formLevel 为句子和原件已核的表一 14 级别。
// 返回值 仍需独立发布的子句，未证实的等级与泛称待核继续保留。
func removeSettledR14SentenceClauses(sentence, formLevel string) string {
	parts := strings.FieldsFunc(sentence, func(r rune) bool { return strings.ContainsRune("，,", r) })
	settled := make([]bool, len(parts))
	dependent := make([]bool, len(parts))
	for i, part := range parts {
		plain := plainR14SummaryClause(part)
		settled[i] = settledR14Claim(plain)
		dependent[i] = dependentR14Summary.MatchString(plain)
	}
	var kept []string
	for i, clause := range parts {
		plain := plainR14SummaryClause(clause)
		followsLevel := i > 0 && (settled[i-1] || dependent[i-1])
		if settled[i] || dependent[i] ||
			followsLevel && (sameSentenceR14Comparison.MatchString(plain) || r14FollowFormComparison.MatchString(plain) ||
				r14ClauseHasLevel(sameSentenceR14UniqueComparison, plain, formLevel) ||
				r14ClauseHasLevel(r14UnableToCompareCountGrade, plain, formLevel) ||
				r14ClauseHasLevel(sameSentenceR14CountComparison, plain, formLevel)) {
			continue
		}
		if i+1 < len(parts) && settled[i+1] &&
			(r14ClauseHasLevel(sameSentenceR14FormLevel, plain, formLevel) ||
				r14ClauseHasLevel(sameSentenceR14FormCount, plain, formLevel)) {
			continue
		}
		kept = append(kept, strings.TrimSpace(clause))
	}
	return strings.Join(kept, "，")
}

// r14ClauseHasLevel 用途 核对依附于旧缺失说明的数量或比对陈述是否指向已证实的真实级别。
// 参数 pattern、clause、formLevel 为具体说明模式、旧子句及实填等级。
// 返回值 只有明示的比较级别与实际栏一致时为真。
func r14ClauseHasLevel(pattern *regexp.Regexp, clause, formLevel string) bool {
	level := pattern.FindStringSubmatch(clause)
	return len(level) == 2 && formLevel != "" && levelValue(level[1]) == formLevel
}

// settledR14Claim 用途 识别明确指向最终等级实填值或表一 14 与其核对的结论范围。
// 参数 plain 为去掉排版和意见前缀后的完整子句。
// 返回值 仅在子句直接陈述缺失或明确待核时为真。
func settledR14Claim(plain string) bool {
	return missingR14Summary.MatchString(plain) || pendingR14Summary.MatchString(plain) ||
		r14ExcerptEvidenceGap.MatchString(plain)
}

// plainR14SummaryClause 用途 移除意见状态前缀和排版符号，保留原有业务字词。
// 参数 text 为审核说明中的单个子句。
// 返回值 可用来比较缺项陈述或同句已核事实的文字。
func plainR14SummaryClause(text string) string {
	return comparable(issueStatusPrefix.ReplaceAllString(strings.TrimSpace(text), ""))
}

// updateR14ReconciledStatus 用途 依据尚存独立问题重新判断编号规则原有的待核或缺陷状态。
// 参数 check 为已移除错误缺失说明的编号规则。
// 返回值 无，已核实问题仍保持缺陷，技术执行缺项仍沿用原状态。
func updateR14ReconciledStatus(check *Result) {
	if check.Status != "manual" && check.Status != "fail" {
		return
	}
	if slices.ContainsFunc(protectionMessageLines(check.Message), IsIncompleteRuleMessage) {
		return
	}
	issues := issuesForCheck(*check)
	if slices.ContainsFunc(issues, func(issue Issue) bool { return issue.Status == "confirmed" }) {
		return
	}
	check.Status, check.CrossMaterial = "manual", false
	if len(issues) == 0 {
		check.Status = "pass"
	}
}
