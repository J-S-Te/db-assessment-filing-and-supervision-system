package filingaudit

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
)

type filingEvidenceField struct {
	table int
	names []string
}

// 每个模型参与的表内比较只承认对应题签的实填值。表三、表五等
// 确定性字段由本地结构化读取，未进入语义请求。
var filingEvidenceFields = map[string][]filingEvidenceField{
	"filing_industry_identity":           {{1, []string{"所属行业", "行业类别"}}},
	filingBusinessSummaryCheckpoint:      {{2, []string{"业务描述", "业务情况"}}},
	"filing_interconnection_consistency": {{2, []string{"网络互联情况"}}},
	"form_report_technology_usage": {
		{2, []string{"采用新技术新应用情况", "新技术新应用", "采用技术情况"}},
		{4, []string{"云计算", "移动互联", "物联网", "工业控制", "大数据"}},
	},
	dataCallFlowField:      {{6, []string{"单位间数据流转情况", "与其他数据处理者的交互情况", "与其他数据处理者交互情况"}}},
	"report_data_exchange": {{6, []string{"与其他数据处理者的交互情况", "与其他数据处理者交互情况"}}},
	"filing_report_data_pair": {{6, []string{
		"数据名称", "数据类别", "拟定数据级别", "数据级别", "数据存储位置", "存储位置",
		"单位间数据流转情况", "与其他数据处理者的交互情况", "与其他数据处理者交互情况",
	}}},
}

// semanticEvidenceSupports 用途 校验已通过逐字定位的原文是否属于目标栏位。
// 参数 spec、src、quote 为检查点、服务端原件位置和已匹配的原文。
// 返回值 章节及可识别的栏位归属相符时为真。
func semanticEvidenceSupports(spec checkpointRegistration, src preparedSource, quote string) bool {
	meta := src.Prompt.Metadata
	if meta.DocType == report {
		switch spec.CheckpointID {
		case filingBusinessSummaryCheckpoint:
			return semanticBusinessSummarySource(src)
		case "report_actual_final_grade", "business_report_grade", "service_report_grade":
			return semanticFactRole(spec.CheckpointID, quote, src.Ref, src, true)
		default:
			return true
		}
	}
	if meta.DocType != form || !semanticFormDependency(spec, meta.SectionCode) {
		return false
	}
	if src.proof == nil {
		return len(filingEvidenceFields[spec.CheckpointID]) == 0 && spec.CheckpointID != unitLeadResponsibilityField
	}
	doc := src.proof.doc
	if spec.CheckpointID == unitLeadResponsibilityField {
		return semanticUnitLeadLocations(doc)[src.Ref.Location]
	}
	fields := filingEvidenceFields[spec.CheckpointID]
	return len(fields) == 0 || slices.ContainsFunc(fields, func(field filingEvidenceField) bool {
		return filingEvidenceValueCell(doc, field, src.Ref)
	})
}

// filingEvidenceValueCell 用途 仅接受已知题签之后同一实体行的实填单元格。
// 参数 doc、field、ref 为完整备案表、目标表号和同义题签、待核原件引用。
// 返回值 引文命中任一目标值格时为真。
func filingEvidenceValueCell(doc Document, field filingEvidenceField, ref Evidence) bool {
	for _, table := range filingSubcheckTables(doc, field.table) {
		for _, row := range table.rows {
			for i, cell := range row.Cells[:len(row.Cells)-1] {
				label := strings.TrimLeft(filingSelectionHeading(cell.Text), "0123456789")
				if !slices.Contains(field.names, label) {
					continue
				}
				next := row.Cells[i+1]
				for j := max(0, next.Line); j < min(next.End, len(doc.Lines)); j++ {
					if doc.Lines[j].Location == ref.Location {
						return true
					}
				}
			}
		}
	}
	return false
}

const contradictoryEvidenceFinding = "conflicting_original_values"
const contradictoryEvidenceMessage = "同一原件中本项实填内容不一致，请核对所列原文。"

