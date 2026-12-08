package filingaudit

import (
	"fmt"
	"slices"
	"strings"
)

type semanticCoreField struct {
	key, rule, title string
	read             func(Document) []value
	normalize        func(string) string
}

var semanticSignatureDateLabels = map[string]string{
	"报告落款日期": "signature", "报告落款时间": "signature", "报告签署日期": "signature",
	"落款日期": "signature", "落款时间": "signature", "签署日期": "signature",
}

var semanticCoreFields = []semanticCoreField{
	{"core_object_name", SystemInformationRuleID, "定级对象名称", coreObjectNames, dateObjectName},
	{"core_object_number", "object_number", "表二 02 对象编号", coreObjectNumbers, objectNumberValue},
	{"core_classifying_unit", UnitInformationRuleID, "定级责任单位", unitComparisonReadings, unitComparisonNameKey},
	{"core_classification_date", "classification_date", "定级日期", coreClassificationDates, crossComparableDate},
	{"core_commission_date", "classification_date", "投入运行日期", coreCommissionDates, crossComparableDate},
	{"core_final_level", "protection_level", "最终保护等级", coreFinalLevels, levelValue},
}

// coreObjectNames 用途 读取备案表和报告签发范围内的当前对象名称。
// 参数 doc 为本轮原件。
// 返回值 实填名称和各自物理出处。
func coreObjectNames(doc Document) []value {
	if doc.Kind == form {
		if names, recognized := filingTableTwoNames(doc); recognized {
			return names
		}
	}
	if doc.Kind == report {
		if names := reportConclusionNames(doc); len(names) != 0 {
			return names
		}
	}
	return reportedLevelFields(doc)["system"]
}

// coreObjectNumbers 用途 读取当前定级对象的实填编号。
// 参数 doc 为本轮原件。
// 返回值 同一材料实际编号及原件位置。
func coreObjectNumbers(doc Document) []value { return reportedLevelFields(doc)["object"] }

// coreClassificationDates 用途 读取实际定级日期。
// 参数 doc 为本轮原件。
// 返回值 不含填表日和上线日期的定级日期。
func coreClassificationDates(doc Document) []value {
	return crossMaterialDateFields(doc)["classification_date"]
}

// coreCommissionDates 用途 读取实际投入运行日期。
// 参数 doc 为本轮原件。
// 返回值 不含建设时间的上线实际日期。
func coreCommissionDates(doc Document) []value {
	return crossMaterialDateFields(doc)["commission_date"]
}

// coreFinalLevels 用途 读取备案表填报和报告结论中的实际最终等级。
// 参数 doc 为本轮原件。
// 返回值 用于核对的最终等级及真实出处。
func coreFinalLevels(doc Document) []value {
	if doc.Kind == report {
		return readReportProtection(doc).grades["level"]
	}
	return reportedLevelFields(doc)["level"]
}

// semanticCoreMatrix 用途 为每个对象全量登记六字段、报告最终等级公式和落款时序。
// 参数 object 为本机划定的单件范围或已唯一配对的材料。
// 返回值 八个独立回执；原件、角色或坐标不足时仍保留待核。
func semanticCoreMatrix(object semanticObject) []AuditSubcheck {
	return semanticCoreMatrixWithDatePolicy(object, false)
}

// semanticCoreMatrixWithDatePolicy 用途 为同对象的材料生成字段矩阵和独立的落款时序。
// 参数 object 为原件范围，useSignature 表示报告无独立定级日期时允许采用实际落款。
// 返回值 逐项核验结果，保留双方实际原文与定位。
func semanticCoreMatrixWithDatePolicy(object semanticObject, useSignature bool) []AuditSubcheck {
	out := make([]AuditSubcheck, 0, len(semanticCoreFields)+2)
	scope := object.documents[0]
	for _, field := range semanticCoreFields {
		if field.key == "core_object_number" && scope.Kind != form {
			continue
		}
		item := AuditSubcheck{RuleID: field.rule, Key: field.key, Title: field.title,
			Status: "insufficient_evidence", Message: "待核实该字段的同对象双边原件及坐标"}
		setFieldOccurrence(&item, scope, "")
		if field.key == "core_object_number" && scope.Kind == form {
			item = semanticFilingNumber(scope)
		} else if !object.unresolved && len(object.documents) == 2 {
			compareCoreField(&item, field, object.documents[0], object.documents[1], useSignature)
		}
		out = append(out, item)
	}
	var reportDoc Document
	for _, doc := range object.documents {
		if doc.Kind == report {
			reportDoc = doc
			break
		}
	}
	formulaDoc := reportDoc
	if formulaDoc.Kind == "" {
		formulaDoc = scope
	}
	out = append(out, semanticGradeFormula(formulaDoc, object.unresolved || reportDoc.Kind == ""))
	return append(out, semanticSignatureOrder(scope, reportDoc, object.unresolved))
}

