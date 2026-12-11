package filingaudit

import (
	"regexp"
	"slices"
	"sort"
	"strings"
	"unicode"
)

type orderedEvidenceLine struct {
	location string
	text     string
}

var sectionHeadingPattern = regexp.MustCompile(`^\s*(?:[（(]([一二三四五六七八九十百]+)[）)]|([一二三四五六七八九十百]+)、|([0-9]+(?:\.[0-9]+)*)[、.．])\s*`)

// SectionHeadingLevel 用途 判断段落是否像章节标题并返回层级；0 表示正文。
// 参数 text 为段落原文。
// 返回值 一级、二级或三级标题层级，正文为 0。
func SectionHeadingLevel(text string) int {
	value := strings.TrimSpace(text)
	if value == "" || len([]rune(value)) >= 25 || strings.ContainsAny(value, "。；;！？?") {
		return 0
	}
	match := sectionHeadingPattern.FindStringSubmatch(value)
	if match == nil {
		return 0
	}
	if match[1] != "" {
		return 2
	}
	if match[2] != "" {
		return 1
	}
	return 1 + strings.Count(match[3], ".")
}

type evidenceDisplayPosition struct {
	document                      materialKey
	location, kind, region, quote string
	table, row, column            int
	pdf                           PDFEvidenceAnchor
}

// DeduplicateAndSortEvidence 用途 以材料身份和原件位置收口并按阅读顺序排列证据。
// 参数 refs 为当前问题或子项的引文。
// 返回值 同一原始定位仅保留一条，不同单元格或图像区域可逐个打开。
func DeduplicateAndSortEvidence(refs []Evidence) []Evidence {
	if len(refs) == 0 {
		return nil
	}
	seen := make(map[evidenceDisplayPosition]int, len(refs))
	unique := make([]Evidence, 0, len(refs))
	for _, ref := range refs {
		position := evidencePosition(ref)
		i, found := seen[position]
		if !found && (ref.Kind == "image_location" || ref.Kind == "image") {
			i = slices.IndexFunc(unique, func(other Evidence) bool {
				return comparableImageReference(ref, other)
			})
			found = i >= 0
		}
		if found {
			prior := &unique[i]
			if preferEvidenceDisplay(ref, *prior) {
				*prior = ref
				seen[position] = i
			}
			continue
		}
		seen[position] = len(unique)
		unique = append(unique, ref)
	}
	sort.SliceStable(unique, func(i, j int) bool { return evidenceReadingOrder(unique[i], unique[j]) })
	return unique
}

// comparableImageReference 用途 合并同张原图的纯定位入口和图像引文。
// 参数 first、second 为两个原图引用。
// 返回值 可确认指向同一图且至少一项只是定位时为真。
func comparableImageReference(first, second Evidence) bool {
	if !(first.Kind == "image_location" && second.Kind == "image" ||
		first.Kind == "image" && second.Kind == "image_location") {
		return false
	}
	return first.materialKey() == second.materialKey() && first.Location != "" && first.Location == second.Location &&
		(first.VisualRegionID == second.VisualRegionID || first.VisualRegionID == "" || second.VisualRegionID == "")
}

// preferEvidenceDisplay 用途 为同一原始格位选择更可核实且可标黄的展示引用。
// 参数 candidate、prior 为同一原始位置的两条证据。
// 返回值 候选应替代当前证据时为真。
func preferEvidenceDisplay(candidate, prior Evidence) bool {
	checked, priorChecked := candidate.VerificationStatus == evidenceVerified, prior.VerificationStatus == evidenceVerified
	if checked != priorChecked {
		return checked
	}
	if candidate.HasDirectQuote() != prior.HasDirectQuote() {
		return candidate.HasDirectQuote()
	}
	if (candidate.HighlightSnippet != "") != (prior.HighlightSnippet != "") {
		return candidate.HighlightSnippet != ""
	}
	return evidenceReadingOrder(candidate, prior)
}