// conflictingSemanticFacts 用途 保留单值字段中无法同时成立的原件实填值。
// 参数 checkpoint、facts 为当前检查点和值、角色、原文均已通过校验的候选。
// 返回值 同一材料内实际互相冲突的原件引用。合法的多值职责不走单值检查。
func conflictingSemanticFacts(checkpoint string, facts []value) []Evidence {
	if len(facts) < 2 {
		return nil
	}
	var norm func(string) string
	switch checkpoint {
	case "report_classification_date", "report_commission_date":
		norm = crossComparableDate
	case "report_actual_final_grade", "business_report_grade", "service_report_grade":
		norm = levelValue
	case "report_direct_supervisor":
		norm = responsibilityNameKey
	case "report_unit_name":
		norm = unitComparisonNameKey
	case "report_object_number":
		norm = objectNumberValue
	case "report_system_name":
		norm = dateObjectName
	default:
		return nil
	}
	keys := make(map[materialKey]string)
	conflict := make(map[materialKey]bool)
	for _, fact := range facts {
		key, text := fact.source.materialKey(), norm(fact.text)
		if text == "" {
			continue
		}
		if first, ok := keys[key]; ok && first != text {
			conflict[key] = true
		}
		keys[key] = text
	}
	var refs []Evidence
	for _, fact := range facts {
		if conflict[fact.source.materialKey()] && !slices.Contains(refs, fact.source) {
			refs = append(refs, fact.source)
		}
	}
	return refs
}

// reconcileTypedReportGrades 用途 将公式中已核实的原件等级回填到同一报告的具体字段。
// 参数 coverage、docs 为终态覆盖台账和同批原件。
// 返回值 无。只补结同文档、同角色的模型缺口，独立的矩阵、公式缺陷及冲突继续保留。
func reconcileTypedReportGrades(coverage *Coverage, docs []Document) {
	for _, doc := range docs {
		if doc.Kind != report || doc.AttachmentID == "" {
			continue
		}
		scope := fieldSubcheckScope(doc, "")
		formula := slices.IndexFunc(coverage.Subchecks, func(item AuditSubcheck) bool {
			return item.Key == "core_grade_formula" && item.ScopeKey == scope &&
				(item.Status == "checked" || item.Status == "issue_found") && len(item.Evidence) == 3
		})
		if formula < 0 {
			continue
		}
		refs := coverage.Subchecks[formula].Evidence
		sections := semanticSectionCodes(doc)
		for i, field := range [...]string{"business_report_grade", "service_report_grade", "report_actual_final_grade"} {
			ref, section := refs[i], [...]string{"R09", "R13", "R14"}[i]
			// 复算引文必须同时位于该字段要求的章节，结论表不能代填缺失的分项章节。
			if ref.materialKey() != doc.materialKey() {
				continue
			}
			for j, line := range doc.Lines {
				if line.Location == ref.Location && sections[j] == section {
					settleTypedReportGrade(coverage, doc, field, section, ref)
					break
				}
			}
		}
	}
}

