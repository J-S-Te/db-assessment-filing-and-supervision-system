package filingaudit

import (
	"fmt"
	"slices"
)

const finalProtectionComparisonField = "form_report_final_level"

// plannedCrossMaterialChecks 用途 按实际对象归属前置日期、姓名、最终等级和矩阵实勾的核对。
// 参数 docs 为本轮已解析的原件，包含所有候选主件。
// 返回值 每个可定位对象独立登记的跨材料回执，配对不明时保留待核。
func plannedCrossMaterialChecks(docs []Document) []AuditSubcheck {
	forms, reports := splitFormReports(docs)
	if len(forms) == 0 {
		return crossDateSubchecks(Document{}, Document{}, false)
	}
	var checks []AuditSubcheck
	multiple := len(forms) > 1 || len(reports) > 1
	for _, formDoc := range forms {
		reportDoc := identityReportForForm(formDoc, forms, reports)
		if reportDoc.Kind == "" {
			reportDoc = semanticPairedReport(formDoc, forms, reports)
		}
		object := dateComparisonObject(formDoc, reportDoc)
		matrixApplicable := protectionMatrixAlignmentApplicable(formDoc, reportDoc)
		if object == "" ||
			!separateMaterialSources(formDoc.evidenceAt("", ""), reportDoc.evidenceAt("", "")) {
			reportDoc = Document{}
		}
		checks = append(checks, crossDateSubchecks(formDoc, reportDoc, multiple)...)
		if len(reports) != 0 && matrixApplicable {
			checks = append(checks, plannedProtectionMatrixPairs(formDoc, reportDoc, object)...)
		}
		if check, ok := plannedPersonnelContact(formDoc, reportDoc); ok {
			checks = append(checks, check)
		}
		if reportDoc.Kind == report {
			if check, ok := plannedFinalProtectionLevel(formDoc, reportDoc, object); ok {
				checks = append(checks, check)
			}
		}
	}
	if !multiple && !slices.ContainsFunc(checks, func(check AuditSubcheck) bool {
		return check.Key == finalProtectionComparisonField
	}) {
		if check, ok := legacyFinalProtectionReceipt(docs); ok {
			checks = append(checks, check)
		}
	}
	return checks
}

// plannedPersonnelContact 用途 核对明确角色的人名，配对不明时仅保留一侧证据。
// 参数 formDoc、reportDoc 为待核备案表与配对报告，verified 为已验证的报告主管人员姓名。
// 返回值 姓名差异、已核或有可定位证据的待核回执。备案表一侧可引用 06、08、10 多个候选栏目。
func plannedPersonnelContact(formDoc, reportDoc Document, verified ...value) (AuditSubcheck, bool) {
	var outcome evaluation
	evaluateResponsibilityContact(&outcome, []Document{formDoc, reportDoc}, verified...)
	if len(outcome.Evidence) == 0 {
		return AuditSubcheck{}, false
	}
	return plannedFieldSubcheck(formDoc, "responsible_person", personnelContactField,
		"表一 06、08、10 联系人与报告 R05 主管人员姓名", outcome), true
}

// crossDateSubchecks 用途 分别记录定级时间和投入运行日期的双边原件核对。
// 参数 formDoc、reportDoc 为本次配对原件，scoped 表示批内存在多个候选范围。
// 返回值 两个日期子项及可复查依据，仍待核时保留备案表实填日期。
func crossDateSubchecks(formDoc, reportDoc Document, scoped bool) []AuditSubcheck {
	var filingDates map[string][]value
	if formDoc.Kind == form && formDoc.AttachmentID != "" {
		filingDates = crossMaterialDateFields(formDoc)
	}
	var readings []crossDateResolution
	if formDoc.Kind == form && reportDoc.Kind == report {
		readings = localDateResolutions(formDoc, reportDoc)
	}
	checks := make([]AuditSubcheck, 0, len(comparedDateFields))
	for _, field := range comparedDateFields {
		key := crossDateFieldPrefix + field.id
		check := AuditSubcheck{RuleID: "classification_date", Key: key, Title: "表与报告的" + field.label,
			Status: "insufficient_evidence", Message: "缺少可确认属于同一对象、同一口径的双边实填日期"}
		if scoped {
			setFieldOccurrence(&check, formDoc, "")
		}
		var actual evaluation
		for _, date := range filingDates[field.id] {
			actual.addEvidence(date.source)
		}
		if len(actual.Evidence) != 0 {
			check.Evidence = actual.Evidence
			check.Message = "已定位备案表实填" + field.label + "，报告的同对象、同口径日期仍待核对。"
		}
		for _, entry := range readings {
			if entry.finding.Field == key {
				check.Status = subcheckFindingStatus(entry.finding.Kind)
				check.Message, check.Evidence, check.finding = entry.statement, entry.finding.Evidence, entry.finding
				break
			}
		}
		checks = append(checks, check)
	}
	return checks
}

// plannedFinalProtectionLevel 用途 比较同一对象上两份材料的唯一实填最终等级。
// 参数 formDoc、reportDoc 为独立的备案表与报告，object 为已经认定的共同对象。
// 返回值 双边原件支撑的结果及是否可以完成比较。
func plannedFinalProtectionLevel(formDoc, reportDoc Document, object string) (AuditSubcheck, bool) {
	left, formRef := uniqueProtectionGrade(reportedLevelFields(formDoc)["level"])
	right, reportRef := uniqueProtectionGrade(readReportProtection(reportDoc).grades["level"])
	return finalProtectionReceipt(formDoc, object, left, right, formRef, reportRef)
}

// finalProtectionReceipt 用途 统一发布已有原件确证的备案表与报告最终等级比较。
// 参数 formDoc、object 为备案表与已核对象，left、right 和两处 ref 为实填等级及其原文。
// 返回值 由双方当前实际值证明的核对结果，缺少对象或实填依据时返回假。
func finalProtectionReceipt(formDoc Document, object, left, right string, formRef, reportRef Evidence) (AuditSubcheck, bool) {
	if object == "" || left == "" || right == "" ||
		!locatedFilingCountEvidence(formRef) || !locatedFilingCountEvidence(reportRef) {
		return AuditSubcheck{}, false
	}
	outcome := evaluation{Evidence: []Evidence{formRef, reportRef}}
	if left == right {
		outcome.Notes = append(outcome.Notes, "备案表与定级报告的实填最终安全保护等级一致")
	} else {
		message := fmt.Sprintf("备案表最终安全保护等级为%s，定级报告实填最终安全保护等级为%s，两处不一致",
			protectionGradeLabel(left), protectionGradeLabel(right))
		outcome.Failed = append(outcome.Failed, message)
		outcome.findings = append(outcome.findings, reviewFinding{
			Kind: "cross_defect", Field: finalProtectionComparisonField, Code: "R14",
			Text: message, Evidence: outcome.Evidence, Source: "local_rules",
		})
	}
	check := plannedFieldSubcheck(formDoc, "protection_level", finalProtectionComparisonField,
		"备案表与定级报告最终安全保护等级", outcome)
	check.finding.Subject = object
	return check, true
}