// compareCoreField 用途 只比较同一对象的双方唯一原件值及可跳转位置。
// 参数 item、field、formDoc、reportDoc 为回执、字段和两个原件，useSignature 控制报告日期回退。
// 返回值 无，缺一侧依据保持待核。
func compareCoreField(item *AuditSubcheck, field semanticCoreField, formDoc, reportDoc Document, useSignature bool) {
	reportValues := field.read(reportDoc)
	signedDate := field.key == "core_classification_date" && useSignature && len(reportValues) == 0
	if signedDate {
		reportValues = semanticReportSignatureDates(reportDoc)
		signedDate = len(reportValues) > 0
	}
	if field.key == "core_classification_date" && !signedDate {
		if check, missing := semanticMissingReportDates(reportDoc); missing {
			*item = check
			return
		}
	}
	left, leftRef := uniqueSemanticCoreValue(formDoc, field.read(formDoc), field.normalize)
	right, rightRef := uniqueSemanticCoreValue(reportDoc, reportValues, field.normalize)
	for _, ref := range []Evidence{leftRef, rightRef} {
		if ref.Quote != "" {
			item.Evidence = append(item.Evidence, ref)
		}
	}
	if field.key == "core_commission_date" && right == "" {
		name, _ := uniqueSemanticCoreValue(formDoc, coreObjectNames(formDoc), dateObjectName)
		if planned, ok := matchingCommissionWindow(formDoc, reportDoc, name); ok {
			item.Status, item.Message, item.Evidence = "checked", planned.statement, planned.finding.Evidence
			return
		}
	}
	if left == "" || right == "" || !separateMaterialSources(leftRef, rightRef) {
		switch {
		case left == "" && right != "":
			item.Message = "待核实备案表的实填" + field.title + "及原件坐标"
		case right == "" && left != "":
			item.Message = "待核实定级报告的实填" + field.title + "及原件坐标"
		default:
			item.Message = "待核实两份原件的实填" + field.title + "及坐标"
		}
		return
	}
	if field.rule == followupDateRuleID && !crossDatesComparable(left, right) {
		item.Message = "报告实填" + field.title + "仅精确到月，请核对具体日期"
		return
	}
	item.Status = "checked"
	item.Message = "已核对双方实填" + field.title + "及原件坐标"
	if signedDate {
		item.Message = "备案表定级日期与报告实际落款日期一致（" + left + "）"
	}
	if left != right {
		item.Status = "issue_found"
		item.Message = fmt.Sprintf("跨文件客观事实冲突，备案表实填%s为%s，定级报告实填为%s", field.title, left, right)
		if signedDate {
			item.Message = fmt.Sprintf("备案表定级日期为%s，定级报告落款日期为%s，请核对日期差异", left, right)
		}
		item.finding = reviewFinding{Kind: "cross_defect", Field: field.key, CheckKey: field.key, Text: item.Message,
			Source: "local_rules", Evidence: item.Evidence}
	}
}

// uniqueSemanticCoreValue 用途 选择没有不同候选值且能够定位的原件事实。
// 参数 doc、candidates、normalize 为当前物理材料、实填候选和字段标准化方法。
// 返回值 已核实的标准值及坐标，值歧义或坐标无法复核时留空。
func uniqueSemanticCoreValue(doc Document, candidates []value, normalize func(string) string) (string, Evidence) {
	values, refs := valuesFor(candidates, normalize)
	if len(values) != 1 {
		return "", Evidence{}
	}
	for _, ref := range refs {
		if ref, ok := semanticOriginalAnchor(doc, ref); ok {
			return values[0], ref
		}
	}
	return "", Evidence{}
}