// settleTypedReportGrade 用途 由一个已经使用的等级原件引用覆盖同字段的模型缺口。
// 参数 coverage、doc、field、section、ref 为台账、报告、检查点、章节和确证的原件引用。
// 返回值 无。有冲突或没有同范围缺口时保留原状态。
func settleTypedReportGrade(coverage *Coverage, doc Document, field, section string, ref Evidence) {
	scope := fieldSubcheckScope(doc, "")
	matches := func(gap CoverageGap) bool {
		return gap.SubcheckRuleID == "protection_level" && gap.SubcheckKey == field &&
			gap.SubcheckScopeKey == scope && (gap.Kind == GapKindFieldUnverified || gap.Kind == GapKindModelIncomplete)
	}
	if !slices.ContainsFunc(coverage.Gaps, matches) || slices.ContainsFunc(coverage.Gaps, func(gap CoverageGap) bool {
		return matches(gap) && gap.Reason == contradictoryEvidenceMessage
	}) {
		return
	}
	entry := AuditSubcheck{RuleID: "protection_level", Key: field, ScopeKey: scope,
		Title: section, Status: "checked", Evidence: []Evidence{ref}}
	found := slices.IndexFunc(coverage.Subchecks, func(item AuditSubcheck) bool {
		return item.RuleID == entry.RuleID && item.Key == field && item.ScopeKey == scope
	})
	if found >= 0 {
		if coverage.Subchecks[found].Status == "issue_found" {
			return
		}
		coverage.Subchecks[found] = entry
	} else {
		coverage.Subchecks = append(coverage.Subchecks, entry)
	}
	coverage.Gaps = slices.DeleteFunc(coverage.Gaps, matches)
}

var matrixDateMention = regexp.MustCompile(`[0-9]{4}\s*[年./-]\s*[0-9]{1,2}\s*[月./-]\s*[0-9]{1,2}\s*日?`)
var matrixLevelMention = regexp.MustCompile(`第?[一二三四五1-5](?:级|等)`)
var matrixCountMention = regexp.MustCompile(`([0-9]+)\s*(?:台|个|组|套|条|张)`)

// typedEvidenceValue 用途 从值或短引文中提取唯一、有效的数值或日期。
// 参数 kind、text 为审核矩阵声明的类型及原件摘录。
// 返回值 可比较的值，多候选、日期非法或纯模板时为空。
func typedEvidenceValue(kind, text string) string {
	text = strings.TrimSpace(text)
	var candidates []string
	switch kind {
	case "date":
		candidates = matrixDateMention.FindAllString(text, 2)
		if len(candidates) == 1 {
			return dateValue(candidates[0])
		}
	case "level":
		if direct := levelValue(text); direct != "" {
			return direct
		}
		candidates = matrixLevelMention.FindAllString(text, 2)
		if len(candidates) == 1 {
			return levelValue(candidates[0])
		}
	case "count":
		if count, err := strconv.ParseUint(text, 10, 32); err == nil {
			return strconv.FormatUint(count, 10)
		}
		matches := matrixCountMention.FindAllStringSubmatch(text, 2)
		if len(matches) == 1 {
			return typedEvidenceValue(kind, matches[0][1])
		}
	}
	return ""
}

// typedComparisonEvidence 用途 核实模型填报的预期和实填分别得到实际原件的值支持。
// 参数 kind、expected、actual、refs 为类型、双边值及已核验引文。
// 返回值 两个可比值不同且能在不同物理引用中复核时为真。
func typedComparisonEvidence(kind, expected, actual string, refs []Evidence) bool {
	left, right := typedEvidenceValue(kind, expected), typedEvidenceValue(kind, actual)
	if left == "" || right == "" || left == right {
		return false
	}
	for _, a := range refs {
		if typedEvidenceValue(kind, a.Quote) != left || !hasPhysicalReviewLocation(a) {
			continue
		}
		for _, b := range refs {
			separate := a.materialKey() != b.materialKey() || a.Location != b.Location
			if separate && hasPhysicalReviewLocation(b) && typedEvidenceValue(kind, b.Quote) == right {
				return true
			}
		}
	}
	return false
}

var causalSubjectText = regexp.MustCompile(`国家安全|社会秩序|公共利益|合法权益|公民|法人|其他组织`)
var causalDegreeText = regexp.MustCompile(`((?:特别)?严重|一般|轻微|重大)(?:的)?(?:损害|影响|后果)`)

type causalEvidenceSlots struct {
	Subject     aiCitation `json:"subject"`
	Degree      aiCitation `json:"degree"`
	Consequence aiCitation `json:"consequence"`
}

