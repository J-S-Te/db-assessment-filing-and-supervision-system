package filingaudit

import (
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

const (
	missingReportDatesMessage       = "定级报告未载明定级日期与落款日期"
	missingClassificationDatePrefix = "定级报告载明落款日期 "
)

var reportPossibleDate = regexp.MustCompile(
	`(?:定级|签署|落款|签发|出具|编制|签章|盖章)(?:日期|时间|年月)?[^。；;\n]{0,10}[0-9]{4}`)
var reportStandaloneDate = regexp.MustCompile(`^[0-9]{4}[-./年][0-9]{1,2}[-./月][0-9]{1,2}日?$`)
var reportConstructionMention = regexp.MustCompile(
	`(?:建设|始建|建成|开工|立项)(?:时间|日期|年月)?[：: 于为]*[0-9０-９〇○零一二三四五六七八九]{4}|[0-9０-９〇○零一二三四五六七八九]{4}[^。；;，,\n]{0,80}(?:建设|建成|开工|立项)`)

// semanticFilingNumber 用途 将对象编号的格式核验归到备案表表二。
// 参数 doc 为当前备案表原件。
// 返回值 五位编号的本件回执，缺值或格式异常沿用现有裁决。
func semanticFilingNumber(doc Document) AuditSubcheck {
	out := evaluation{}
	evaluateFilingNumber(&out, doc)
	return plannedFieldSubcheck(doc, "object_number", "core_object_number", "表二 02 定级对象编号", out)
}

// semanticMissingReportDates 用途 对结论完整可读且未记载两类日期的报告给出一个缺项。
// 参数 doc 为已按对象划定的报告原件。
// 返回值 带 R14 结论出处的缺项，疑似日期或无法确认报告边界时不裁决。
func semanticMissingReportDates(doc Document) (AuditSubcheck, bool) {
	if !completeWordAuditReport(doc) || len(coreClassificationDates(doc)) != 0 {
		return AuditSubcheck{}, false
	}
	signatureDates := semanticReportSignatureDates(doc)
	for _, line := range doc.Lines {
		if slices.ContainsFunc(signatureDates, func(item value) bool {
			return item.source.Location == line.Location
		}) {
			continue
		}
		if reportPossibleDate.MatchString(line.Text) || reportStandaloneDate.MatchString(strings.TrimSpace(line.Text)) {
			return AuditSubcheck{}, false
		}
	}
	if date, ref := uniqueSemanticCoreValue(doc, signatureDates, dateValue); date != "" {
		return semanticReportMissing(doc, "classification_date", "core_classification_date", "定级报告日期", "R14",
			missingClassificationDatePrefix+date+"，未载明独立定级日期。", ref), true
	} else if len(signatureDates) != 0 {
		return AuditSubcheck{}, false
	}
	for i, section := range semanticSectionCodes(doc) {
		if section != "R14" || semanticReportHeading(doc.Lines[i].Text) != "R14" {
			continue
		}
		line := doc.Lines[i]
		if ref, ok := semanticOriginalAnchor(doc, doc.evidenceAt(line.Location, evidenceQuote(line.Text))); ok {
			return semanticReportMissing(doc, "classification_date", "core_classification_date", "定级报告日期", "R14",
				missingReportDatesMessage, ref), true
		}
	}
	return AuditSubcheck{}, false
}

// semanticConstructionMissing 用途 在完整 R01 只记载预计或实际上线时间时确认建设年月缺项。
// 参数 doc 为当前对象的完整报告。
// 返回值 上线原句和带证据的缺项回执，存疑时交原流程核查。
func semanticConstructionMissing(doc Document) (AuditSubcheck, bool) {
	if !completeWordAuditReport(doc) || !slices.Contains(semanticSectionCodes(doc), "R02") ||
		slices.ContainsFunc(doc.Lines, func(line Line) bool { return reportConstructionMention.MatchString(line.Text) }) {
		return AuditSubcheck{}, false
	}
	_, _, ref, ok := reportCommissionWindow(doc)
	timeKind := "预计上线时间"
	if !ok {
		_, ref, ok = reportRecordedCommissionMonth(doc)
		timeKind = "实际上线时间"
	}
	if !ok {
		return AuditSubcheck{}, false
	}
	return semanticReportMissing(doc, "responsible_entity", "report_construction_month", "报告建设年月", "R01-01",
		"定级报告 R01 仅写明"+timeKind+"，缺失系统建设年月，请补充。", ref), true
}

// completeWordAuditReport 用途 确认可以判断 Word 报告的正文缺项。
// 参数 doc 为一份范围已确认的报告。
// 返回值 在已读到报告结论之后仍有可定位的正文时为真。
func completeWordAuditReport(doc Document) bool {
	ext := strings.ToLower(filepath.Ext(doc.FileName))
	if doc.Kind != report || doc.UnreadableReason != "" || (ext != ".doc" && ext != ".docx") {
		return false
	}
	conclusion := false
	for _, line := range doc.Lines {
		if conclusion && filled(line.Text) && originalWordAnchor(line).Paragraph > 0 {
			return true
		}
		conclusion = semanticReportHeading(line.Text) == "R14"
	}
	return false
}

// semanticReportMissing 用途 以实际章节原件范围发布确定的模板缺项。
// 参数 doc、rule、key、title、code、message、ref 为报告、规则、子项、标题、章号、说明及锚点。
// 返回值 带原文和缺项发现的独立回执。
func semanticReportMissing(doc Document, rule, key, title, code, message string, ref Evidence) AuditSubcheck {
	out := evaluation{Failed: []string{message}, Evidence: []Evidence{ref}, findings: []reviewFinding{{
		Kind: "defect", FindingType: "missing", CheckKey: key, Field: key, Code: code,
		Text: message, Source: "local_rules", Evidence: []Evidence{ref},
	}}}
	return plannedFieldSubcheck(doc, rule, key, title, out)
}

// semanticPairReceipt 用途 用已复核的双方实填事实结清同一职责，不重复依赖模型。
// 参数 spec、object 为检查点和唯一配对的备案表、报告。
// 返回值 同对象双边回执，数据分级有确定冲突时附原文缺陷，其他证据不足项保留核验流程。
func semanticPairReceipt(spec checkpointRegistration, object semanticObject) (semanticReceipt, bool) {
	if object.unresolved || len(object.documents) != 2 {
		return semanticReceipt{}, false
	}
	left, right := object.documents[0], object.documents[1]
	var refs []Evidence
	message := ""
	switch spec.CheckpointID {
	case interconnectionConsistencyField:
		for _, entry := range PlanInterconnectionSubchecks(object.documents, nil) {
			if entry.Key == spec.CheckpointID && entry.Status == "checked" {
				refs, message = entry.Evidence, entry.Message
			}
		}
	case "filing_report_data_pair":
		if defects := carriedGradeCrossFindings(left, right); len(defects) != 0 {
			result := Result{RuleID: spec.RuleID, Status: "fail", CheckKeys: []string{spec.CheckpointID},
				CrossMaterial: true, findings: defects, structuredOnly: true}
			var lines []string
			for _, finding := range defects {
				lines = append(lines, finding.Text)
				result.Evidence = append(result.Evidence, finding.Evidence...)
			}
			result.Message = strings.Join(lines, "\n")
			return semanticReceipt{spec: spec, result: result}, true
		}
		refs = matchingCarriedDataDeclaration(left, right)
		message = "已核对表六与报告 R04 所载数据名称、一般数据级别和无对外交互的声明"
	case "form_report_technology_usage":
		refs = matchingTechnologyUse(left, right)
		message = "已比对表四实填采用的技术与定级报告 R02 的采用说明"
	default:
		return semanticReceipt{}, false
	}
	if len(refs) == 0 {
		return semanticReceipt{}, false
	}
	return semanticReceipt{spec: spec, result: Result{RuleID: spec.RuleID, Status: "pass", Message: message,
		CheckKeys: []string{spec.CheckpointID}, Evidence: refs, structuredOnly: true}}, true
}

// matchingTechnologyUse 用途 比对表四明确采用的每项技术，并排除已能定位的相反声明。
// 参数 filing、reportDoc 为同对象两份原件。
// 返回值 可用于说明实填技术采用一致的双边证据；采用状态不完整或相反时为空。
func matchingTechnologyUse(filing, reportDoc Document) []Evidence {
	groups := filingSubcheckTables(filing, 4)
	if len(groups) != 1 {
		return nil
	}
	plan := planFilingTechnologyBranches(filing, groups[0])
	var refs []Evidence
	for _, tech := range filingBranchTechnology {
		formChoice, first := "", Evidence{}
		key := filingBranchPrefix + tech.key + "_adoption"
		for _, item := range plan {
			if item.Key != key {
				continue
			}
			if item.Status != "checked" {
				return nil
			}
			for _, ref := range item.Evidence {
				if choice := branchMarkedTechnologyOption([]Evidence{ref}); len(choice) == 1 {
					formChoice, first = technologyChoice(choice[0]), ref
					break
				}
			}
		}
		reportChoice, second, ambiguous := semanticReportTechnology(reportDoc, tech.key)
		if ambiguous || reportChoice != "" && reportChoice != formChoice || formChoice == "yes" && reportChoice != "yes" {
			return nil
		}
		if formChoice == "yes" && reportChoice == "yes" && separateMaterialSources(first, second) {
			refs = append(refs, first, second)
		}
	}
	return refs
}

// semanticReportTechnology 用途 在 R02 正文确认一项技术是否实际采用。
// 参数 doc、tech 为报告与表四技术标识。
// 返回值 实际采用状态、原文和相反陈述是否同时存在。
func semanticReportTechnology(doc Document, tech string) (string, Evidence, bool) {
	choice, ref := "", Evidence{}
	for i, section := range semanticSectionCodes(doc) {
		if section != "R02" {
			continue
		}
		line := doc.Lines[i]
		for _, clause := range auditFactClauses(line.Text) {
			next := reportTechnologyChoice(clause, tech)
			if next == "" {
				continue
			}
			if choice != "" && choice != next {
				return "", Evidence{}, true
			}
			source := doc.evidenceAt(line.Location, evidenceQuote(maskPersonalData(clause)))
			if anchored, ok := semanticOriginalAnchor(doc, source); ok {
				choice, ref = next, anchored
			}
		}
	}
	return choice, ref, false
}
