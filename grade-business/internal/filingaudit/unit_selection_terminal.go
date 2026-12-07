package filingaudit

import (
	"regexp"
	"slices"
	"strings"
)

var checkedUnitSelectionMark = strings.NewReplacer("☒", "☑", "✓", "☑", "✔", "☑", "√", "☑")

type unitSelectionNotice int

const (
	unitSelectionOtherNotice unitSelectionNotice = iota
	unitSelectionCountNotice
	unitSelectionProofNotice
)

var unitTypeRecapStart = regexp.MustCompile(`^(?:备案表)?表一12(?:单位类型|单位类别)?(?:仅勾选|勾选|仅见|可见|实填)$`)
var unitTypeProofRecap = regexp.MustCompile(`^(?:其是否正确)?(?:缺少|缺乏)(?:可信)?法人登记依据$`)
var unitNamedTypeProofRecap = regexp.MustCompile(
	`^(?:与)?单位名称(.+?)(?:是否属(?:于)?([\p{Han}]+?)缺少法人登记依据|的法人登记性质缺少对应依据)$`)
var industryRecapStart = regexp.MustCompile(`^(?:备案表)?表一13(?:行业类别|行业类型)?(?:可见|仅见|勾选|实填)$`)
var compactIndustryRecapStart = regexp.MustCompile(
	`^(?:表一)?13(?:行业类别|行业类型)?(?:实际)?(?:仅勾选|勾选|实填|可见|仅见)?$`)
var industryCountRecap = regexp.MustCompile(
	`^(?:仅据本轮摘录无法确认是否另有勾选|本轮摘录未见其余选项无法确认是否仅勾选一项|其余分段未见勾选标记待核对是否仅此一项)$`)

var jointUnitSelectionFields = regexp.MustCompile(
	`^(?:备案表)?表一12(?:单位类型|单位类别)?(?:实际)?(?:仅勾选|勾选|实填|可见)(☑[1-49][\p{Han}]+?)` +
		`(?:备案表)?表一13(?:行业类别|行业类型)?(?:实际)?(?:仅勾选|勾选|实填|可见)(☑[0-9]{2,3}[\p{Han}a-z]+?)` +
		`((?:而|与|但)(?:单位名称(?:为|是)?)?.+|单位名称(?:为|是)?.+|(?:缺少|缺乏|尚缺).+)$`)
var unitSelectionNameLead = regexp.MustCompile(`^(?:而|与|但)?单位名称(?:为|是)?`)
var unitSelectionProofLink = regexp.MustCompile(`^(?:而|与|但)`)
var quotedUnitSelectionName = regexp.MustCompile(`单位名称\s*(?:为|是)?\s*[“"「]([^”"」]+)[”"」]`)
var unquotedUnitReviewStart = regexp.MustCompile(`三者|的法人登记|的登记|缺少|缺乏|需核|待核`)
var unitProofReviewTerms = regexp.MustCompile(
	`^(?:三者|这两项|两项|的|均|与|和|及|同一备案法人|备案法人|对应|实际所填|实际|是否正确|是否相符|是否一致|` +
		`法人登记性质|登记性质|登记资料|登记信息|登记依据|法人登记|营业执照等|营业执照|登记|` +
		`行业分类|行业材料|所属行业|所填行业|实际行业|行业依据|行业关联|行业归属|行业|资料|性质|依据|信息|无法|该|本次|` +
		`缺少|缺乏|不足|未见|尚缺|需|待核|待|请|应|按|依据|进一步|人工|核对|核查|核实|确认|勾选|选项)+$`)

// jointUnitSelectionProofParts 用途 按字段、实际选项、法人和待核原因识别双字段复述。
// 参数 message 为模型单条说明。真实冲突或独立结论不属于缺证复述。
// 返回值 实际单位类型引文、行业引文及点名法人，任一语义不明确时返回空。
func jointUnitSelectionProofParts(message string) []string {
	return jointUnitSelectionProofForName(message, "")
}