// causalEvidenceFor 用途 核验同一报告三个独立原文槽位，允许客体与后果两端对调。
// 参数 spec、job、item、index 为声明、材料范围、回执及其已发来源。
// 返回值 按客体、程度、后果排列的原文和三个槽位是否均可复核。
func causalEvidenceFor(spec checkpointRegistration, job semanticJob, item aiItem,
	index map[string]preparedSource,
) ([]aiCitation, bool) {
	if item.Causal == nil {
		return nil, false
	}
	subject, degree, effect := item.Causal.Subject, item.Causal.Degree, item.Causal.Consequence
	if subject.SourceID == degree.SourceID || subject.SourceID == effect.SourceID || degree.SourceID == effect.SourceID {
		return nil, false
	}
	roles := []aiCitation{subject, degree, effect}
	parent, allowed := causalReportSections(spec)
	var sources []Evidence
	for i, citation := range roles {
		src, quote, ok := semanticJobCitation(job, spec.RuleID, citation, index)
		meta := src.Prompt.Metadata
		if !ok || meta == nil || meta.DocType != report || !slices.Contains(allowed, meta.SectionCode) ||
			src.Ref.Kind != "" || src.Ref.AttachmentID == "" || !hasPhysicalReviewLocation(src.Ref) ||
			causalExampleText.MatchString(src.Prompt.Text) ||
			i == 1 && (meta.SectionCode != parent || !causalDegreeText.MatchString(quote)) {
			return nil, false
		}
		ref := src.Ref
		ref.Quote = src.Prompt.Text
		if slices.ContainsFunc(sources, func(prior Evidence) bool {
			return prior.materialKey() != ref.materialKey() || sameCausalLocation(prior, ref)
		}) {
			return nil, false
		}
		sources = append(sources, ref)
		roles[i].Quote = quote
	}
	if !causalSubjectText.MatchString(roles[0].Quote) || !concreteCausalQuote(roles[2].Quote) {
		roles[0], roles[2] = roles[2], roles[0]
	}
	return roles, causalSubjectText.MatchString(roles[0].Quote) && concreteCausalQuote(roles[2].Quote)
}

// recoverLocalCausalReceipt 用途 用 Go 原文查验兼容错误形状的因果槽，不采用模型重述的事实。
// 参数 spec、job、citations、index 为检查点、同对象材料、模型引文及本包真实来源。
// 返回值 所有来引均合法且原件可独立证明三要素时，返回真实原文及坐标。
func recoverLocalCausalReceipt(spec checkpointRegistration, job semanticJob, citations []aiCitation,
	index map[string]preparedSource,
) []Evidence {
	var cited []Evidence
	for _, citation := range citations {
		ref, ok := semanticManualEvidence(spec, job, citation, index)
		if !ok || ref.AttachmentID == "" || len(cited) != 0 && ref.materialKey() != cited[0].materialKey() {
			return nil
		}
		cited = append(cited, ref)
	}
	for _, doc := range job.docs {
		if doc.Kind != report || doc.materialKey() != cited[0].materialKey() {
			continue
		}
		refs := localCausalEvidence(doc, spec)
		if slices.ContainsFunc(refs, func(ref Evidence) bool {
			return slices.ContainsFunc(cited, func(cite Evidence) bool { return sameCausalLocation(ref, cite) })
		}) {
			return refs
		}
	}
	return nil
}

// concreteCausalQuote 用途 核对模型所引后果是否包含实际受损业务或服务表现。
// 参数 quote 为已定位的报告连续原文。
// 返回值 写明可辨认的具体后果时为真。
func concreteCausalQuote(quote string) bool {
	if localCausalEffect(quote, true) != "" {
		return true
	}
	for _, clause := range auditFactClauses(quote) {
		if causalShortEffect.MatchString(strings.Trim(clause, " 。；！？")) {
			return true
		}
	}
	return false
}

