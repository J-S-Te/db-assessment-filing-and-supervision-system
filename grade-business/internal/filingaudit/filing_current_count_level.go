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
