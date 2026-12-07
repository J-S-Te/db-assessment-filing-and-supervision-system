package filingaudit

import (
	"cmp"
	"slices"
	"strings"
)

// identifyIssueOccurrence 用途 用检查职责、原件格位与结构化实填值识别机器发现。
// 参数 issue 为当前批次的问题，已有对外标识继续保留。
// 返回值 带可选事实键的问题。原件、字段或事实不足时继续使用历史标识。
func identifyIssueOccurrence(issue Issue) Issue {
	if issue.Source == "human" || issue.RuleID == "" || len(issue.Evidence) == 0 {
		return issue
	}
	checkpoint := cmp.Or(issue.CheckKey, issue.Field)
	if checkpoint == "" {
		return issue
	}
	actual := strings.ToLower(normalizedEvidenceText(cmp.Or(issue.Actual, issue.Wrong)))
	expected := strings.ToLower(normalizedEvidenceText(cmp.Or(issue.Expected, issue.Correct)))
	if issueRedactedValue.MatchString(actual) || issueRedactedValue.MatchString(expected) {
		return issue // 脱敏后等形的不同实际值不能合并。
	}
	// 同一行的引文可能同时支持多个独立发现。旧记录没有明确事实类型或实填值时，
	// 保留历史归并口径，不能仅靠相同引文创建新的事实键。
	if actual == "" && expected == "" && issue.FindingType == "" {
		return issue
	}
	anchors := make([]string, 0, len(issue.Evidence))
	var primary []string
	place := normalizeIssuePosition(issue.Place)
	for _, ref := range issue.Evidence {
		anchor := issuePhysicalOccurrence(ref, issue.FindingType == contradictoryEvidenceFinding)
		if anchor == "" {
			return issue
		}
		anchors = append(anchors, anchor)
		if place != "" && normalizeIssuePosition(ref.Location) == place {
			primary = append(primary, anchor)
		}
	}
	slices.Sort(primary)
	if primary = slices.Compact(primary); len(primary) == 1 && issue.FindingType != contradictoryEvidenceFinding {
		// 有独立定位的主问题可以补充旁证，主问题的格位不变。
		anchors = primary
	}
	slices.Sort(anchors)
	issue.OccurrenceKey, _ = fingerprint("filing-occurrence-v1", comparable(issue.Subject),
		issue.RuleID, checkpoint, issue.Field, issue.FindingType, actual, expected, slices.Compact(anchors))
	return issue
}

// issuePhysicalOccurrence 用途 锁定附件成员、物理位置和可选逐字证据。
// 参数 ref 为原件引用，withQuote 表示缺少结构化值时须以引文字面区别事实。
// 返回值 可比物理摘要。附件、位置或所需引文不明时为空。
func issuePhysicalOccurrence(ref Evidence, withQuote bool) string {
	if ref.AttachmentID == "" || ref.Location == "" && ref.WordAnchor == (WordEvidenceAnchor{}) &&
		ref.PDFAnchor == (PDFEvidenceAnchor{}) {
		return ""
	}
	quote := ""
	if withQuote {
		quote = normalizedEvidenceText(ref.Quote)
		if quote == "" || issueRedactedValue.MatchString(ref.Quote) {
			return ""
		}
	}
	word, pdf := ref.WordAnchor, ref.PDFAnchor
	position := normalizeIssuePosition(ref.Location)
	if word.Table > 0 && word.Row > 0 && word.Column > 0 {
		word.Paragraph = 0 // 同一物理单元格内有多个可回查的段落。
		position = ""
	} else if pdf.Normalized.Page > 0 {
		pdf.Page, pdf.BBox, position = 0, [4]float64{}, ""
	} else if pdf.Page > 0 && pdf.BBox != [4]float64{} {
		position = ""
	}
	key, _ := fingerprint(ref.AttachmentID, ref.FileName, ref.ScopeID, position,
		word, pdf, ref.Kind, ref.VisualRegionID, quote)
	return key
}

// keyedIssueMatch 用途 识别有明确事实键的机器结论，保护人工卡和独立缺陷。
// 参数 first、second 为可能重复的原件问题。
// 返回值 两个布尔值依次为同一事实和已具备事实键可裁定。
func keyedIssueMatch(first, second Issue) (bool, bool) {
	if first.OccurrenceKey == "" || second.OccurrenceKey == "" {
		return false, false
	}
	return first.Source != "human" && second.Source != "human" &&
		first.OccurrenceKey == second.OccurrenceKey, true
}
