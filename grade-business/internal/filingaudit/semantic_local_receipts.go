package filingaudit

import (
	"regexp"
	"slices"
	"strings"
)

var cloudReportName = regexp.MustCompile(`云平台名称\s*(?:为)?[：:]?\s*([^，,；;。]+)`)
var cloudReportGrade = regexp.MustCompile(`云平台(?:的)?(?:安全)?保护等级\s*(?:为)?[：:]?\s*(第[一二三四五1-5]级)`)

// localSemanticReceipt 用途 为已能定位的报告客观字段生成可直接发布的检查点回执。
// 参数 spec、object 为当前审核职责及已确定范围的对象。
// 返回值 原件证明充分的原子结果。角色、章节或者实际值不充分时继续原处理。
func localSemanticReceipt(spec checkpointRegistration, object semanticObject) (semanticReceipt, bool) {
	var docs []Document
	for _, doc := range object.documents {
		if doc.Kind == report {
			docs = append(docs, doc)
		}
	}
	if object.unresolved || len(docs) != 1 {
		return semanticReceipt{}, false
	}
	doc := docs[0]
	var refs []Evidence
	var message string
	switch spec.CheckpointID {
	case "report_system_name":
		refs = reportNameLocalEvidence(doc)
		message = "已核对定级对象构成章节名称与定级结论所载对象"
	case "report_duty_consistency":
		refs = reportDutyAgreement(doc)
		message = "定级报告 R01 的定级责任单位与 R05 承担网络安全保护义务的单位一致"
	case "business_report_grade":
		refs = reportBusinessGradeLocalEvidence(doc)
		message = "已核对定级报告的实填业务信息安全保护等级"
	case "report_classification_date":
		candidates := coreClassificationDates(doc)
		message = "已核对报告实填定级日期"
		if len(candidates) == 0 {
			candidates = semanticReportSignatureDates(doc)
			message = "已核对报告末尾的实际落款日期"
		}
		if date, ref := uniqueSemanticCoreValue(doc, candidates, dateValue); date != "" {
			refs = []Evidence{ref}
		}
	case "report_commission_date":
		if len(object.documents) != 2 || object.documents[0].Kind != form {
			return semanticReceipt{}, false
		}
		name, _ := uniqueSemanticCoreValue(object.documents[0], coreObjectNames(object.documents[0]), comparable)
		if found, ok := matchingPlannedCommission(object.documents[0], doc, name); ok {
			refs, message = found.finding.Evidence, found.statement
		}
	default:
		return semanticReceipt{}, false
	}
	if len(refs) == 0 {
		return semanticReceipt{}, false
	}
	return semanticReceipt{spec: spec, result: Result{RuleID: spec.RuleID, Status: "pass", Message: message,
		Evidence: refs, CheckKeys: []string{spec.CheckpointID}, structuredOnly: true}}, true
}

// reportNameLocalEvidence 用途 以报告定级结论的唯一对象名核实 R02 使用的同一对象名称。
// 参数 doc 为已按对象拆分的定级报告。
// 返回值 R02 名称所在原文和定级结论出处，不能同时确认时为空。
func reportNameLocalEvidence(doc Document) []Evidence {
	names := reportConclusionNames(doc)
	name, conclusion := uniqueSemanticCoreValue(doc, names, comparable)
	if name == "" {
		return nil
	}
	sections := semanticSectionCodes(doc)
	for i, line := range actualProtectionLines(doc.Lines) {
		if sections[i] != "R02" {
			continue
		}
		head, _, _ := strings.Cut(line.Text, "，")
		if comparable(head) != name && !strings.HasPrefix(comparable(head), name+"部署在") {
			key, raw, _ := labeledCitation(head)
			if !slices.Contains(labels["system"], key) || comparable(raw) != name {
				continue
			}
		}
		if ref, ok := semanticOriginalAnchor(doc, doc.evidenceAt(line.Location, evidenceQuote(head))); ok {
			return []Evidence{ref, conclusion}
		}
	}
	return nil
}

// reportBusinessGradeLocalEvidence 用途 选出 R09 正文中的实际业务信息等级。
// 参数 doc 为当前定级报告。
// 返回值 与 R09 原文坐标相符且全报告同口径无歧义的证据。
func reportBusinessGradeLocalEvidence(doc Document) []Evidence {
	items := readReportProtection(doc).grades["business_level"]
	values, refs := valuesFor(items, levelValue)
	if len(values) != 1 {
		return nil
	}
	sections := semanticSectionCodes(doc)
	for _, ref := range refs {
		i := slices.IndexFunc(doc.Lines, func(line Line) bool { return line.Location == ref.Location })
		if i < 0 || sections[i] != "R09" {
			continue
		}
		if anchored, ok := semanticOriginalAnchor(doc, ref); ok {
			return []Evidence{anchored}
		}
	}
	return nil
}

// reportCloudPlatformReceipt 用途 登记 R02 云平台名称、等级和编号的正文读取回执。
// 参数 doc 为当前定级对象的报告原件。
// 返回值 有唯一完整实填且编号脱敏的子项，证明附件内容由专属检查点另行核验。
func reportCloudPlatformReceipt(doc Document) (AuditSubcheck, bool) {
	sections := semanticSectionCodes(doc)
	var evidence Evidence
	var facts [3]string
	for i, line := range actualProtectionLines(doc.Lines) {
		if sections[i] != "R02" {
			continue
		}
		name := cloudReportName.FindStringSubmatch(line.Text)
		grade := cloudReportGrade.FindStringSubmatch(line.Text)
		numbers := platformNumbersInText(line.Text)
		if len(name) != 2 || len(grade) != 2 || len(numbers) != 1 || !filled(name[1]) {
			continue
		}
		next := [3]string{comparable(name[1]), levelValue(grade[1]), numbers[0]}
		if facts != [3]string{} && facts != next {
			return AuditSubcheck{}, false
		}
		raw := doc.evidenceAt(line.Location, evidenceQuote(maskKnownPlatformNumbers(maskPersonalData(line.Text), numbers)))
		if raw.Location == "" || originalWordAnchor(line).Paragraph == 0 && line.PDFAnchor.Page == 0 {
			continue
		}
		raw.WordAnchor, raw.PDFAnchor = originalWordAnchor(line), line.PDFAnchor
		evidence, facts = raw, next
	}
	if evidence.Quote == "" {
		return AuditSubcheck{}, false
	}
	item := AuditSubcheck{RuleID: "assets", Key: "report_cloud_platform_details", Title: "R02-08 云平台名称、等级及备案编号",
		Status: "checked", Message: "已核对报告正文所载平台名称、保护等级及备案编号", Evidence: []Evidence{evidence}}
	setFieldOccurrence(&item, doc, "")
	return item, true
}

// semanticCertificateSourceReady 用途 区分云或大数据证明图像正文与平台描述。
// 参数 job、spec 为当前包与实际证书内容检查。
// 返回值 有本轮获准、已观察的同技术证明内容时为真。
func semanticCertificateSourceReady(job semanticJob, spec checkpointRegistration) bool {
	technology, _, _ := strings.Cut(spec.CheckpointID, "_")
	return slices.ContainsFunc(job.sources, func(src preparedSource) bool {
		return src.Ref.Kind == "image" && src.VisualStatus == topologyObserved &&
			src.Prompt.CertificateTechnology == technology && src.Prompt.Text != ""
	})
}
