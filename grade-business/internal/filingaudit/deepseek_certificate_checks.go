package filingaudit

import (
	"slices"
	"strings"
)

// scopedFilingFinding 用途 分派可以由实际备案字段校正的发现。
// 参数 rule、finding、index 为规则、单条发现及本轮证据。
// 返回值 校正后的发现及是否已经核对。
func scopedFilingFinding(rule string, finding reviewFinding, index map[string]preparedSource) (reviewFinding, bool) {
	switch rule {
	case "filing_certificate":
		return verifyFilingCertificateFact(finding, index)
	case "business_description":
		return verifyServiceAudienceFact(finding, index)
	default:
		return verifyFilingFact(rule, finding, index)
	}
}

// verifyFilingCertificateFact 用途 分别核对采用标记、附图事实和可读证明内容。
// 参数 finding 为模型发现，index 为此次审核的可用证据。
// 返回值 已按原件限定的结论及是否找到原件依据。
func verifyFilingCertificateFact(finding reviewFinding, index map[string]preparedSource) (reviewFinding, bool) {
	technology, field, ok := strings.Cut(finding.Field, "_")
	if !ok || technology != "cloud" && technology != "bigdata" {
		return finding, false
	}
	switch field {
	case "adoption":
		refs, choice := filingTechnologyChoice(index, technology, finding.Evidence)
		if choice != "" {
			return checkedCertificateFact(finding, refs), true
		}
	case "certificate_presence", "certificate_content":
		refs := filingCertificateImages(index, technology, finding.Evidence)
		if len(refs) == 0 {
			return finding, false
		}
		if field == "certificate_presence" {
			return checkedCertificateFact(finding, refs), true
		}
		if !hasReadableCertificate(index, technology, finding.Evidence) {
			finding.Kind = "pending"
			finding.Source, finding.Evidence = "local_rules", refs
			finding.Text = refs[0].Quote + "图片内容及平台归属待核实。"
			return finding, true
		}
	}
	return finding, false
}

// checkedCertificateFact 用途 将已经核实的表四事实写回发现。
// 参数 finding 为模型发现，refs 为能够支持该字段的原件。
// 返回值 有原件定位的已核对事实。
func checkedCertificateFact(finding reviewFinding, refs []Evidence) reviewFinding {
	finding.Kind, finding.Source = "checked", "local_rules"
	finding.Text, finding.Evidence = refs[0].Quote, refs
	return finding
}

// uniqueCertificateDocument 用途 为一条证明结论锁定实际核查的备案表。
// 参数 index 为本轮来源，refs 为该条发现的已验引文。
// 返回值 唯一备案表身份，以及是否可以完成归属。
func uniqueCertificateDocument(index map[string]preparedSource, refs []Evidence) (Evidence, bool) {
	var forms, cited []Evidence
	for _, item := range index {
		if item.Prompt.Category != form || slices.ContainsFunc(forms, func(ref Evidence) bool {
			return sameFilingEvidenceDocument(ref, item.Ref)
		}) {
			continue
		}
		forms = append(forms, item.Ref)
		if slices.ContainsFunc(refs, func(ref Evidence) bool { return sameFilingEvidenceDocument(ref, item.Ref) }) {
			cited = append(cited, item.Ref)
		}
	}
	if len(cited) == 1 {
		return cited[0], true
	}
	if len(cited) == 0 && len(forms) == 1 {
		return forms[0], true
	}
	return Evidence{}, false
}

// filingCertificateImages 用途 取得唯一证明栏中已经定位的内嵌图片。
// 参数 index、technology、evidence 为出处、云或大数据类别及该发现的引用。
// 返回值 同一备案表同一栏的图片存在依据，不能确定归属时为空。
func filingCertificateImages(index map[string]preparedSource, technology string, evidence []Evidence) []Evidence {
	formRef, ok := uniqueCertificateDocument(index, evidence)
	if !ok {
		return nil
	}
	var refs, cited []Evidence
	var slot string
	ambiguous := false
	for _, source := range index {
		ref := source.Ref
		if ref.Kind != certificateImageKind+technology || !sameFilingEvidenceDocument(ref, formRef) ||
			slices.Contains(refs, ref) {
			continue
		}
		refs = append(refs, ref)
		if slices.ContainsFunc(evidence, func(item Evidence) bool {
			return sameFilingEvidenceDocument(item, ref) && item.Location == ref.Location && item.Kind == ref.Kind
		}) {
			cited = append(cited, ref)
		}
		ambiguous = ambiguous || len(refs) > 1 && (slot == "" || slot != source.CertificateSlot)
		slot = source.CertificateSlot
	}
	if ambiguous {
		return cited
	}
	slices.SortFunc(refs, func(a, b Evidence) int { return strings.Compare(a.Location, b.Location) })
	return refs
}