// jointUnitSelectionProofForName 用途 对账模型原话中的两处实填及同法人证据不足。
// 参数 message 为原说明，currentName 为范围已核的同表法人，可为空。
// 返回值 只有两栏选项与登记或行业的纯复核语义时返回各要素。
func jointUnitSelectionProofForName(message, currentName string) []string {
	parts := jointUnitSelectionFields.FindStringSubmatch(unitSelectionComparisonText(auditIssueTextKey(message)))
	if len(parts) != 4 {
		return nil
	}
	detail := parts[3]
	explicitName := unitSelectionNameLead.MatchString(detail)
	detail = unitSelectionNameLead.ReplaceAllString(detail, "")
	name := comparable(currentName)
	if name != "" && !strings.HasPrefix(detail, name) {
		detail = unitSelectionProofLink.ReplaceAllString(detail, "")
	}
	if name == "" && explicitName {
		if quoted := quotedUnitSelectionName.FindStringSubmatch(message); len(quoted) == 2 {
			name = comparable(quoted[1])
		} else if boundary := unquotedUnitReviewStart.FindStringIndex(detail); boundary != nil {
			name = detail[:boundary[0]]
		}
	}
	before, after, found := strings.Cut(detail, name)
	if name == "" || !found || (before != "" && !unitSelectionMissingProofPrefix(before)) ||
		!unitSelectionReviewReason(before+after) {
		return nil
	}
	parts[3] = name
	return parts
}

// unitSelectionMissingProofPrefix 用途 识别先写缺证、后点名法人的复述顺序。
// 参数 prefix 为同一选项描述与已核法人之间的词。
// 返回值 只表明缺少依据、不会引入其他主体或事实时为真。
func unitSelectionMissingProofPrefix(prefix string) bool {
	return slices.Contains([]string{"缺少", "缺乏", "尚缺"}, prefix)
}

// unitSelectionReviewReason 用途 只接受登记或行业证明不足及复核动作，排除混写的事实判断。
// 参数 reason 为已去掉字段、选项、法人后的归一原因。
// 返回值 有待核或缺证语义且所有用词均属于该核验动作时为真。
func unitSelectionReviewReason(reason string) bool {
	return containsOne(reason, []string{"登记", "行业", "营业执照"}) &&
		containsOne(reason, []string{"缺少", "缺乏", "不足", "尚缺", "未见", "需", "待", "请"}) &&
		unitProofReviewTerms.MatchString(reason)
}

// reconcileUnitSelectionTerminalSummary 用途 将同一物理栏的模型复述及补正动作归回字段卡。
// 参数 check 为单位信息终态规则，docs 为同批完整原件，receipts 为字段核对回执。
// 返回值 无。证明范围不唯一时保留原有待核和问题。
func reconcileUnitSelectionTerminalSummary(check *Result, docs []Document, receipts []AuditSubcheck) {
	if check.RuleID != UnitInformationRuleID {
		return
	}
	var doc Document
	for _, candidate := range docs {
		if candidate.Kind == form {
			if doc.Kind == form {
				return
			}
			doc = candidate
		}
	}
	tables := filingSubcheckTables(doc, 1)
	if len(tables) != 1 {
		return
	}
	name := unitSelectionNameOnForm(doc)
	bound := unitSelectionNameVerified(name, receipts)
	rows := [2]unitSelectionRow{
		readUnitSelectionRow(doc, tables[0], unitTypeSelection),
		readUnitSelectionRow(doc, tables[0], unitIndustrySelection),
	}
	joint := name.text != "" && unitSelectionReady(rows[0]) && unitSelectionReady(rows[1]) &&
		reconcileJointUnitSelectionProof(check, rows, name, "", false)
	for _, row := range rows {
		if !unitSelectionReady(row) {
			continue
		}
		needsProof := reconcileUnitSelectionField(check, row, name)
		if (bound || joint || needsProof) && !verifiedUnitSelectionDecision(check.findings, row, name, docs) {
			appendUnitSelectionProof(check, row)
		}
	}
	if bound {
		reconcileUnitSelectionPublishedSummary(check, rows, name, receipts)
	}
}

// unitSelectionReady 用途 确定该完整物理栏是否可用唯一实填选项发布。
// 参数 row 为表一物理栏读取结果。
// 返回值 完整可读且恰好一个实际勾选时为真。
func unitSelectionReady(row unitSelectionRow) bool {
	return row.complete && len(row.marks) == 1
}

