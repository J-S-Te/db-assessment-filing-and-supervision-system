package filingaudit

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
)

var originalWordParagraph = regexp.MustCompile(`^第\s*([1-9][0-9]*)\s*段$`)

type wordEvidenceIndex map[materialKey]map[string]wordEvidenceLocation

type wordEvidenceLocation struct {
	WordEvidenceAnchor
	text string
}

// newWordEvidenceIndex 用途 为本批实际读取的 Word 原件登记段落及表格坐标。
// 参数 docs 为原件快照，附件、归档成员和合订范围共同确定同一来源。
// 返回值 按材料范围和原段落定位的索引。
func newWordEvidenceIndex(docs []Document) wordEvidenceIndex {
	index := make(wordEvidenceIndex)
	for _, doc := range docs {
		name := strings.ToLower(doc.FileName)
		if doc.AttachmentID == "" || !(strings.HasSuffix(name, ".docx") || strings.HasSuffix(name, ".doc")) {
			continue
		}
		locations := make(map[string]wordEvidenceLocation, len(doc.Lines))
		for _, line := range doc.Lines {
			if anchor := displayWordAnchor(line); anchor.Paragraph > 0 {
				locations[line.Location] = wordEvidenceLocation{anchor, line.Text}
			}
		}
		index[doc.materialKey()] = locations
	}
	return index
}

// originalWordAnchor 用途 从真实 Word 段落生成复核向导所用的原件坐标。
// 参数 line 为从本件 Word 原件读取的段落及可用表格结构。
// 返回值 实际段落与单元格坐标，无有效段号时为空。
func originalWordAnchor(line Line) WordEvidenceAnchor {
	match := originalWordParagraph.FindStringSubmatch(line.Location)
	if match == nil {
		return WordEvidenceAnchor{}
	}
	paragraph, err := strconv.Atoi(match[1])
	if err != nil {
		return WordEvidenceAnchor{}
	}
	anchor := WordEvidenceAnchor{Paragraph: paragraph}
	if cell := line.Structure; cell != nil {
		anchor.Table, anchor.Row, anchor.Column = cell.Table, cell.Row, cell.Column
	}
	return anchor
}

// displayWordAnchor 用途 在发布用的 Word 逻辑位置上附加原始 DOM 格位。
// 参数 line 为带原文段号和未展开 Word 结构的来源。
// 返回值 新旧定位兼容的公开锚点。
func displayWordAnchor(line Line) WordEvidenceAnchor {
	anchor := originalWordAnchor(line)
	if cell := line.Structure; anchor.Paragraph > 0 && cell != nil {
		anchor.TableIndex, anchor.RawRow, anchor.RawCol = cell.TableIndex, cell.RawRow, cell.RawCol
	}
	return anchor
}

// anchor 用途 为发布的真实依据绑定结构坐标，保留原定位和裁切摘要。
// 参数 refs 为已经过原件核验的公开依据。
// 返回值 带有可核对坐标的引文副本，历史定位保持可用。
func (index wordEvidenceIndex) anchor(refs []Evidence) []Evidence {
	anchored := slices.Clone(refs)
	for i, ref := range anchored {
		location := ref.Location
		if ref.Kind == "image" || ref.Kind == "image_location" {
			location, _, _ = strings.Cut(location, " · ")
		}
		line := index[ref.materialKey()][location]
		if coordinate := line.WordEvidenceAnchor; coordinate.Paragraph != 0 {
			anchored[i].WordAnchor = coordinate
			if ref.HighlightSnippet == "" && ref.VerificationStatus != evidenceUnverifiable {
				anchored[i].HighlightSnippet = wordHighlightSnippet(ref, []string{line.text})
			}
		}
	}
	return anchored
}

type pdfEvidenceIndex map[materialKey]map[string][]Line

// newPDFEvidenceIndex 用途 按同一物理 PDF 及页位置登记原件文字，用于发布时恢复坐标。
// 参数 docs 为当前材料快照。
// 返回值 每份原件各页内的实际文本行，包含没有坐标的候选以检测引文歧义。
func newPDFEvidenceIndex(docs []Document) pdfEvidenceIndex {
	index := make(pdfEvidenceIndex)
	for _, doc := range docs {
		if doc.AttachmentID == "" || !strings.HasSuffix(strings.ToLower(doc.FileName), ".pdf") {
			continue
		}
		pages := make(map[string][]Line)
		for _, line := range doc.Lines {
			pages[line.Location] = append(pages[line.Location], line)
		}
		index[doc.materialKey()] = pages
	}
	return index
}

// anchor 用途 为已有同件同页的唯一 PDF 引文补齐可验证的矩形。
// 参数 refs 为调用方已复制的公开证据。
// 返回值 带同一原件坐标的证据。无可靠文本锚点时仍可按页打开。
func (index pdfEvidenceIndex) anchor(refs []Evidence) []Evidence {
	for i, ref := range refs {
		lines := index[ref.materialKey()][ref.Location]
		if len(lines) == 0 || ref.Kind != "" || ref.PDFAnchor.Page > 0 {
			continue
		}
		quote := normalizedEvidenceText(ref.Quote)
		if quote == "" {
			continue
		}
		count := 0
		var anchor PDFEvidenceAnchor
		for _, line := range lines {
			if strings.Contains(normalizedEvidenceText(line.Text), quote) {
				anchor = line.PDFAnchor
				count++
			}
		}
		if count == 1 && anchor.Page > 0 {
			refs[i].PDFAnchor = anchor
		}
	}
	return refs
}

// AttachWordEvidenceAnchors 用途 为规则、问题及子项补充可复现的 Word 与 PDF 定位。
// 参数 docs、checks、coverage、issues 为实际原件与本批公开结果。
// 返回值 无。模型请求、续审检查点和人工使用的问题身份不依赖展示坐标。
func AttachWordEvidenceAnchors(docs []Document, checks []Result, coverage *Coverage, issues []Issue) {
	word, pdf := newWordEvidenceIndex(docs), newPDFEvidenceIndex(docs)
	roles := newEvidenceMaterialKinds(docs)
	anchor := func(refs []Evidence) []Evidence { return roles.markBilateral(pdf.anchor(word.anchor(refs))) }
	AttachIssueReviewLocations(docs, issues, nil)
	for i := range checks {
		check := &checks[i]
		check.Evidence = anchor(check.Evidence)
		for j := range check.TopologyComparisons {
			comparison := &check.TopologyComparisons[j]
			comparison.Evidence = anchor(comparison.Evidence)
		}
		if check.Industry != nil && check.Industry.Evidence != nil {
			industry := *check.Industry
			ref := anchor([]Evidence{*industry.Evidence})[0]
			industry.Evidence = &ref
			check.Industry = &industry
		}
	}
	for i := range issues {
		issues[i].Evidence = anchor(issues[i].Evidence)
		issue := &issues[i]
		for j := range issue.ReviewLocations {
			ref := &issue.ReviewLocations[j].Evidence
			*ref = anchor([]Evidence{*ref})[0]
		}
	}
	if coverage != nil {
		for i := range coverage.Subchecks {
			check := &coverage.Subchecks[i]
			check.Title = maskPersonalData(check.Title)
			check.Message = maskPersonalData(check.Message)
			check.Evidence = anchor(check.Evidence)
			for j := range check.Evidence {
				check.Evidence[j] = redactEvidence(check.Evidence[j])
			}
		}
	}
}
