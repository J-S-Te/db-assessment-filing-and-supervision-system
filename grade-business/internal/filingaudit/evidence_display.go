package filingaudit

import (
	"regexp"
	"strings"
)

var evidenceSnippetDate = regexp.MustCompile(
	`[0-9０-９]{4}\s*(?:年|[-./])\s*[0-9０-９]{1,2}\s*(?:月|[-./])\s*[0-9０-９]{1,2}\s*日?`)

// wordHighlightSnippet 用途 从已引用的 Word 原文中压缩出要标黄的实填短句。
// 参数 ref 为公开证据，source 为同一段落或单元格的原始文字。
// 返回值 最多 25 字的连续引文，找不到对应原文时为空。
func wordHighlightSnippet(ref Evidence, source []string) string {
	if ref.Kind != "" && ref.Kind != "text" || !ref.HasDirectQuote() {
		return ""
	}
	quote := strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(maskPersonalData(ref.Quote)), "…"))
	normalized := normalizedEvidenceText(quote)
	if normalized == "" || !containsEvidenceText(normalized, source) {
		return ""
	}
	if _, value, found := strings.Cut(quote, "："); found {
		quote = strings.TrimSpace(value)
	} else if _, value, found := strings.Cut(quote, ":"); found {
		quote = strings.TrimSpace(value)
	}
	if date := evidenceSnippetDate.FindString(quote); date != "" {
		return strings.TrimSpace(date)
	}
	runes := []rune(quote)
	if len(runes) <= 25 {
		return quote
	}
	return strings.TrimSpace(string(runes[:25]))
}

type evidenceMaterialKinds map[materialKey]string

// newEvidenceMaterialKinds 用途 从本次材料快照建立可核实的备案表及定级报告身份。
// 参数 docs 为本次已解析材料。
// 返回值 可按已脱敏的公开引用查找的材料类型。
func newEvidenceMaterialKinds(docs []Document) evidenceMaterialKinds {
	kinds := make(evidenceMaterialKinds, len(docs))
	for _, doc := range docs {
		key := redactEvidence(doc.evidenceAt("", "")).materialKey()
		if _, ambiguous := kinds[key]; ambiguous {
			kinds[key] = ""
			continue
		}
		kinds[key] = doc.Kind
	}
	return kinds
}

// markBilateral 用途 为同一条双边结论标记备案表依据与定级报告对照依据。
// 参数 refs 为调用方拥有的结论证据。
// 返回值 同一证据切片，单边引用保留原有角色。
func (kinds evidenceMaterialKinds) markBilateral(refs []Evidence) []Evidence {
	var source, target bool
	for _, ref := range refs {
		switch kinds[redactEvidence(ref).materialKey()] {
		case form:
			source = true
		case report:
			target = true
		}
	}
	if !source || !target {
		return refs
	}
	for i, ref := range refs {
		switch kinds[redactEvidence(ref).materialKey()] {
		case form:
			refs[i].AnchorRole = "source"
		case report:
			refs[i].AnchorRole = "target"
		}
	}
	return refs
}

// qualityWrongHighlight 用途 将质量回执的错字限制在已核对的引文内。
// 参数 quote、wrong 为已经过原件回查的引文和模型指出的错误写法。
// 返回值 可在原引文中标黄的实际错字，超长或无法回查时为空。
func qualityWrongHighlight(quote, wrong string) string {
	wrong = maskPersonalData(wrong)
	normalized := normalizedEvidenceText(wrong)
	if normalized == "" || len([]rune(wrong)) > 25 || !strings.Contains(normalizedEvidenceText(quote), normalized) {
		return ""
	}
	return wrong
}