// sameCausalLocation 用途 检查不同引用是否实际上指向同一份原文。
// 参数 left、right 为同一报告的两个待核原文出处。
// 返回值 Word 原件段落相同，或同一 PDF 位置的证据区域、原文重复时为真。
func sameCausalLocation(left, right Evidence) bool {
	if left.WordAnchor.Paragraph > 0 && right.WordAnchor.Paragraph > 0 {
		return left.WordAnchor == right.WordAnchor
	}
	if left.Location != right.Location {
		return false
	}
	if left.PDFAnchor.Page > 0 || right.PDFAnchor.Page > 0 ||
		left.WordAnchor.Paragraph == 0 && right.WordAnchor.Paragraph == 0 && issuePageLocation.MatchString(left.Location) {
		return left.Quote == right.Quote || left.PDFAnchor.Page > 0 && left.PDFAnchor == right.PDFAnchor
	}
	return true
}

// causalReportSections 用途 确定受损论证前后的客体与程度所在报告章。
// 参数 spec 为已登记因果类型的检查点。
// 返回值 程度所在章节和可为同一论证提供证据的章节集合。
func causalReportSections(spec checkpointRegistration) (string, []string) {
	parent, _, _ := strings.Cut(spec.ReportCheck, "-")
	switch parent {
	case "R08":
		return parent, []string{"R07", "R08"}
	case "R12":
		return parent, []string{"R11", "R12"}
	default:
		return parent, []string{parent}
	}
}

var causalReportedSubject = regexp.MustCompile(
	`(?:所)?侵害(?:的)?客体(?:是|为|[：:])[^。；：:]+[。；]?`)
var causalDeclaredEffect = regexp.MustCompile(
	`(?:表现[为是]|(?:侵害|损害)结果[为是]|(?:实际|具体)后果[为是])[：:]`)
var causalEffectFragment = regexp.MustCompile(`^[^。；！？：:\n]{4,100}`)
var causalShortEffect = regexp.MustCompile(
	`[^，,：:；。\s]{2,}(?:泄露|丢失|中断|停摆|停止|瘫痪)$|(?:无法|不能)[^。；！？]{2,}`)
var causalExampleText = regexp.MustCompile(`填表说明|填写说明|例文|例如以下|示例|模板示范`)
var causalConcreteEffect = regexp.MustCompile(`(?:无法|不能|中断|停摆|泄露|停止|妨碍|瘫痪)[^。；！？]{5,}`)

// localCausalEvidence 用途 以真实原文和已读取的矩阵核对因果论证。
// 参数 doc、spec 为同一份定级报告及其当前因果义务。
// 返回值 可定位的客体、程度、后果。有矛盾或角色不明时返回空。
func localCausalEvidence(doc Document, spec checkpointRegistration) []Evidence {
	parent, allowed := causalReportSections(spec)
	hasMatrix, matrixAgrees := causalMatrixAgreement(doc, parent)
	if hasMatrix && !matrixAgrees {
		return nil
	}
	sections := semanticSectionCodes(doc)
	var refs [3]Evidence
	var degree string
	for i, line := range doc.Lines {
		if !slices.Contains(allowed, sections[i]) || line.Matrix != nil ||
			line.Structure != nil && line.Structure.Table != 0 || causalExampleText.MatchString(line.Text) {
			continue
		}
		if sections[i] == parent {
			for _, next := range causalDegreeText.FindAllStringSubmatch(line.Text, -1) {
				if degree != "" && degree != next[1] {
					return nil
				}
				degree, refs[1] = next[1], causalLineQuote(doc, line, next[0])
			}
		}
		if refs[0].Location == "" {
			subject := causalReportedSubject.FindString(line.Text)
			if excluded := protectionNegatedClaim.FindStringIndex(subject); excluded != nil {
				subject = strings.TrimSpace(subject[:excluded[0]])
			}
			if causalSubjectText.MatchString(subject) {
				refs[0] = causalLineQuote(doc, line, subject)
			}
		}
		if effect := localCausalEffect(line.Text, matrixAgrees); refs[2].Location == "" && effect != "" {
			refs[2] = causalLineQuote(doc, line, effect)
		}
	}
	if !distinctLocalCausalEvidence(refs, matrixAgrees) {
		return nil
	}
	return refs[:]
}