// semanticOriginalAnchor 用途 用原件物理页框或 Word 段落及实际表格单元格核实出处。
// 参数 doc、ref 为同一原件的解析产物和候选引文。
// 返回值 带可复查坐标的原件引文；无法唯一定位时为假。
func semanticOriginalAnchor(doc Document, ref Evidence) (Evidence, bool) {
	if ref.materialKey() != doc.materialKey() || ref.Quote == "" {
		return ref, false
	}
	var anchored []Line
	for _, line := range doc.Lines {
		if line.Location == ref.Location && strings.Contains(maskPersonalData(line.Text), ref.Quote) {
			anchored = append(anchored, line)
		}
	}
	if len(anchored) != 1 {
		return ref, false
	}
	line := anchored[0]
	ref.PDFAnchor = line.PDFAnchor
	if ref.PDFAnchor.Page > 0 {
		return ref, true
	}
	ref.WordAnchor = originalWordAnchor(line)
	return ref, ref.WordAnchor.Paragraph > 0 &&
		(ref.WordAnchor.Table == 0 || ref.WordAnchor.Row > 0 && ref.WordAnchor.Column > 0)
}

// semanticGradeFormula 用途 用报告三个实际值独立复算最终等级公式。
// 参数 doc 为定级报告，unresolved 表示对象边界还不能证明。
// 返回值 逐档真值、原件锚点和可单独发布的缺陷或待核。
func semanticGradeFormula(doc Document, unresolved bool) AuditSubcheck {
	item := AuditSubcheck{RuleID: "protection_level", Key: "core_grade_formula", Title: "最终等级 G=max(S,A)",
		Status: "insufficient_evidence", Message: "待人工复核报告的业务信息、系统服务与最终实填等级"}
	setFieldOccurrence(&item, doc, "")
	if unresolved {
		return item
	}
	grades := readReportProtection(doc).grades
	var blocks [3]string
	for i, key := range []string{"business_level", "system_level", "level"} {
		value, ref := uniqueSemanticCoreValue(doc, grades[key], levelValue)
		if value != "" {
			blocks[i] = value
			item.Evidence = append(item.Evidence, ref)
		}
	}
	if len(item.Evidence) != len(blocks) {
		return item
	}
	item.Status, item.Message = "checked", "已复算最终等级等于业务信息和系统服务分项的较高值"
	if defect := finalGradeDefect(blocks[0], blocks[1], blocks[2]); defect != "" {
		item.Status, item.Message = "issue_found", defect
		item.finding = reviewFinding{Kind: "defect", Field: item.Key, Text: defect,
			Source: "local_rules", Evidence: item.Evidence}
	}
	return item
}

// semanticSignatureOrder 用途 核验同一对象的报告实际落款不得早于备案表实际定级日。
// 参数 filing、reportDoc、unresolved 为配对原件及对象归属是否仍不明确。
// 返回值 独立的落款时序回执，缺失截止范围或日期时交人工核对。
func semanticSignatureOrder(filing, reportDoc Document, unresolved bool) AuditSubcheck {
	item := AuditSubcheck{RuleID: "classification_date", Key: "core_signature_order", Title: "报告落款日期与定级日期时序",
		Status: "insufficient_evidence", Message: "待人工复核报告独立落款和备案表实填定级日期"}
	setFieldOccurrence(&item, filing, "")
	if unresolved || filing.Kind != form || reportDoc.Kind != report {
		return item
	}
	if check, missing := semanticMissingReportDates(reportDoc); missing && check.Message == missingReportDatesMessage {
		setFieldOccurrence(&item, reportDoc, "")
		item.Status = "not_applicable"
		return item
	}
	classified, formRef := uniqueSemanticCoreValue(filing, coreClassificationDates(filing), dateValue)
	signed, reportRef := uniqueSemanticCoreValue(reportDoc, semanticReportSignatureDates(reportDoc), dateValue)
	for _, ref := range []Evidence{formRef, reportRef} {
		if ref.Quote != "" {
			item.Evidence = append(item.Evidence, ref)
		}
	}
	if classified == "" || signed == "" || !separateMaterialSources(formRef, reportRef) {
		return item
	}
	item.Status, item.Message = "checked", "报告落款日期没有早于备案表实填定级日期，已保留双方原件坐标"
	if signed < classified {
		item.Status = "issue_found"
		item.Message = fmt.Sprintf("定级报告实填落款日期 %s 早于备案表实填定级日期 %s", signed, classified)
		item.finding = reviewFinding{Kind: "cross_defect", Field: item.Key, Code: "R14",
			Text: item.Message, Source: "local_rules", Evidence: item.Evidence}
	}
	return item
}