// evidencePosition 用途 使用稳定原件坐标标识一个可独立打开的证据位置。
// 参数 ref 为已核验的公开引用。
// 返回值 物理格位优先的去重键，无格位时使用段、页或图像位置。
func evidencePosition(ref Evidence) evidenceDisplayPosition {
	key := evidenceDisplayPosition{document: ref.materialKey(), location: ref.Location, kind: ref.Kind,
		region: ref.VisualRegionID, pdf: ref.PDFAnchor}
	if ref.Kind == "" || ref.Kind == "text" {
		key.kind = ""
		anchor := ref.WordAnchor
		switch {
		case anchor.TableIndex > 0 && anchor.RawRow > 0 && anchor.RawCol > 0:
			key.table, key.row, key.column, key.location = anchor.TableIndex, anchor.RawRow, anchor.RawCol, ""
		case anchor.Table > 0 && anchor.Row > 0 && anchor.Column > 0:
			key.table, key.row, key.column, key.location = anchor.Table, anchor.Row, anchor.Column, ""
		}
	}
	if key.location == "" && key.table == 0 && key.pdf.Page == 0 {
		key.quote = ref.Quote
	}
	return key
}

// evidenceReadingOrder 用途 将备案表依据排在报告对照之前，按各材料的段页顺序排列。
// 参数 left、right 为准备展示的两个原件引用。
// 返回值 左侧应排在前面时为真。
func evidenceReadingOrder(left, right Evidence) bool {
	if left.AnchorRole != right.AnchorRole {
		if left.AnchorRole == "source" || right.AnchorRole == "" {
			return true
		}
		if right.AnchorRole == "source" || left.AnchorRole == "" {
			return false
		}
	}
	if left.FileName != right.FileName {
		return left.FileName < right.FileName
	}
	if left.AttachmentID != right.AttachmentID {
		return left.AttachmentID < right.AttachmentID
	}
	if a, b := evidenceReadingPosition(left), evidenceReadingPosition(right); a != b {
		return a < b
	}
	if left.Location != right.Location {
		return left.Location < right.Location
	}
	a, b := left.PDFAnchor.Normalized.BBox, right.PDFAnchor.Normalized.BBox
	if a[0] != b[0] {
		return a[0] < b[0]
	}
	return a[1] < b[1]
}

// evidenceReadingPosition 用途 取得可按数值比较的原件段号或页码。
// 参数 ref 为一个原件引用。
// 返回值 从一开始的段页位置，未定位时为零。
func evidenceReadingPosition(ref Evidence) int {
	if ref.WordAnchor.Paragraph > 0 {
		return ref.WordAnchor.Paragraph
	}
	if ref.PDFAnchor.Page > 0 {
		return ref.PDFAnchor.Page
	}
	if paragraph := paragraphNumber(ref.Location); paragraph > 0 {
		return paragraph
	}
	return evidencePageNumber(ref.Location)
}

// RollDownSectionTitle 用途 标题证据自动下钻到同章节正文，空白章节停止不越界。
// 参数 doc 为原件，ref 为可能的标题引文。
// 返回值 精确定位后的引文；空白章节保留标题并标记不可回查。
func RollDownSectionTitle(doc Document, ref Evidence) Evidence {
	level := SectionHeadingLevel(ref.Quote)
	if level == 0 {
		level = SectionHeadingLevel(evidenceLocationText(doc, ref.Location))
	}
	if level == 0 {
		return ref
	}
	index := lineIndexByLocation(doc.Lines, ref.Location)
	if index < 0 {
		return ref
	}
	for i := index + 1; i < len(doc.Lines); i++ {
		text := strings.TrimSpace(fieldText(doc.Lines[i].Text))
		if text == "" {
			continue
		}
		nextLevel := SectionHeadingLevel(text)
		if nextLevel > 0 && nextLevel <= level {
			ref.VerificationStatus = evidenceUnverifiable
			return ref
		}
		if nextLevel == 0 {
			ref.Location, ref.WordAnchor, ref.PDFAnchor = doc.Lines[i].Location, originalWordAnchor(doc.Lines[i]), doc.Lines[i].PDFAnchor
			ref.Quote = evidenceQuote(text)
			ref.VerificationStatus = ""
			return ref
		}
	}
	ref.VerificationStatus = evidenceUnverifiable
	return ref
}

