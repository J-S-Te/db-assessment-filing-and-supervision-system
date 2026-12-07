package filingaudit

import (
	"regexp"
	"strings"
)

const unitComparisonPending = "对象归属待核。已定位备案表表一 01 单位名称和报告 R01 定级责任单位，请先确认两份材料对应同一对象。"
const unitComparisonMatch = "备案表表一 01 与定级报告 R01 的单位名称一致。"

var unitResponsibilityHeading = regexp.MustCompile(`(?i)^(?:(?:[（(]一[）)]|R01[、.：:\s]*)\s*)?责任主体[：:]?$`)
var unitResponsibilityEnd = regexp.MustCompile(
	`(?i)^(?:[（(][二三四五六七八九十]+[）)]|[二三四五六七八九十][、.．]|R(?:0[2-9]|1[0-4])(?:[、.：:\s]|$)|定级对象构成$)`)
var reportAnnexHeading = regexp.MustCompile(`^(?:附录|附件)(?:$|[一二三四五六七八九十0-9、.．：:\s])`)
var historicalUnitClause = regexp.MustCompile(`^(?:历史情况|历史定级|原定级|原先|此前|原来|上次|拟由|曾由)`)

var declaredClassificationUnit = regexp.MustCompile(
	`^([^：:]{2,90}?)(?:为|是)(?:本次|本|该)?(?:定级对象|系统|网络|网络安全等级保护对象)(?:的)?定级责任单位$`)

// unitComparisonReadings 用途 读取备案表表一 01 与报告明确声明的定级责任单位。
// 参数 doc 为本轮参与单位核对的真实备案表或报告。
// 返回值 仅含本角色的可读原文及原件位置。
func unitComparisonReadings(doc Document) []value {
	var found []value
	if doc.Kind == form {
		for _, reading := range identityFieldReadings(doc, filingUnitNameSpec) {
			if len(reading.evidence) == 1 {
				found = append(found, value{text: reading.text, source: reading.evidence[0]})
			}
		}
		return found
	}
	if doc.Kind != report {
		return nil
	}
	for _, line := range actualProtectionLines(unitResponsibilityLines(doc.Lines)) {
		for _, clause := range strings.FieldsFunc(line.Text, func(r rune) bool {
			return strings.ContainsRune("，,；;。", r)
		}) {
			clause = strings.TrimSpace(clause)
			if name := declaredUnitName(clause); name != "" {
				found = append(found, value{text: name, source: filingLineEvidence(doc, line, clause)})
			}
		}
	}
	return found
}

// unitResponsibilityLines 用途 限定报告实际 R01 责任主体章节，排除目录后的其他章节和附件。
// 参数 lines 为完整报告，保留物理段落位置。
// 返回值 首个责任主体章节中的正文行，找不到时为空。
func unitResponsibilityLines(lines []Line) []Line {
	start := -1
	for i, line := range lines {
		if line.Structure != nil && line.Structure.Table != 0 {
			continue
		}
		text := fieldText(line.Text)
		if reportAnnexHeading.MatchString(text) {
			if start < 0 {
				return nil
			}
			return lines[start:i]
		}
		if start >= 0 && unitResponsibilityEnd.MatchString(text) {
			return lines[start:i]
		}
		if start < 0 && unitResponsibilityHeading.MatchString(text) {
			start = i + 1
		}
	}
	if start >= 0 {
		return lines[start:]
	}
	return nil
}

// declaredUnitName 用途 从字段或明确责任声明中分离实际单位名称。
// 参数 clause 为经过示例过滤的独立原文分句。
// 返回值 明确的定级责任单位名称，其他单位角色留空。
func declaredUnitName(clause string) string {
	if historicalUnitClause.MatchString(clause) {
		return ""
	}
	label, name, colon := labeledCitation(clause)
	if colon && (label == "定级责任单位" || label == "定级责任单位名称") {
		return name
	}
	compact := strings.Join(strings.Fields(clause), "")
	if match := declaredClassificationUnit.FindStringSubmatch(compact); len(match) == 2 {
		return match[1]
	}
	return ""
}

// plannedUnitFollowupComparison 用途 在独立原文足以确认单位比较口径时前置回执。
// 参数 forms、reportDoc 为本轮备案表候选与报告，sources 为已提供的可核验原文。
// 返回值 已确认同名或明确归属待核的回执，其他情形由模型进行语义核对。
func plannedUnitFollowupComparison(forms []reviewedDocument, reportDoc Document,
	sources []preparedSource,
) (Result, bool) {
	if len(forms) != 1 {
		return Result{}, false
	}
	formDoc := forms[0].doc
	left, leftRefs := valuesFor(unitComparisonReadings(formDoc), unitComparisonNameKey)
	right, rightRefs := valuesFor(unitComparisonReadings(reportDoc), unitComparisonNameKey)
	if len(left) != 1 || len(right) != 1 || len(leftRefs) == 0 || len(rightRefs) == 0 {
		return Result{}, false
	}
	refs := []Evidence{leftRefs[0], rightRefs[0]}
	if !separateMaterialSources(refs[0], refs[1]) || len(localAuditSourceIDs(refs, sources)) != 2 {
		return Result{}, false
	}
	result := Result{RuleID: UnitInformationRuleID, Evidence: refs, Status: "manual",
		Message: unitComparisonPending}
	if !sameDateComparisonObject(formDoc, reportDoc) {
		result.findings = []reviewFinding{{Kind: "pending", Field: "filing_unit_name", Code: "R01",
			Place: "表一 01 与报告 R01", Source: "local_rules", Text: result.Message, Evidence: refs}}
		return result, true
	}
	if left[0] != right[0] {
		return Result{}, false
	}
	result.Status, result.Message = "pass", unitComparisonMatch
	return result, true
}

// unitComparisonNameKey 用途 保留单位名称的实际字符，去除排版空白和无实填意义的内容。
// 参数 name 为已定位单位栏或明确责任声明给出的名称。
// 返回值 可用于精确核对的实际名称。
func unitComparisonNameKey(name string) string {
	if dateObjectName(name) == "" {
		return ""
	}
	compact := strings.Join(strings.Fields(name), "")
	if containsOne(strings.ToUpper(compact), []string{"XX单位", "XX部门"}) {
		return ""
	}
	switch compact {
	case "相关单位", "有关单位", "本单位", "该单位", "XX单位", "xx单位":
		return ""
	default:
		return compact
	}
}

// plannedUnitReportCheck 用途 从同一报告的 R01 原文完成定级责任单位与绑定单位的核对。
// 参数 reportDoc、unit、sources 为当前报告、绑定名录与本轮原件引用。
// 返回值 只有唯一的定级责任单位全称和名录完全一致时发布已核结果。
func plannedUnitReportCheck(reportDoc Document, unit Unit, sources []preparedSource) (Result, bool) {
	names, refs := valuesFor(unitComparisonReadings(reportDoc), unitComparisonNameKey)
	name := unitComparisonNameKey(unit.directoryName())
	if name == "" || len(names) != 1 || len(refs) == 0 || names[0] != name ||
		len(localAuditSourceIDs(refs[:1], sources)) != 1 {
		return Result{}, false
	}
	return Result{RuleID: UnitInformationRuleID, Status: "pass", Evidence: refs[:1],
		Message: "定级报告 R01 实填定级责任单位与系统绑定单位全称一致。"}, true
}
