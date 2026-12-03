package filingaudit

import (
	"strconv"
	"strings"
)

type filingSourceReference struct {
	rule string
	ref  Evidence
}

// filingSourceReferences 用途 预留备案表、报告实填字段与证明栏结构证据的请求空间。
// 参数 doc 为本次审核的实际原件及本地解析字段。
// 返回值 各规则范围内有实际位置的证据，文件名及正文不额外扩展。
func filingSourceReferences(doc Document) []filingSourceReference {
	var refs []filingSourceReference
	if doc.Kind == form {
		fields := collect([]Document{doc})[form]
		for _, field := range []struct{ key, rule string }{
			{"object", filingObjectField}, {filingCurrentCount, filingObjectField}, {filingTotalCount, filingObjectField},
			{"unit", UnitInformationRuleID}, {"credit", UnitInformationRuleID},
			{"district_code", UnitInformationRuleID}, {"relation", UnitInformationRuleID},
			{"classification_date", "classification_date"}, {"form_filled_date", "classification_date"},
			{"cloud", "filing_certificate"}, {"bigdata", "filing_certificate"},
		} {
			_, evidence := valuesFor(fields[field.key], strings.TrimSpace)
			refs = appendFilingReferences(refs, field.rule, evidence)
		}
		names, _ := filingTableTwoNames(doc)
		_, evidence := valuesFor(names, strings.TrimSpace)
		refs = appendFilingReferences(refs, SystemInformationRuleID, evidence)
		var serialRefs []Evidence
		for _, row := range filingNumberRows(doc) {
			serialRefs = append(serialRefs, filingNumberEvidence(doc, row[1:])...)
		}
		refs = appendFilingReferences(refs, filingObjectField, serialRefs)
		for _, field := range []string{filingServiceScopeField, filingServiceAudienceField} {
			presence := filingServicePresenceOutcome(doc, nil, field)
			refs = appendFilingReferences(refs, "business_description", presence.Evidence)
		}
		details := filingDetailFacts(doc)
		for _, spec := range filingDetailLabels {
			rule := "business_description"
			if spec.table == 6 {
				rule = "carried_data"
			}
			_, evidence := valuesFor(details[spec.field], strings.TrimSpace)
			refs = appendFilingReferences(refs, rule, evidence)
		}
		refs = appendFilingReferences(refs, "filing_certificate", certificateImageEvidence(doc, ""))
	}
	if doc.Kind == form || doc.Kind == report {
		for _, ref := range certificateContextEvidence(doc) {
			refs = append(refs, filingSourceReference{"filing_certificate", ref})
		}
	}
	if doc.Kind == report {
		_, evidence := valuesFor(reportConclusionNames(doc), strings.TrimSpace)
		refs = appendFilingReferences(refs, SystemInformationRuleID, evidence)
	}
	if doc.Kind == form || doc.Kind == report {
		refs = appendFilingReferences(refs, "responsible_person", responsibilityContactEvidence(doc))
	}
	return refs
}

// appendFilingReferences 用途 有界保留每字段的有效原件位置。
// 参数 refs 为已有字段，rule 与 evidence 为当前规则及原文。
// 返回值 增补相应字段后的出处列表。
func appendFilingReferences(refs []filingSourceReference, rule string, evidence []Evidence) []filingSourceReference {
	for _, ref := range evidence[:min(len(evidence), 4)] {
		if ref.Quote != "" {
			refs = append(refs, filingSourceReference{rule: rule, ref: ref})
		}
	}
	return refs
}

// filingReferenceSource 用途 将定位明确的实填值或附图存在事实加入可引用来源。
// 参数 doc 为来源附件，reference 为已核实原文或同栏结构事实。
// 返回值 仅含脱敏文字的模型出处和本地核验数据。
func filingReferenceSource(doc Document, reference filingSourceReference) preparedSource {
	ref := reference.ref
	source := aiSource(0, doc, ref.Location)
	source.Prompt.Text, source.Prompt.RuleID = maskPersonalData(ref.Quote), reference.rule
	source.Ref = ref
	if reference.rule == SystemInformationRuleID || reference.rule == UnitInformationRuleID || reference.rule == filingObjectField {
		for _, line := range doc.Lines {
			if line.Location == ref.Location {
				source.Prompt.Structure = line.Structure
				break
			}
		}
	}
	if technology, found := strings.CutPrefix(ref.Kind, certificateImageKind); found {
		source.Prompt.CertificateTechnology = technology
		source.Prompt.Kind = ref.Kind
		source.CertificateSlot = certificateSlotLocation(doc, ref.Location, technology)
	}
	return source
}

// appendFilingSources 用途 为对照及终审保留单件模型可能未引用的实填证据。
// 参数 files、sources、index 为本次核验的原件、已有来源和引用编号。
// 返回值 含附图存在事实且不包含图片字节的来源表。
func appendFilingSources(files []reviewedDocument, sources []preparedSource, index map[Evidence]string) []preparedSource {
	for _, file := range files {
		for _, ref := range filingSourceReferences(file.doc) {
			entry := filingReferenceSource(file.doc, ref)
			// 报告 R10 同一原文在业务和证明审核中各有独立的规则归属。
			proofContext := file.doc.Kind == report && ref.rule == "filing_certificate"
			if _, exists := index[entry.Ref]; exists && !proofContext || len(sources) >= 200 {
				continue
			}
			entry.Prompt.ID = "S" + strconv.Itoa(len(sources)+1)
			sources = append(sources, entry)
			if !proofContext {
				index[entry.Ref] = entry.Prompt.ID
			}
		}
	}
	return sources
}
