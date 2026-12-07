package filingaudit

import (
	"slices"
	"strings"

	"golang.org/x/text/width"
)

// fullReportTopologyCountEvidence 用途 为数量待核补找报告原文中的同分区、同口径实填值。
// 参数 finding、docs、cache 为候选事项、同批材料及本次发布复用的正文索引。
// 返回值 一对当前唯一拓扑和可定位正文。跨材料、多图或存在范围歧义时返回空。
func fullReportTopologyCountEvidence(finding reviewFinding, docs []Document,
	cache map[materialKey][]topologyAssetParagraph,
) []Evidence {
	if finding.Source == "human" || topologyCountHasIndependentPosition(finding.Text) {
		return nil
	}
	for _, doc := range docs {
		if doc.Kind != report || doc.AttachmentID == "" {
			continue
		}
		image := reportCountObservation(doc, finding.Evidence)
		if image.Location == "" || slices.ContainsFunc(finding.Evidence, func(ref Evidence) bool {
			return ref.materialKey() != doc.materialKey() || isTopologyOCRHint(ref) ||
				topologyImageObservation(ref) && typedIssueAnchor(ref) != typedIssueAnchor(image)
		}) {
			continue
		}
		actual, ok := topologyAmountFromQuote(image.Quote, finding.Subject)
		if !ok || actual.zone == "" || actual.unit == "" {
			return nil
		}
		paragraphs, indexed := cache[doc.materialKey()]
		if !indexed {
			paragraphs = topologyAssetParagraphs(doc)
			cache[doc.materialKey()] = paragraphs
		}
		if written := topologyWrittenCountEvidence(doc, paragraphs, finding.Subject, actual); written.Location != "" {
			return []Evidence{image, written}
		}
		return nil
	}
	return nil
}

// topologyWrittenCountEvidence 用途 从完整 R02 选出与同一设备及分区对应的唯一数量。
// 参数 doc、paragraphs、subject 为报告及正文索引、设备名称，image 为明确图示的范围及口径。
// 返回值 可定位的原文。同区值冲突、未说明分区或计量单位不一致时返回空。
func topologyWrittenCountEvidence(doc Document, paragraphs []topologyAssetParagraph, subject string,
	image topologyAssetAmount,
) Evidence {
	var chosen topologyAssetAmount
	var ref Evidence
	hasAmount := false
	for _, paragraph := range paragraphs {
		if topologyCountNonExact.MatchString(width.Narrow.String(paragraph.text)) {
			continue
		}
		for _, clause := range topologyQuantityClauses(paragraph.text) {
			amount, ok := topologyAmountFromQuote(clause, subject)
			if !ok || amount.qualifier != image.qualifier || amount.zone != "" && amount.zone != image.zone {
				continue
			}
			if amount.zone == "" || amount.unit != image.unit || hasAmount && chosen != amount {
				return Evidence{}
			}
			chosen, hasAmount = amount, true
			if ref.Location == "" {
				if quote := topologyWrittenCountQuote(paragraph.text, clause, subject, amount); quote != "" {
					ref = doc.evidenceAt(paragraph.location, quote)
				}
			}
		}
	}
	return ref
}

// topologyWrittenCountQuote 用途 为长段中的明确实配数量选取仍可校验的原文短引文。
// 参数 text、clause 为脱敏整段和实际数量所在的分句，subject、amount 为设备及已读取的实配数量。
// 返回值 保留设备、分区与数量的连续原文，不能定位这些字面证据时为空。
func topologyWrittenCountQuote(text, clause, subject string, amount topologyAssetAmount) string {
	short := findingText(text, 360)
	if current, ok := topologyAmountFromQuote(short, subject); ok && current == amount {
		return short
	}
	quote := findingText(strings.TrimSpace(clause), 360)
	if current, ok := topologyAmountFromQuote(quote, subject); ok && current == amount {
		return quote
	}
	return ""
}