// semanticReportSignatureDates 用途 在报告结论范围查找明确标注的独立实填落款日期。
// 参数 doc 为已定位原件。
// 返回值 附可回查原文的落款日期，定级日期、正文示例和无题干日期不参与。
func semanticReportSignatureDates(doc Document) []value {
	sections := semanticSectionCodes(doc)
	actual := actualProtectionLines(doc.Lines)
	var dates []value
	for i, line := range actual {
		if sections[i] != "R14" || fieldText(line.Text) == "" {
			continue
		}
		key, raw, separate := fieldAt(doc.Lines, i, semanticSignatureDateLabels)
		day := dateValue(raw)
		if key != "signature" || day == "" {
			continue
		}
		if separate != "" && separate != fieldText(line.Text) {
			if i+1 >= len(actual) || actual[i+1].Text == "" || sections[i+1] != "R14" ||
				!protectionFieldValueFollows(line.Structure, actual[i+1].Structure) {
				continue
			}
			line = actual[i+1]
		}
		dates = append(dates, value{day, doc.evidenceAt(line.Location, evidenceQuote(fieldText(line.Text)))})
	}
	if len(dates) == 0 {
		if date, found := semanticTrailingSignatureDate(doc, sections); found {
			return []value{date}
		}
	}
	return dates
}

// semanticTrailingSignatureDate 用途 识别 Word 报告结尾盖章署名后独立成段的日期。
// 参数 doc、sections 为报告原件及各段的章节编号。
// 返回值 同在 R14 且紧随具名盖章行的真实落款日期。
func semanticTrailingSignatureDate(doc Document, sections []string) (value, bool) {
	for i := len(doc.Lines) - 1; i > 0; i-- {
		line := doc.Lines[i]
		text := strings.TrimSpace(line.Text)
		if text == "" {
			continue
		}
		prior := doc.Lines[i-1]
		if sections[i] != "R14" || sections[i-1] != "R14" || !reportStandaloneDate.MatchString(text) ||
			!hasNamedSealText(prior.Text) || originalWordAnchor(line).Table != 0 {
			return value{}, false
		}
		day := dateValue(text)
		ref, ok := semanticOriginalAnchor(doc, doc.evidenceAt(line.Location, text))
		return value{day, ref}, ok && day != ""
	}
	return value{}, false
}

// applySemanticCoreMatrix 用途 将固定矩阵及公式的原件结论纳入本批审核及缺口。
// 参数 checks、matrix、coverage 为现有规则结果、原子回执和对外覆盖。
// 返回值 合并后的正式规则结论，任一未核原子职责仍留待人工复核。
func applySemanticCoreMatrix(checks []Result, matrix []AuditSubcheck, coverage *Coverage) []Result {
	byRule := make(map[string]Result, len(catalog))
	for _, rule := range checks {
		byRule[rule.RuleID] = rule
	}
	for _, entry := range matrix {
		if entry.Key == "core_signature_order" && slices.ContainsFunc(matrix, func(other AuditSubcheck) bool {
			return other.Key == "core_classification_date" && other.Message == missingReportDatesMessage &&
				other.target.materialKey() == entry.target.materialKey()
		}) {
			continue
		}
		coverage.Subchecks = append(coverage.Subchecks, entry)
		result := Result{RuleID: entry.RuleID, Status: "pass", Message: entry.Message, Evidence: entry.Evidence,
			CheckKeys: []string{entry.Key}, structuredOnly: true}
		switch entry.Status {
		case "issue_found":
			result.Status = "fail"
			result.CrossMaterial = entry.finding.Kind == "cross_defect"
			result.findings = []reviewFinding{entry.finding}
		case "not_applicable":
			continue
		case "insufficient_evidence":
			result.Status = "manual"
			coverage.recordGap(CoverageGap{AttachmentID: entry.target.AttachmentID, ScopeID: entry.target.ScopeID,
				FileName: entry.target.FileName, Location: entry.Title, Reason: entry.Message,
				Kind: GapKindFieldUnverified, SubcheckRuleID: entry.RuleID, SubcheckKey: entry.Key, SubcheckScopeKey: entry.ScopeKey})
		}
		mergeSemanticResult(byRule, result)
	}
	return orderedRules(byRule, catalog)
}

