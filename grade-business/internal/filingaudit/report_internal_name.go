package filingaudit

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

const reportInternalNameKey = "report_system_name_consistency"

var reportFiledObjectName = regexp.MustCompile(
	`^(?:本次|此次)(?:备案|定级)的[\s　]*(.+?)[\s　]*的(?:网络安全保护义务|网络安全保护等级|安全保护等级)`)
var reportDeployedObjectName = regexp.MustCompile(`^(.+?)[\s　]*(?:部署|运行)[在于]`)
var reportObjectAlias = regexp.MustCompile(`(?:以下简称|简称)(?:为)?[\s　]*[“「"‘]?([^”」"’）)，,；;。\n]+)`)

// planReportInternalNames 用途 核验报告正文是否漏写结论表对象名称末尾的“系统”。
// 参数 doc 为单份具备正文和结论表物理位置的报告。
// 返回值 每个可定位的名称缺陷，包含实际段落和 R14 名称实填格证据。
func planReportInternalNames(doc Document) []AuditSubcheck {
	full, conclusion := uniqueSemanticCoreValue(doc, reportConclusionNames(doc), dateObjectName)
	stem, hasSuffix := strings.CutSuffix(full, "系统")
	if !hasSuffix || stem == "" || hasAmbiguousObjectNumbers([]Document{doc}) {
		return nil
	}
	body := doc.Lines
	if annex := slices.IndexFunc(body, func(line Line) bool {
		return (line.Structure == nil || line.Structure.Table == 0) &&
			reportAnnexHeading.MatchString(fieldText(line.Text))
	}); annex >= 0 {
		body = body[:annex]
	}
	actualLines := actualProtectionLines(body)
	declaredAlias := declaresReportObjectAlias(actualLines, full, stem)
	expected := unwrapReportObjectName(conclusion.Quote)
	sections := semanticSectionCodes(doc)
	var plan []AuditSubcheck
	for i, line := range actualLines {
		if sections[i] == "COVER" || line.Structure != nil && line.Structure.Table != 0 {
			continue
		}
		for _, clause := range strings.FieldsFunc(line.Text, func(ch rune) bool {
			return strings.ContainsRune("，,。；;\n", ch)
		}) {
			actual, quote := reportObjectNameClaim(strings.TrimSpace(clause), sections[i], declaredAlias)
			if !reportObjectSuffixOmitted(actual, stem) {
				continue
			}
			ref, ok := semanticOriginalAnchor(doc, doc.evidenceAt(line.Location, quote))
			if ok {
				plan = append(plan, reportInternalNameIssue(doc, ref, conclusion, sections[i], actual, expected))
				break
			}
		}
	}
	return plan
}

// reportObjectNameClaim 用途 从当前对象的明确名称字段、责任声明或构成描述读取原文名称。
// 参数 clause、section 为报告分句和章节，declaredAlias 表示已明确声明短名。
// 返回值 当前对象名称原文及证明其角色的连续引文，通称和普通业务描述返回空。
func reportObjectNameClaim(clause, section string, declaredAlias bool) (string, string) {
	if separator := strings.IndexAny(clause, "：:"); separator >= 0 {
		label := strings.TrimSpace(headingPrefix.ReplaceAllString(clause[:separator], ""))
		if slices.Contains(labels["system"], label) {
			_, width := utf8.DecodeRuneInString(clause[separator:])
			return strings.TrimSpace(clause[separator+width:]), clause
		}
	}
	if match := reportFiledObjectName.FindStringSubmatch(clause); len(match) == 2 {
		return match[1], match[0]
	}
	if section == "R02" && !declaredAlias {
		if match := reportDeployedObjectName.FindStringSubmatch(clause); len(match) == 2 {
			return match[1], match[0]
		}
	}
	return "", ""
}

// reportObjectSuffixOmitted 用途 判断正式名称是否省去末尾“系统”，包括把“系统”放到名称括号外。
// 参数 raw 为正文候选名称，stem 为结论表完整名称去掉末尾“系统”后的比较值。
// 返回值 仅差完整名称的末尾“系统”时为真。
func reportObjectSuffixOmitted(raw, stem string) bool {
	if dateObjectName(raw) == stem {
		return true
	}
	inside, hasOuterSuffix := strings.CutSuffix(raw, "系统")
	return hasOuterSuffix && unwrapReportObjectName(inside) != strings.TrimSpace(inside) &&
		dateObjectName(inside) == stem
}

// declaresReportObjectAlias 用途 识别报告是否明确把该短名定义为当前完整名称的简称。
// 参数 lines、full、stem 为实际正文、R14 完整名称和待核简写的比较值。
// 返回值 简称由同一分句中的完整名称或“本系统”等自称限定时为真。
func declaresReportObjectAlias(lines []Line, full, stem string) bool {
	for _, line := range lines {
		for _, index := range reportObjectAlias.FindAllStringSubmatchIndex(line.Text, -1) {
			if dateObjectName(line.Text[index[2]:index[3]]) != stem {
				continue
			}
			before := line.Text[:index[0]]
			start := strings.LastIndexAny(before, "，,；;。\n") + 1
			subject := dateObjectName(strings.TrimRight(before[start:], " \t　（(“”「」\"‘’"))
			if subject == "本系统" || subject == "本定级对象" || strings.HasSuffix(subject, full) {
				return true
			}
		}
	}
	return false
}

// unwrapReportObjectName 用途 取出被全角或半角括号包住的名称并保留其原始拼写。
// 参数 text 为报告原件中的单个名称实填值。
// 返回值 仅移除完整外层括号和外缘空白后，可直接用于更正建议的原文名称。
func unwrapReportObjectName(text string) string {
	text = strings.TrimSpace(text)
	for strings.HasPrefix(text, "(") || strings.HasPrefix(text, "（") {
		if !outerObjectNameParens(strings.NewReplacer("（", "(", "）", ")").Replace(text)) {
			break
		}
		_, first := utf8.DecodeRuneInString(text)
		_, last := utf8.DecodeLastRuneInString(text)
		text = strings.TrimSpace(text[first : len(text)-last])
	}
	return text
}

// reportInternalNameIssue 用途 生成同一报告内可独立定位和更正的名称事项。
// 参数 doc、ref、conclusion、section、actual、expected 为报告、两处原件、实际章节及双方名称。
// 返回值 可在首版和终审复用的同一材料缺陷回执。
func reportInternalNameIssue(doc Document, ref, conclusion Evidence, section, actual, expected string) AuditSubcheck {
	const title = "报告各处对象名称一致性"
	item := AuditSubcheck{RuleID: SystemInformationRuleID, Key: reportInternalNameKey, Title: title,
		Status: "issue_found", Evidence: []Evidence{ref, conclusion},
		Message: fmt.Sprintf("定级报告 %s 将定级对象名称写为“%s”。请按 R14 结论表统一为“%s”。",
			section, actual, expected)}
	setFieldOccurrence(&item, doc, ref.Location)
	item.finding = reviewFinding{Kind: "defect", FindingType: "mismatch", Code: section,
		Field: item.Key, CheckKey: item.Key, AuditScope: item.ScopeKey, Place: title,
		Actual: actual, Expected: expected}
	return item
}