// unitSelectionNameOnForm 用途 提取同一张表中可追溯且唯一的法人实填名称。
// 参数 doc 为已限定唯一表一的原件。
// 返回值 同表实际名称及引文，存在多处不确定时为空。
func unitSelectionNameOnForm(doc Document) identityFieldReading {
	names := identityFieldReadings(doc, filingUnitNameSpec)
	if len(names) != 1 || len(names[0].evidence) != 1 {
		return identityFieldReading{}
	}
	return names[0]
}

// unitSelectionNameVerified 用途 用同一原件的表一01查验回执确认参与业务核对的法人。
// 参数 name 为该表的唯一实填，receipts 为本次预审已完成的字段回执。
// 返回值 唯一已核回执与表一名称、材料范围和真实引文一致时为真。
func unitSelectionNameVerified(name identityFieldReading, receipts []AuditSubcheck) bool {
	if name.text == "" || len(name.evidence) != 1 {
		return false
	}
	ref := name.evidence[0]
	verified := false
	for _, receipt := range receipts {
		if receipt.RuleID != UnitInformationRuleID || receipt.Key != filingUnitNameSpec.key ||
			!slices.ContainsFunc(receipt.Evidence, func(proof Evidence) bool {
				return proof.materialKey() == ref.materialKey()
			}) {
			continue
		}
		if verified || receipt.Status != "checked" || len(receipt.Evidence) != 1 ||
			receipt.Evidence[0].Location != ref.Location ||
			comparable(receipt.Evidence[0].Quote) != comparable(ref.Quote) {
			return false
		}
		verified = true
	}
	return verified
}

// reconcileJointUnitSelectionProof 用途 把合写的两个证据不足事项拆回各自物理栏。
// 参数 check、rows、name 为单位信息结果、同表两栏和实际法人。
// currentName 为已有主卡时可复用的已核法人，allowCompact 表示两栏另有选项回执。
// 返回值 同法人两项的纯待核已经归并时为真。
func reconcileJointUnitSelectionProof(check *Result, rows [2]unitSelectionRow, name identityFieldReading,
	currentName string, allowCompact bool,
) bool {
	marks := []Evidence{rows[0].marks[0], rows[1].marks[0]}
	unit, industry := unitSelectionComparisonText(marks[0].Quote), unitSelectionComparisonText(marks[1].Quote)
	matches := func(text string) bool {
		parts := jointUnitSelectionProofForName(text, currentName)
		if len(parts) == 4 && parts[1] == unit && parts[2] == industry && parts[3] == comparable(name.text) {
			return true
		}
		return allowCompact && compactJointUnitSelectionProof(text, unit, industry, currentName)
	}
	findings := slices.DeleteFunc(slices.Clone(check.findings), func(finding reviewFinding) bool {
		return finding.ForRule == "" && finding.TerminalIdentity == "" && finding.Source != "human" &&
			terminalUnitSubjectMatches(finding.Subject, name) &&
			(finding.Field == "" || unitSelectionFieldMatches(finding.Field, rows[0].field) ||
				unitSelectionFieldMatches(finding.Field, rows[1].field)) &&
			matches(finding.Text) && unitSelectionProofRefs(finding.Evidence, marks, name)
	})
	lines := protectionMessageLines(check.Message)
	remaining := slices.DeleteFunc(slices.Clone(lines), func(line string) bool {
		return matches(line) && !slices.ContainsFunc(findings, func(finding reviewFinding) bool {
			return auditIssueTextKey(finding.Text) == auditIssueTextKey(line)
		})
	})
	if len(remaining) == len(lines) && len(findings) == len(check.findings) {
		return false
	}
	remaining = slices.DeleteFunc(remaining, func(line string) bool {
		return unitSelectionJointAdvice(auditIssueTextKey(line))
	})
	check.Message, check.findings = strings.Join(remaining, "\n"), findings
	return true
}

