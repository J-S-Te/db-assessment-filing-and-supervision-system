package filingaudit

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
)

var originalWordParagraph = regexp.MustCompile(`^第\s*([1-9][0-9]*)\s*段$`)

type wordEvidenceIndex map[materialKey]map[string]WordEvidenceAnchor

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
		locations := make(map[string]WordEvidenceAnchor, len(doc.Lines))
		for _, line := range doc.Lines {
			if anchor := originalWordAnchor(line); anchor.Paragraph > 0 {
				locations[line.Location] = anchor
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
		if anchor := index[ref.materialKey()][location]; anchor.Paragraph != 0 {
			anchored[i].WordAnchor = anchor
		}
	}
	return anchored
}

// AttachWordEvidenceAnchors 用途 在终审发布边界为规则、问题及子项补充可复现的 Word 定位。
// 参数 docs、checks、coverage、issues 为实际原件与本批公开结果。
// 返回值 无。模型请求、续审检查点和人工使用的问题身份不依赖展示坐标。
func AttachWordEvidenceAnchors(docs []Document, checks []Result, coverage *Coverage, issues []Issue) {
	index := newWordEvidenceIndex(docs)
	AttachIssueReviewLocations(docs, issues, nil)
	for i := range checks {
		check := &checks[i]
		check.Evidence = index.anchor(check.Evidence)
		for j := range check.TopologyComparisons {
			comparison := &check.TopologyComparisons[j]
			comparison.Evidence = index.anchor(comparison.Evidence)
		}
		if check.Industry != nil && check.Industry.Evidence != nil {
			industry := *check.Industry
			ref := index.anchor([]Evidence{*industry.Evidence})[0]
			industry.Evidence = &ref
			check.Industry = &industry
		}
	}
	for i := range issues {
		issues[i].Evidence = index.anchor(issues[i].Evidence)
		issue := &issues[i]
		for j := range issue.ReviewLocations {
			ref := &issue.ReviewLocations[j].Evidence
			*ref = index.anchor([]Evidence{*ref})[0]
		}
	}
	if coverage != nil {
		for i := range coverage.Subchecks {
			check := &coverage.Subchecks[i]
			check.Title = maskPersonalData(check.Title)
			check.Message = maskPersonalData(check.Message)
			check.Evidence = index.anchor(check.Evidence)
			for j := range check.Evidence {
				check.Evidence[j] = redactEvidence(check.Evidence[j])
			}
		}
	}
}