// EnforcePreparedCrossAnchors 用途 在发布边界拦截无法跳转到双方物理原文的跨文件缺陷。
// 参数 checks、coverage、docs 为本批待发布结论、覆盖回执和预提取的同版材料。
// 返回值 无，双边缺少坐标的候选转为待核，其他独立缺陷继续保留。
func EnforcePreparedCrossAnchors(checks []Result, coverage *Coverage, docs []Document) {
	for i := range checks {
		check := &checks[i]
		var rejected []string
		var verifiedCross bool
		for j := range check.findings {
			finding := &check.findings[j]
			if finding.Kind != "cross_defect" {
				continue
			}
			var refs []Evidence
			var ok bool
			if finding.Field == crossDataFlowKey && finding.Source == "local_rules" {
				refs, ok = batchLocalFlowAnchors(finding.Subject, finding.Evidence, docs)
			} else {
				refs, ok = locatedSemanticPair(finding.Evidence, docs)
			}
			if ok {
				finding.Evidence = refs
				verifiedCross = true
				check.Evidence = appendUniqueTopologyEvidence(check.Evidence, refs...)
				continue
			}
			rejected = append(rejected, finding.Text)
			finding.Kind, finding.Text = "pending", "待人工复核跨文件事实，缺少双方可定位的原件锚点"
			finding.Evidence = nil
		}
		if len(rejected) == 0 && !(check.CrossMaterial && check.Status == "fail" && !verifiedCross) {
			continue
		}
		check.CrossMaterial = verifiedCross
		parts := protectionMessageLines(check.Message)
		parts = slices.DeleteFunc(parts, func(line string) bool {
			return slices.ContainsFunc(rejected, func(text string) bool { return text != "" && strings.Contains(line, text) })
		})
		if !slices.ContainsFunc(check.findings, func(item reviewFinding) bool {
			return item.Kind == "defect" || item.Kind == "cross_defect"
		}) {
			check.Status = "manual"
			if coverage != nil {
				for j := range coverage.RuleExecutions {
					entry := &coverage.RuleExecutions[j]
					if entry.RuleID == check.RuleID && entry.Status != "execution_failed" {
						entry.Status = "insufficient_evidence"
					}
				}
				coverage.recordGap(CoverageGap{Kind: GapKindFieldUnverified, SubcheckRuleID: check.RuleID,
					Reason: "跨文件事实缺少双方可定位的原件锚点，需人工复核"})
			}
			parts = nil
		}
		check.Message = strings.Join(append(parts, "待人工复核跨文件事实，缺少双方可定位的原件锚点"), "\n")
	}
}

// locatedSemanticPair 用途 为同对象冲突确认备案表和报告双方都有原件锚点。
// 参数 refs、docs 为候选冲突引文及本批全部预提取原件。
// 返回值 每侧已唯一定位的直接引文，以及是否完成双边定位。
func locatedSemanticPair(refs []Evidence, docs []Document) ([]Evidence, bool) {
	var formDoc, reportDoc Document
	var found []Evidence
	for _, ref := range refs {
		for _, doc := range docs {
			ref, ok := semanticOriginalAnchor(doc, ref)
			if !ok {
				continue
			}
			switch doc.Kind {
			case form:
				if formDoc.Kind == form && formDoc.materialKey() != doc.materialKey() {
					return nil, false
				}
				formDoc = doc
			case report:
				if reportDoc.Kind == report && reportDoc.materialKey() != doc.materialKey() {
					return nil, false
				}
				reportDoc = doc
			}
			found = append(found, ref)
		}
	}
	return found, formDoc.Kind == form && reportDoc.Kind == report && semanticSameObject(formDoc, reportDoc)
}
