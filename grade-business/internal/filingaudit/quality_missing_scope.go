package filingaudit

import (
	"regexp"
	"slices"
	"strings"
)

type qualityReportField struct {
	section    string
	checkpoint string
	equivalent string
}

var qualityReportFields = map[string]qualityReportField{
	"业务信息等级":     {"R09", "business_report_grade", ""},
	"业务信息安全保护等级": {"R09", "business_report_grade", ""},
	"系统服务等级":     {"R13", "service_report_grade", ""},
	"系统服务安全保护等级": {"R13", "service_report_grade", ""},
	"最终等级":       {"R14", "report_actual_final_grade", finalProtectionComparisonField},
	"最终保护等级":     {"R14", "report_actual_final_grade", finalProtectionComparisonField},
	"最终安全保护等级":   {"R14", "report_actual_final_grade", finalProtectionComparisonField},
	"数据分类":       {"R04", "report_data_categories", ""},
	"数据类型":       {"R04", "report_data_categories", ""},
	"承载数据类型":     {"R04", "report_data_categories", ""},
	"数据分级":       {"R04", "report_data_classification", ""},
	"数据分类分级":     {"R04", "report_data_classification", ""},
	"业务功能":       {"R03", "report_business_functions", ""},
	"业务范围":       {"R03", "report_business_boundary", ""},
}

var qualityMissingTerm = regexp.MustCompile(`未见|缺少|缺失|未说明|未载明|未明确|未记载`)
var qualityMissingFieldSeparator = regexp.MustCompile(`以及|和|与|及|、`)

// filterQualityPublicationFindings 用途 在发布前用完整报告和已验收回执剔除窗口误报。
// 参数 review、passedGroups、docs、issues 为质量意见、终审检查点、同批原件和已核实问题。
// 返回值 已过滤的质量审核结果，保留原始回包供复用。
func filterQualityPublicationFindings(review *QualityReview, passedGroups []AuditSubcheck, docs []Document,
	issues []Issue,
) *QualityReview {
	if review == nil || len(review.Findings) == 0 || len(docs) == 0 {
		return review
	}
	passed := make(map[string][]Evidence)
	for _, item := range passedGroups {
		if item.Status == "checked" && !item.partial && len(item.Evidence) != 0 {
			passed[item.Key] = append(passed[item.Key], item.Evidence...)
		}
	}
	sections := make(map[int][]string)
	findings := slices.DeleteFunc(slices.Clone(review.Findings), func(finding QualityFinding) bool {
		if !keepQualityAtPublication(finding) || repeatsLocalDataFloor(finding, issues) {
			return true
		}
		fields := missingQualityReportFields(finding)
		matrixClaim := finding.Category == "classification" &&
			(finding.Severity == "defect" || finding.CarriedOver && finding.Severity == "review") &&
			strings.Contains(finding.Message, "列")
		if len(fields) == 0 && !matrixClaim {
			return false
		}
		target, ok := qualityReportIndex(finding.Evidence, docs)
		if !ok {
			return false
		}
		if matrixClaim {
			return qualityMatrixClaimDisproved(finding, docs[target])
		}
		if sections[target] == nil {
			sections[target] = semanticSectionCodes(docs[target])
		}
		for _, field := range fields {
			doc := docs[target]
			if !qualityReportFieldProven(doc, sections[target], field.section, passed[field.checkpoint]) &&
				(field.equivalent == "" ||
					!qualityReportFieldProven(doc, sections[target], field.section, passed[field.equivalent])) {
				return false
			}
		}
		return true
	})
	if len(findings) == len(review.Findings) {
		return review
	}
	filtered := *review
	filtered.Findings = findings
	filtered.Dropped += len(review.Findings) - len(findings)
	return &filtered
}