// causalLineQuote 用途 从已识别的独立论证片段生成真实原件坐标。
// 参数 doc、line、quote 为报告、物理原段及该段内的连续文字。
// 返回值 脱敏且保留原段定位的引文。
func causalLineQuote(doc Document, line Line, quote string) Evidence {
	ref := anchoredFilingLine(doc, line)
	ref.Quote = evidenceQuote(maskPersonalData(quote))
	return ref
}

// localCausalEffect 用途 识别具体后果，实读矩阵相符时也接受有明确论证用语的完整短句。
// 参数 text、matrixAgrees 为原段文字与对应分项矩阵是否相符。
// 返回值 后果的实际原句，只有空泛程度或题签时为空。
func localCausalEffect(text string, matrixAgrees bool) string {
	if matrixAgrees {
		for _, marker := range slices.Backward(causalDeclaredEffect.FindAllStringIndex(text, -1)) {
			fragment := strings.TrimSpace(text[marker[1]:])
			if effect := causalEffectFragment.FindString(fragment); causalShortEffect.MatchString(effect) {
				return effect
			}
		}
	}
	if causalConcreteEffect.MatchString(text) {
		return text
	}
	return ""
}

// distinctLocalCausalEvidence 用途 校验三种论证证据均真实且互相独立。
// 参数 refs、matrixAgrees 为按客体、程度、后果排列的引文与实读矩阵结论。
// 返回值 三处不同论证成立时为真。同段时仅允许两个互不重叠的客体及后果片段。
func distinctLocalCausalEvidence(refs [3]Evidence, matrixAgrees bool) bool {
	for _, ref := range refs {
		if !hasPhysicalReviewLocation(ref) || ref.Quote == "" {
			return false
		}
	}
	subject, degree, effect := refs[0], refs[1], refs[2]
	if sameCausalLocation(subject, degree) || sameCausalLocation(effect, degree) {
		return false
	}
	if !sameCausalLocation(subject, effect) {
		return true
	}
	return matrixAgrees && !strings.Contains(subject.Quote, effect.Quote) &&
		!strings.Contains(effect.Quote, subject.Quote)
}

// causalMatrixAgreement 用途 用报告分项矩阵的实际着色核实客体、程度和交叉等级。
// 参数 doc、parent 为报告和程度所在章节。
// 返回值 是否读到分项矩阵、其三个实际着色格是否与唯一正文结论吻合。
func causalMatrixAgreement(doc Document, parent string) (bool, bool) {
	table := 1
	if parent == "R12" {
		table = 2
	}
	if !slices.ContainsFunc(doc.Lines, func(line Line) bool { return line.Matrix != nil && line.Matrix.Table == table }) {
		return false, false
	}
	selected := readMatrixSelection(doc, table)
	if selected.ambiguous || len(selected.rows) != 1 || len(selected.columns) != 1 || len(selected.grades) != 1 {
		return true, false
	}
	facts := readReportProtection(doc)
	subject, degree, subjectOK, degreeOK := protectionPartCriteria(doc, facts.parts[table-1])
	if !subjectOK || !degreeOK {
		return true, false
	}
	x, y := degree.index+1, subject.index+1
	for i, line := range []int{selected.rows[0], selected.columns[0], selected.grades[0]} {
		cell := doc.Lines[line].Matrix
		positions := [3][2]int{{0, y}, {x, 0}, {x, y}}
		if [2]int{cell.X, cell.Y} != positions[i] ||
			strings.Join(strings.Fields(cell.ActualText), "") != matrixFixedText(cell) {
			return true, false
		}
	}
	return true, true
}