// filingTechnologyChoice 用途 读取所核对备案表中采用栏实际勾选。
// 参数 index、technology、refs 为原件索引、技术类别和模型已核验引用。
// 返回值 选项原文和 yes、no 或不确定时的空值。
func filingTechnologyChoice(index map[string]preparedSource, technology string, refs []Evidence) ([]Evidence, string) {
	identity, ok := uniqueCertificateDocument(index, refs)
	if !ok {
		return nil, ""
	}
	for _, source := range index {
		if !sameFilingEvidenceDocument(identity, source.Ref) || len(source.OriginalText) == 0 {
			continue
		}
		doc := Document{Kind: form, AttachmentID: identity.AttachmentID,
			FileName: identity.FileName, Lines: source.OriginalText}
		choices, evidence := valuesFor(collect([]Document{doc})[form][technology], technologyChoice)
		if len(choices) == 1 && len(evidence) != 0 {
			return evidence, choices[0]
		}
	}
	return nil, ""
}

// hasReadableCertificate 用途 区分实际证明观察、可信对应的独立证明及仅有的附图位置。
// 参数 index、technology、refs 为本轮出处、证明类别与该事项引用。
// 返回值 确实引用对应技术下可以核对内容的原件时为真。
func hasReadableCertificate(index map[string]preparedSource, technology string, refs []Evidence) bool {
	for _, source := range index {
		if !slices.ContainsFunc(refs, func(ref Evidence) bool {
			return sameFilingEvidenceDocument(ref, source.Ref) && ref.Location == source.Ref.Location &&
				(ref.Kind == "image" || ref.Kind == "") && ref.Quote != "" &&
				strings.Contains(source.Prompt.Text, ref.Quote)
		}) {
			continue
		}
		if source.Ref.Kind == "image" && source.Prompt.CertificateTechnology == technology ||
			source.Prompt.Category == "filing_certificate" && standaloneCertificateTechnology(source.Ref.FileName+" "+source.Prompt.Text) == technology {
			return true
		}
	}
	return false
}

// standaloneCertificateTechnology 用途 从原件名称或可读内容识别独立证明的技术类别。
// 参数 text 为实际来源名称和原文。
// 返回值 无歧义的技术类别，无法识别时为空。
func standaloneCertificateTechnology(text string) string {
	cloud := containsOne(text, []string{"云平台", "云计算", "云服务"})
	bigdata := strings.Contains(text, "大数据")
	if cloud && !bigdata {
		return "cloud"
	}
	if bigdata && !cloud {
		return "bigdata"
	}
	return ""
}

// guardFilingCertificateStatus 用途 避免用已附图片或错误的技术勾选得出整项通过。
// 参数 result 为模型结论和已验原件，index 为本轮可用事实。
// 返回值 带原件事实或待核实内容的核验结果。
func guardFilingCertificateStatus(result Result, index map[string]preparedSource) Result {
	if result.RuleID != "filing_certificate" {
		return result
	}
	switch result.Status {
	case "not_applicable":
		cloud, cloudChoice := filingTechnologyChoice(index, "cloud", result.Evidence)
		bigdata, bigdataChoice := filingTechnologyChoice(index, "bigdata", result.Evidence)
		if cloudChoice != "no" || bigdataChoice != "no" {
			result.Status = "manual"
			result.Message = "请按表四实选的云计算及大数据场景确认备案证明的适用条件。"
		}
		result.Evidence = mergeProvenIssues(result, Result{Evidence: slices.Concat(cloud, bigdata)}).Evidence
	case "pass":
		for _, technology := range []string{"cloud", "bigdata"} {
			refs := filingCertificateImages(index, technology, result.Evidence)
			_, choice := filingTechnologyChoice(index, technology, result.Evidence)
			if choice != "no" && len(refs) != 0 && !hasReadableCertificate(index, technology, result.Evidence) {
				result.Status = "manual"
				result.Message = refs[0].Quote + "图片内容及平台归属待核实。"
				result.Evidence = mergeProvenIssues(result, Result{Evidence: refs}).Evidence
			}
		}
	}
	return result
}

// legacyCertificateAbsenceTechnology 用途 识别明确指向证明提供情况的旧式缺件说明。
// 参数 text 为模型输出的一条原始审核意见。
// 返回值 可以核对的云或大数据类别，内容审核或归属不明时为空。
func legacyCertificateAbsenceTechnology(text string) string {
	if !strings.Contains(text, "备案证明") ||
		!containsOne(text, []string{"附件名称", "附件名", "未提供", "未见", "缺少", "未附"}) ||
		containsOne(text, []string{"内容", "清晰", "无法辨认", "归属不明", "真伪"}) {
		return ""
	}
	return standaloneCertificateTechnology(text)
}