// repeatsLocalDataFloor 用途 只在同一原件的数据依据与最终实填等级吻合时过滤重复模型结论。
// 参数 finding、issues 为该质量结论和本批确定性缺陷。
// 返回值 已有同一数据等级下限缺陷时为真，独立冲突继续保留。
func repeatsLocalDataFloor(finding QualityFinding, issues []Issue) bool {
	if finding.Category != "classification" || finding.Type != "fact_conflict" ||
		finding.Severity != "defect" || finding.CarriedOver || strings.ContainsAny(finding.Message, "；;") ||
		!containsOne(finding.Message, []string{"至少", "下限", "最低", "不得低于", "不低于"}) {
		return false
	}
	var levels []string
	for _, text := range matrixLevelMention.FindAllString(finding.Message, -1) {
		value := levelValue(text)
		if value != "" && !slices.Contains(levels, value) {
			levels = append(levels, value)
		}
	}
	if len(levels) != 2 {
		return false
	}
	for _, issue := range issues {
		if firstNonEmpty(issue.CheckKey, issue.Field) != finalDataFloorField ||
			issue.Status != "confirmed" || issue.Source != "local_rules" || len(issue.Evidence) != 2 ||
			!slices.Contains(levels, levelValue(issue.Expected)) || !slices.Contains(levels, levelValue(issue.Actual)) {
			continue
		}
		data, grade := issue.Evidence[0], issue.Evidence[1]
		if data.materialKey() != grade.materialKey() || data.AttachmentID == "" ||
			slices.ContainsFunc(finding.Evidence, func(ref Evidence) bool {
				return ref.materialKey() != grade.materialKey()
			}) {
			continue
		}
		hasData := slices.ContainsFunc(finding.Evidence, func(ref Evidence) bool {
			return ref.Location == data.Location && ref.Quote != "" && data.Quote != "" &&
				qualityQuoteMatches(ref.Quote, data.Quote)
		})
		hasGrade := slices.ContainsFunc(finding.Evidence, func(ref Evidence) bool {
			return (ref.Location == grade.Location || strings.Contains(ref.Quote, "最终")) &&
				typedEvidenceValue("level", ref.Quote) == levelValue(issue.Actual)
		})
		if hasData && hasGrade {
			return true
		}
	}
	return false
}

// qualityMatrixClaimDisproved 用途 用同一矩阵原件的固定值核实模型所称的单格文字冲突。
// 参数 finding、doc 为质量意见和意见锚定的完整定级报告。
// 返回值 原格固定值正确且模型要求的值与矩阵规则冲突时为真。
func qualityMatrixClaimDisproved(finding QualityFinding, doc Document) bool {
	claim, suggested, ok := strings.Cut(finding.Message, "应为")
	suggested = strings.Trim(suggested, " 。.！!")
	for _, suffix := range []string{"不符", "不一致", "相冲突"} {
		suggested = strings.TrimSpace(strings.TrimSuffix(suggested, suffix))
	}
	if !ok || suggested == "" || matrixLevelMention.FindString(suggested) != suggested ||
		!strings.Contains(claim, "行") || strings.ContainsAny(claim, "；;。") {
		return false
	}
	compact := comparable(claim)
	degree := slices.IndexFunc(protectionDegrees[:], func(degree string) bool {
		return degreePhrase.FindString(compact) == degree && strings.Contains(compact, degree+"列")
	})
	if degree < 0 {
		return false
	}
	var axes []Line
	for _, line := range doc.Lines {
		cell := line.Matrix
		if cell != nil && cell.X == 0 && cell.Y >= 1 && matrixPhysicalTable(line) > 0 {
			axes = append(axes, line)
		}
	}
	for _, axis := range axes {
		if !slices.ContainsFunc(finding.Evidence, func(ref Evidence) bool {
			return ref.Location == axis.Location && strings.TrimSpace(ref.Quote) != "" &&
				qualityQuoteMatches(axis.Text, ref.Quote)
		}) {
			continue
		}
		if matrixClaimTablesDisproved(doc.Lines, axes, axis, degree+1, claim, suggested) {
			return true
		}
	}

	return false
}

// matrixClaimTablesDisproved 用途 核对声明涉及的全部矩阵，而不是用其中一张替代另一张。
// 参数 lines、axes、anchor 为报告行、候选行标题和已回查行标题，column、claim、suggested 为列和模型陈述。
// 返回值 无一声明矩阵支持所声称的等级、且能逐一确认原格符合模板时为真。
func matrixClaimTablesDisproved(lines, axes []Line, anchor Line, column int, claim, suggested string) bool {
	var tables []int
	if strings.Contains(claim, "表一") {
		tables = append(tables, 1)
	}
	if strings.Contains(claim, "表二") {
		tables = append(tables, 2)
	}
	if len(tables) == 0 {
		return verifiedMatrixFixedCell(lines, anchor, column, suggested)
	}
	for _, table := range tables {
		var matching []Line
		for _, axis := range axes {
			if axis.Matrix.Table == table && axis.Matrix.Y == anchor.Matrix.Y &&
				comparable(axis.Text) == comparable(anchor.Text) {
				matching = append(matching, axis)
			}
		}
		if len(matching) != 1 || !verifiedMatrixFixedCell(lines, matching[0], column, suggested) {
			return false
		}
	}
	return true
}