// compactJointUnitSelectionProof 用途 用两个同表勾选识别省略第二个表名的合写复述。
// 参数 text 为摘要原句，unit、industry、name 为本批已核选项和同表法人。
// 返回值 字段编号、原件选项、法人和两项缺证原因均对应时为真。
func compactJointUnitSelectionProof(text, unit, industry, name string) bool {
	if name == "" || unit == "" || industry == "" {
		return false
	}
	text = unitSelectionComparisonText(auditIssueTextKey(text))
	unitLead, rest, hasUnit := strings.Cut(text, unit)
	industryLead, rest, hasIndustry := strings.Cut(rest, industry)
	if !hasUnit || !unitTypeRecapStart.MatchString(unitLead) ||
		!hasIndustry || !compactIndustryRecapStart.MatchString(industryLead) {
		return false
	}
	lead, reason, identified := strings.Cut(rest, comparable(name))
	if lead == "缺" {
		lead = "缺少"
	}
	return identified && unitSelectionMissingProofPrefix(lead) &&
		strings.Contains(reason, "登记") && strings.Contains(reason, "行业") &&
		unitSelectionReviewReason(lead+reason)
}

var conditionalUnitSelectionAdvice = regexp.MustCompile(
	`^(?:如|若)(?:单位)?类型(?:或|和|及)(?:所属)?行业(?:有误|不符)(?:则)?(?:改选|更正)(?:并(?:留存|保留)(?:核实)?依据)?$`)

// unitSelectionJointAdvice 用途 只收拢已由两个同表主卡覆盖的补正动作。
// 参数 text 为补正说明的归一文字。
// 返回值 只针对两个已知选项的复查或条件性更正时为真。
func unitSelectionJointAdvice(text string) bool {
	return text == "按登记性质和行业重新确认表一1213的勾选" || conditionalUnitSelectionAdvice.MatchString(text)
}

// reconcileUnitSelectionField 用途 消除已证明的勾选数量复述，保留一张对应证据不足卡。
// 参数 check 为单位信息结果，row 为确认过的原件字段，name 为同一物理表的备案单位名称。
// 返回值 是否已发现需核对实际登记或行业的说明。独立冲突和技术缺项保留。
func reconcileUnitSelectionField(check *Result, row unitSelectionRow, name identityFieldReading) bool {
	proofNeeded := false
	lines := protectionMessageLines(check.Message)
	keepLine := func(line string) bool {
		notice := unitSelectionNoticeFor(row, name.text, line)
		proofNeeded = proofNeeded || notice == unitSelectionProofNotice
		return notice == unitSelectionOtherNotice
	}
	var remaining []string
	for _, line := range lines {
		if keepLine(line) {
			remaining = append(remaining, line)
		}
	}
	findings := slices.DeleteFunc(slices.Clone(check.findings), func(finding reviewFinding) bool {
		return unitSelectionFindingInScope(finding, row, name) && !keepLine(finding.Text)
	})
	if len(remaining) != len(lines) || len(findings) != len(check.findings) {
		check.Message, check.findings = strings.Join(remaining, "\n"), findings
	}
	return proofNeeded
}

// unitSelectionNoticeFor 用途 识别已证实的选项数量复述或同栏独立证据补正。
// 参数 row 为唯一可读栏、name 为同表单位、message 为一条旧说明。
// 返回值 纯数量待核、业务缺证或无需归并的独立说明。
func unitSelectionNoticeFor(row unitSelectionRow, name, message string) unitSelectionNotice {
	text := auditIssueTextKey(message)
	if row.field.ordinal == "12" {
		switch text {
		case "补充单位类型法人登记依据", "按法人登记性质确认单位类型改选或补充说明":
			return unitSelectionProofNotice
		}
	} else {
		switch text {
		case "核对行业类别是否仅勾选一项":
			return unitSelectionCountNotice
		case "按实际所属行业核对行业类别勾选":
			return unitSelectionProofNotice
		}
	}
	option := unitSelectionComparisonText(row.marks[0].Quote)
	before, after, found := strings.Cut(unitSelectionComparisonText(text), option)
	if !found {
		return unitSelectionOtherNotice
	}
	if row.field.ordinal == "12" && unitTypeRecapStart.MatchString(before) {
		if unitTypeProofRecap.MatchString(after) {
			return unitSelectionProofNotice
		}
		match := unitNamedTypeProofRecap.FindStringSubmatch(after)
		if len(match) > 0 && match[1] == comparable(name) &&
			(match[2] == "" || strings.HasSuffix(option, match[2])) {
			return unitSelectionProofNotice
		}
	}
	if row.field.ordinal == "13" && industryRecapStart.MatchString(before) && industryCountRecap.MatchString(after) {
		return unitSelectionCountNotice
	}
	return unitSelectionOtherNotice
}