func evidenceLocationText(doc Document, location string) string {
	for _, line := range doc.Lines {
		if line.Location == location {
			return fieldText(line.Text)
		}
	}
	return ""
}

func lineIndexByLocation(lines []Line, location string) int {
	return slices.IndexFunc(lines, func(line Line) bool { return line.Location == location })
}

func (locator *evidenceLocator) rollAndFallback(ref Evidence) (Evidence, bool) {
	doc := locator.documents[ref.materialKey()]
	if doc == nil || doc.pdf || len(doc.ordered) == 0 || ref.Kind != "" || strings.TrimSpace(ref.Quote) == "" {
		return ref, false
	}
	index := -1
	for i, line := range doc.ordered {
		if line.location == ref.Location {
			index = i
			break
		}
	}
	level := SectionHeadingLevel(ref.Quote)
	if level == 0 && index >= 0 {
		level = SectionHeadingLevel(doc.ordered[index].text)
	}
	if level > 0 && index >= 0 {
		for i := index + 1; i < len(doc.ordered); i++ {
			text := strings.TrimSpace(doc.ordered[i].text)
			if text == "" {
				continue
			}
			next := SectionHeadingLevel(text)
			if next > 0 && next <= level {
				ref.VerificationStatus = evidenceUnverifiable
				return ref, true
			}
			if next == 0 {
				ref.Location = doc.ordered[i].location
				ref.Quote = evidenceQuote(fieldText(text))
				ref.HighlightSnippet = ""
				if cell, ok := doc.cellAt[ref.Location]; ok {
					ref.WordAnchor = cell
				}
				ref.VerificationStatus = ""
				return ref, true
			}
		}
		return ref, false
	}
	if locator.verificationStatus(ref) == evidenceVerified {
		return ref, false
	}
	quote := normalizedEvidenceText(strings.TrimSuffix(strings.TrimSpace(ref.Quote), "…"))
	best, bestScore := "", 0.0
	for _, line := range doc.ordered {
		score := evidenceSimilarity(quote, normalizedEvidenceText(line.text))
		if score > bestScore {
			best, bestScore = line.location, score
		}
	}
	if best == "" || bestScore < 0.90 || best == ref.Location {
		return ref, false
	}
	ref.Location = best
	ref.HighlightSnippet = ""
	if cell, ok := doc.cellAt[best]; ok {
		ref.WordAnchor = cell
	}
	ref.PDFAnchor = PDFEvidenceAnchor{}
	ref.VerificationStatus = ""
	return ref, true
}

// DeduplicateConclusionEvidence 用途 在结论合并完成后只清理自身证据，不跨子项借用。
// 参数 conclusions 为统一结论。
// 返回值 同一子项内严格去重的证据，不同子项和不同原件不受影响。
func DeduplicateConclusionEvidence(conclusions []AuditConclusion) []AuditConclusion {
	for i := range conclusions {
		conclusions[i].Evidence = DeduplicateAndSortEvidence(conclusions[i].Evidence)
	}
	return conclusions
}

func evidenceSimilarity(left, right string) float64 {
	a, b := evidenceRunes(left), evidenceRunes(right)
	if len(a) == 0 || len(b) == 0 {
		return 0
	}
	set := make(map[rune]bool, len(a))
	for _, r := range a {
		set[r] = true
	}
	intersection := 0
	for _, r := range b {
		if set[r] {
			intersection++
		}
	}
	return float64(intersection) / float64(len(a)+len(b)-intersection)
}

func evidenceRunes(text string) []rune {
	var out []rune
	for _, r := range strings.ToLower(text) {
		if !unicode.IsSpace(r) && !unicode.IsPunct(r) {
			out = append(out, r)
		}
	}
	return out
}