// verifiedMatrixFixedCell 用途 查验同一物理矩阵中客体行与损害程度列的真实文字。
// 参数 lines、axis、column、suggested 为片段、实际行标题、列号和模型声称的应有等级。
// 返回值 单元格真实文字符合模板且与模型建议不同则为真。
func verifiedMatrixFixedCell(lines []Line, axis Line, column int, suggested string) bool {
	physical := matrixPhysicalTable(axis)
	found := false
	for _, line := range lines {
		cell := line.Matrix
		if cell == nil || cell.Table != axis.Matrix.Table || matrixPhysicalTable(line) != physical ||
			cell.Y != axis.Matrix.Y || cell.X != column {
			continue
		}
		expected := matrixFixedText(cell)
		if found || expected == "" || strings.Join(strings.Fields(cell.ActualText), "") != expected ||
			levelValue(expected) == levelValue(suggested) {
			return false
		}
		found = true
	}
	return found
}

// missingQualityReportFields 用途 区分全篇缺项陈述与同段缺项、矛盾、理由不足等意见。
// 参数 finding 为待发布的质量意见。
// 返回值 该陈述明确指向的全部报告字段，无法确定口径时为空。
func missingQualityReportFields(finding QualityFinding) []qualityReportField {
	if finding.Severity != "advisory" || finding.CarriedOver || finding.Category == "text" ||
		(finding.Type != "missing" && finding.Type != "unclear" && finding.Type != "") {
		return nil
	}
	message := strings.TrimSpace(finding.Message)
	term := qualityMissingTerm.FindStringIndex(message)
	if term == nil {
		return nil
	}
	switch prefix := message[:term[0]]; prefix {
	case "", "报告", "定级报告", "全文":
	default:
		prefix = strings.TrimRight(prefix, " ，,")
		if !strings.HasPrefix(prefix, "仅见") && !strings.HasPrefix(prefix, "业务描述列出") &&
			!strings.HasPrefix(prefix, "业务描述仅见") {
			return nil
		}
		if containsOne(prefix, []string{"矛盾", "不一致", "不足", "本节", "本段", "表中", "备案表"}) {
			return nil
		}
	}
	claim := strings.TrimRight(message[term[1]:], "。.!！ ")
	var fields []qualityReportField
	for _, name := range qualityMissingFieldSeparator.Split(claim, -1) {
		name = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(name), "确定"))
		field, ok := qualityReportFields[name]
		if !ok {
			return nil
		}
		fields = append(fields, field)
	}
	return fields
}

// qualityReportIndex 用途 确认质量意见归属唯一一份定级报告和同一个材料范围。
// 参数 refs、docs 为质量意见的原件出处和批次材料。
// 返回值 报告在材料列表中的索引，范围不明或跨件时为假。
func qualityReportIndex(refs []Evidence, docs []Document) (int, bool) {
	if len(refs) == 0 || refs[0].AttachmentID == "" {
		return 0, false
	}
	key := refs[0].materialKey()
	if slices.ContainsFunc(refs, func(ref Evidence) bool { return ref.materialKey() != key }) {
		return 0, false
	}
	index := -1
	for i, doc := range docs {
		if doc.Kind != report || doc.materialKey() != key {
			continue
		}
		if index >= 0 {
			return 0, false
		}
		index = i
	}
	return index, index >= 0
}

// qualityReportFieldProven 用途 将已通过回执的同材料原文反查至完整报告的相应章节。
// 参数 doc、sections、section、refs 为报告、逐行章节索引、要求章节和通过凭证。
// 返回值 对应章节存在真实实填内容且回执能定位到该内容时为真。
func qualityReportFieldProven(doc Document, sections []string, section string, refs []Evidence) bool {
	for _, ref := range refs {
		if _, ok := semanticOriginalAnchor(doc, ref); !ok {
			continue
		}
		for i, line := range doc.Lines {
			if line.Location == ref.Location && sections[i] == section &&
				semanticReportHeading(line.Text) == "" && strings.Contains(maskPersonalData(line.Text), ref.Quote) {
				return true
			}
		}
	}
	return false
}