// unitSelectionComparisonText 用途 统一同义勾选字形和排版，保留编号及选项名称。
// 参数 text 为原件引文或对应的审核复述。
// 返回值 用于同一实际选项对账的文本。
func unitSelectionComparisonText(text string) string {
	return comparable(checkedUnitSelectionMark.Replace(text))
}

// unitSelectionFindingInScope 用途 确认旧结构化卡只引用这一实填栏和同表单位名称。
// 参数 finding 为原结构化问题，row 为原件字段，name 为可核实的本表单位名称。
// 返回值 待归并事项有本字段实填锚点，所有其他引用也落在允许的原件范围内时为真。
func unitSelectionFindingInScope(finding reviewFinding, row unitSelectionRow, name identityFieldReading) bool {
	if finding.ForRule != "" || finding.TerminalIdentity != "" || finding.Source == "human" ||
		!unitSelectionFieldMatches(finding.Field, row.field) {
		return false
	}
	return unitSelectionProofRefs(finding.Evidence, row.marks, name)
}

// unitSelectionProofRefs 用途 校验待归并事项的实际选项与同表身份出处。
// 参数 refs 为事项的引文，marks 为需覆盖的勾选原文，name 为可引用的同表单位证据。
// 返回值 各实际勾选均被引用且不引入其他材料或证据时为真。
func unitSelectionProofRefs(refs, marks []Evidence, name identityFieldReading) bool {
	found := make(map[int]bool, len(marks))
	for _, ref := range refs {
		if ref.materialKey() != marks[0].materialKey() || ref.Kind == "image" || ref.Kind == "image_location" {
			return false
		}
		index := slices.IndexFunc(marks, func(mark Evidence) bool {
			return ref.Location == mark.Location && strings.Contains(
				unitSelectionComparisonText(ref.Quote), unitSelectionComparisonText(mark.Quote))
		})
		if index >= 0 {
			found[index] = true
			continue
		}
		if !slices.ContainsFunc(name.evidence, func(e Evidence) bool {
			return e.Location == ref.Location && comparable(e.Quote) == comparable(ref.Quote)
		}) {
			return false
		}
	}
	return len(found) == len(marks)
}

// unitSelectionFieldMatches 用途 兼容同一字段在历史结构化回包中的名称。
// 参数 key 为历史字段标识，field 为当前要核对的字段。
// 返回值 两个标识指向同一栏位时为真。
func unitSelectionFieldMatches(key string, field unitSelectionField) bool {
	if key == field.field || key == field.key {
		return true
	}
	if field.ordinal == "12" {
		return key == "filing_unit_type"
	}
	return key == "industry" || key == "industry_type" || key == filingIndustryField
}

// appendUnitSelectionProof 用途 发布一张带真实勾选及业务取证要求的卡。
// 参数 check 为单位信息终态结果，row 为唯一已核对的原件字段。
// 返回值 无。已发布同字段卡时复用，不新增独立补正卡。
func appendUnitSelectionProof(check *Result, row unitSelectionRow) {
	message := row.field.title + "实际勾选“" + row.marks[0].Quote + "”。"
	if row.field.ordinal == "12" {
		message += "缺少能核实该备案法人登记性质的依据，请核对法人登记资料后确认所填单位类型。"
	} else {
		message += "请依据与本次备案法人对应的可信行业资料，核实所填行业是否正确。"
	}
	if slices.ContainsFunc(check.findings, func(finding reviewFinding) bool {
		return finding.Text == message && unitSelectionFindingInScope(finding, row, identityFieldReading{})
	}) {
		return
	}
	if check.Status == "pass" {
		check.Status = "manual"
	}
	check.findings = append(check.findings, reviewFinding{Kind: "pending", Field: row.field.field,
		Place: row.field.title, Source: "local_rules", Text: message, Evidence: row.marks})
	check.Evidence = appendUniqueTopologyEvidence(slices.Clone(check.Evidence), row.marks...)
	appendTerminalReceiptLine(check, message)
}
