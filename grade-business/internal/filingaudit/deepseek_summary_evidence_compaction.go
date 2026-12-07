package filingaudit

import (
	"cmp"
	"slices"
	"strings"
)

// summaryExcerptLocation 标记可共用同一来源编号的原件位置和审查语义。
type summaryExcerptLocation struct {
	ref    Evidence
	prompt promptSource
}

// compactSummaryEvidence 用途 复用同一物理位置和同一审核语义下的完整文字来源。
// 参数 reviews、sources 为前序核验意见及本轮已脱敏的可引用原文。
// 返回值 共用来源编号的终审输入，保留原摘录和未改动的前序结果。
func compactSummaryEvidence(reviews []summaryFile, sources []preparedSource) ([]summaryFile, []preparedSource) {
	byLocation := make(map[summaryExcerptLocation][]preparedSource)
	for _, source := range sources {
		if !plainSummaryExcerpt(source) {
			continue
		}
		key := summaryExcerptLocation{source.Ref, source.Prompt}
		key.ref.Quote, key.prompt.ID, key.prompt.Text = "", "", ""
		byLocation[key] = append(byLocation[key], source)
	}
	aliases := make(map[string]aiCitation)
	for _, excerpts := range byLocation {
		indexSummaryExcerptAliases(aliases, excerpts)
	}
	if len(aliases) == 0 {
		return reviews, sources
	}
	reviews = remapSummaryCitations(reviews, aliases)
	sources = slices.DeleteFunc(slices.Clone(sources), func(source preparedSource) bool {
		_, replaced := aliases[source.Prompt.ID]
		return replaced
	})
	return reviews, sources
}

// plainSummaryExcerpt 用途 确认来源可按普通文本处理，保留矩阵和视觉证据独立契约。
// 参数 source 为带原件位置与模型可见内容的候选来源。
// 返回值 同时具备可定位原件和可引用原文的纯文字来源返回真。
func plainSummaryExcerpt(source preparedSource) bool {
	return source.Ref.AttachmentID != "" && source.Ref.FileName != "" && source.Ref.Location != "" &&
		source.Ref.Quote != "" && source.Ref.Kind == "" && source.Ref.VisualRegionID == "" &&
		source.Prompt.ID != "" && source.Prompt.Text != "" && source.Prompt.Kind == "" &&
		source.Prompt.Matrix == nil && source.Prompt.CertificateTechnology == "" &&
		source.VisualStatus == "" && source.CertificateSlot == "" && !source.ocrFallback
}

// indexSummaryExcerptAliases 用途 为同处短摘录选择同时涵盖两份原文的完整引用。
// 参数 aliases 为汇总中的引用替换表，excerpts 为同处同语义的候选摘录。
// 返回值 无。
func indexSummaryExcerptAliases(aliases map[string]aiCitation, excerpts []preparedSource) {
	if len(excerpts) < 2 {
		return
	}
	slices.SortStableFunc(excerpts, func(a, b preparedSource) int {
		if order := cmp.Compare(len(b.Prompt.Text), len(a.Prompt.Text)); order != 0 {
			return order
		}
		return cmp.Compare(len(b.Ref.Quote), len(a.Ref.Quote))
	})
	var retained []preparedSource
	for _, excerpt := range excerpts {
		at := slices.IndexFunc(retained, func(candidate preparedSource) bool {
			return strings.Contains(candidate.Prompt.Text, excerpt.Prompt.Text) &&
				strings.Contains(candidate.Ref.Quote, excerpt.Ref.Quote) &&
				len(candidate.OriginalText) >= len(excerpt.OriginalText)
		})
		if at < 0 {
			retained = append(retained, excerpt)
			continue
		}
		replacement := aiCitation{SourceID: retained[at].Prompt.ID}
		if excerpt.Prompt.Text != retained[at].Prompt.Text {
			replacement.Quote = excerpt.Prompt.Text
		}
		aliases[excerpt.Prompt.ID] = replacement
	}
}

// remapSummaryCitations 用途 将前序引文改用共用编号并保留已引用的具体片段。
// 参数 reviews、aliases 为只读前序结论和经同处原文验证的替换表。
// 返回值 使用共享来源的结论副本。
func remapSummaryCitations(reviews []summaryFile, aliases map[string]aiCitation) []summaryFile {
	result := slices.Clone(reviews)
	for i := range result {
		result[i].Checks = slices.Clone(result[i].Checks)
		for j := range result[i].Checks {
			item := &result[i].Checks[j]
			if len(item.Evidence) == 0 {
				continue
			}
			evidence := make([]aiCitation, 0, len(item.Evidence))
			for _, citation := range item.Evidence {
				if replacement, exists := aliases[citation.SourceID]; exists {
					if citation.Quote != "" {
						replacement.Quote = citation.Quote
					}
					citation = replacement
				}
				if !slices.Contains(evidence, citation) {
					evidence = append(evidence, citation)
				}
			}
			item.Evidence = evidence
		}
	}
	return result
}
