package filingaudit

import (
	"regexp"
	"slices"
	"strings"
	"time"
)

var constructionMonthOnly = regexp.MustCompile(`[0-9]{4}\s*年\s*[0-9]{1,2}\s*月(?:\s*[0-9]{1,2}\s*日)?`)

// preserveVerifiedFilingDateCoverage 用途 保留原件已核实的表内日期，结清模型对相同字段的误报。
// 参数 checks、files 为终审已验证结果和实际解析的原件。
// 返回值 无。其他日期疑点、原件引文及明确缺陷仍保留。
func preserveVerifiedFilingDateCoverage(checks []Result, files []reviewedDocument) {
	index := slices.IndexFunc(checks, func(item Result) bool { return item.RuleID == "classification_date" })
	if index < 0 {
		return
	}
	check := &checks[index]
	if check.Status != "manual" && check.Status != "pass" && check.Status != "fail" {
		return
	}
	proof, ok := verifiedFilingDatesWithoutReportDates(files)
	if !ok {
		return
	}
	if check.Status == "fail" {
		if qualifyConstructionChronology(check, files, proof) {
			*check = mergeDateResults(*check, proof)
		}
		return
	}
	lines := dateSummaryClauses(check.Message)
	lines = slices.DeleteFunc(lines, resolvedFilingDateRemark)
	check.findings = slices.DeleteFunc(slices.Clone(check.findings), func(finding reviewFinding) bool {
		return resolvedFilingDateFinding(finding, files, proof.Evidence)
	})
	var unresolved bool
	for _, line := range lines {
		unresolved = unresolved || !strings.HasPrefix(line, "【已核对】") && !skipIssueLine(line)
	}
	if !unresolved && !slices.ContainsFunc(check.findings, func(finding reviewFinding) bool {
		return finding.Kind != "checked"
	}) {
		check.Status = "pass"
	}
	check.Message = strings.Join(lines, "\n")
	*check = mergeDateResults(*check, proof)
}

// qualifyConstructionChronology 用途 将只有建设月份的投运先后判断交回核实。
// 参数 check、files、proof 为终审日期结论、本次原件及独立确认的表内日期。
// 返回值 仅在唯一确认缺陷使用未注明阶段的建设月份时结清该确认缺陷并返回真。
func qualifyConstructionChronology(check *Result, files []reviewedDocument, proof Result) bool {
	claims, retained := constructionChronologyClauses(check.Message, proof.Message)
	if !claims {
		return false
	}
	var prior []reviewFinding
	var defect *reviewFinding
	for _, finding := range check.findings {
		if slices.Contains([]string{"checked", "pending", "compare"}, finding.Kind) {
			prior = append(prior, finding)
		} else if defect != nil || finding.Kind != "defect" || !constructionChronologyClaim(finding.Text) {
			return false
		} else {
			defect = &finding
		}
	}
	input := check.Evidence
	if defect != nil && len(defect.Evidence) != 0 {
		input = defect.Evidence
	}
	refs := constructionChronologyEvidence(input, files)
	if len(refs) != 2 {
		return false
	}
	const pending = "报告只记载建设月份，建设所处阶段及其与备案表投入运行日期的关系需核实。"
	check.Status, check.CrossMaterial = "manual", false
	check.Message = strings.Join(append(retained, "【待核实】"+pending), "\n")
	check.findings = append(prior, reviewFinding{Kind: "pending", Field: "report_construction_phase",
		Text: pending, Evidence: refs})
	return true
}

// constructionChronologyClauses 用途 识别仅有一项建设先后缺陷的终审说明。
// 参数 message 为终审原有说明，proof 为已由本地原件确认的日期说明。
// 返回值 是否只有该待复核缺陷，以及保留的已核对说明、独立待核和补正建议。
func constructionChronologyClauses(message, proof string) (bool, []string) {
	var found bool
	var retained []string
	proven := dateSummaryClauses(proof)
	for _, clause := range dateSummaryClauses(message) {
		switch {
		case skipIssueLine(clause) || protectionPendingLine(clause) ||
			strings.HasPrefix(clause, "待核实：") || strings.HasPrefix(clause, "待核实:"):
			retained = append(retained, clause+"。")
		case slices.Contains(proven, "【已核对】"+clause):
			retained = append(retained, "【已核对】"+clause+"。")
		case !found && constructionChronologyClaim(clause):
			found = true
		default:
			return false, nil
		}
	}
	return found, retained
}

// constructionChronologyClaim 用途 识别建设时间与投运时间先后矛盾的单项说明。
// 参数 text 为一条规则说明或结构化问题。
// 返回值 明确只提出该先后比较时为真。
func constructionChronologyClaim(text string) bool {
	return strings.Contains(text, "建设") && containsOne(text, []string{"投入运行", "投运"}) &&
		containsOne(text, []string{"早于", "晚于"}) && containsOne(text, []string{"矛盾", "冲突", "时间关系不一致"}) &&
		!containsOne(text, []string{"填表", "签章", "专家", "签字", "首次", "同时", "另有", "另需", "其他"})
}

// constructionChronologyEvidence 用途 确定模型引用的是已读表二日期和未说明阶段的建设月。
// 参数 refs、files 为此项终审引文和本次已核实表内日期的原件。
// 返回值 可用于核实建设阶段的双边原文，已有明确建设或投运阶段时为空。
func constructionChronologyEvidence(refs []Evidence, files []reviewedDocument) []Evidence {
	var operation, construction Evidence
	for _, file := range files {
		if file.doc.Kind == form {
			actual, dates := valuesFor(crossMaterialDateFields(file.doc)["commission_date"], dateValue)
			if len(actual) == 1 && len(dates) != 0 && slices.ContainsFunc(refs, func(ref Evidence) bool {
				if ref.Kind != "" || ref.materialKey() != file.doc.materialKey() ||
					!containsOne(ref.Quote, []string{"投入运行", "投运"}) {
					return false
				}
				return slices.ContainsFunc(fullDateInFollowupText.FindAllStringSubmatch(ref.Quote, -1),
					func(match []string) bool { return dateValue(match[1]) == actual[0] })
			}) {
				operation = dates[0]
			}
		}
		if file.doc.Kind == report {
			construction = citedConstructionMonth(file.doc, refs)
		}
	}
	if operation.Location == "" || construction.Location == "" {
		return nil
	}
	return []Evidence{operation, construction}
}

// citedConstructionMonth 用途 对照报告原段，确认模型援引的建设月份没有明确阶段含义。
// 参数 doc 为已读定级报告，refs 为终审原文引用。
// 返回值 建设月份对应的引用，原段已说明明确阶段或无法定位时为空。
func citedConstructionMonth(doc Document, refs []Evidence) Evidence {
	for _, ref := range refs {
		if ref.Kind != "" || ref.materialKey() != doc.materialKey() || !slices.ContainsFunc(
			strings.FieldsFunc(ref.Quote, func(r rune) bool { return strings.ContainsRune("，,。；;\n", r) }),
			func(clause string) bool {
				month := constructionMonthOnly.FindString(clause)
				return month != "" && !strings.HasSuffix(month, "日") && strings.Contains(clause, "建设")
			}) {
			continue
		}
		for _, line := range doc.Lines {
			if line.Location != ref.Location || !strings.Contains(comparable(line.Text), comparable(ref.Quote)) {
				continue
			}
			if !containsOne(line.Text, []string{"首次", "首期", "始建", "新建", "开工", "建成", "完成", "改造", "升级",
				"重建", "扩建", "开始建设", "竣工", "投运", "投入运行", "投入使用", "上线"}) {
				return ref
			}
		}
	}
	return Evidence{}
}

// verifiedFilingDatesWithoutReportDates 用途 确认备案表三项日期齐全，报告当前无可比日期口径。
// 参数 files 为本批实际解析的材料。
// 返回值 表内核对结论及能否稳定判断。疑似可比日期及未读取原件均留待核。
func verifiedFilingDatesWithoutReportDates(files []reviewedDocument) (Result, bool) {
	if len(files) != 2 {
		return Result{}, false
	}
	docs := []Document{files[0].doc, files[1].doc}
	left, right := uniqueFilingReportPair(docs)
	if left == nil || right == nil || !readableDateMaterial(*left) || !readableDateMaterial(*right) ||
		!compatibleReportedLevelObjects(*left, *right) || hasAmbiguousObjectNumbers(docs) ||
		reportMayHaveComparableDates(*right) {
		return Result{}, false
	}

	readings := crossMaterialDateFields(*left)
	operation, anchors := valuesFor(readings["commission_date"], dateValue)
	if len(operation) != 1 || len(anchors) == 0 ||
		operation[0] > time.Now().UTC().Add(8*time.Hour).Format("2006-01-02") {
		return Result{}, false
	}
	table := formDateSubcheck(*left)
	if table.Status != "checked" {
		return Result{}, false
	}
	proof := Result{RuleID: table.RuleID, Status: "pass", Evidence: slices.Concat(table.Evidence, anchors)}
	preserveFilingDateReadings(&proof, *left, evaluation{Evidence: table.Evidence})
	proof.Message = strings.TrimSpace(proof.Message + "\n【已核对】表二 08 实填投入运行日期为 " +
		operation[0] + "。报告无同口径实填日期可比对。")
	return proof, true
}

// readableDateMaterial 用途 判断原件是否能用于确认日期存在及缺失。
// 参数 doc 为具有真实附件标识的主材料。
// 返回值 Word 正文已成功解析且没有已知缺页时为真。
func readableDateMaterial(doc Document) bool {
	return wordFollowupDateDocument(doc) && len(doc.Lines) != 0 && doc.UnreadableReason == ""
}

// reportMayHaveComparableDates 用途 发现原文中可能属于同口径日期的字段和叙述。
// 参数 doc 为已完整解析的定级报告。
// 返回值 有同口径字段或可疑陈述时为真，未读清的对应值继续待核。
func reportMayHaveComparableDates(doc Document) bool {
	fields := crossMaterialDateFields(doc)
	for _, item := range comparedDateFields {
		if len(candidateFollowupDateRefs(doc, item.id, fields[item.id])) != 0 {
			return true
		}
	}
	return slices.ContainsFunc(actualProtectionLines(doc.Lines), func(line Line) bool {
		return containsOne(fieldText(line.Text), []string{
			"定级时间", "定级日期", "实际定级", "正式定级",
			"投入运行", "运行日期", "投入使用", "正式启用", "启用日期", "正式运行", "投运", "上线", "试运行",
			"投入运营", "运营日期", "开始运营", "投产",
		})
	})
}

// dateSummaryClauses 用途 拆出与其他待核意见并列的单条日期结论。
// 参数 message 为本轮已经过验证的终审说明。
// 返回值 去掉首尾空格的各个意见。
func dateSummaryClauses(message string) []string {
	var clauses []string
	for _, line := range protectionMessageLines(message) {
		for _, clause := range strings.FieldsFunc(line, func(r rune) bool { return r == '。' || r == '；' }) {
			if clause = strings.TrimSpace(clause); clause != "" {
				clauses = append(clauses, clause)
			}
		}
	}
	return clauses
}

// resolvedFilingDateFinding 用途 限定可关闭的结构化待核只属于本批已证实的日期口径。
// 参数 finding、files、proof 为前序事项、本次原件及已确认的备案表日期依据。
// 返回值 待核口径、对象引用和具体说明均与本次日期核验相符时为真。
func resolvedFilingDateFinding(finding reviewFinding, files []reviewedDocument, proof []Evidence) bool {
	if (finding.Kind != "pending" && finding.Kind != "compare") || !resolvedFilingDateRemark(finding.Text) {
		return false
	}
	if finding.Subject != "" {
		// 单件审核声明未收到报告时，按它引用的备案表日期位置关闭旧的比较占位。
		// 存在其他材料或同一材料的其他位置时，保留其独立待核。
		return finding.Field == "report_dates" && strings.Contains(comparable(finding.Text), "定级报告未提供") &&
			len(finding.Evidence) != 0 && !slices.ContainsFunc(finding.Evidence, func(ref Evidence) bool {
			return !slices.ContainsFunc(proof, func(known Evidence) bool {
				return ref.materialKey() == known.materialKey() &&
					ref.Location == known.Location && ref.Quote != "" && strings.Contains(known.Quote, ref.Quote)
			})
		})
	}
	switch finding.Field {
	case "", "report_dates", "commission_date", "filing_commission_date",
		crossDateFieldPrefix + "commission_date", crossDateFieldPrefix + "classification_date":
		return !slices.ContainsFunc(finding.Evidence, func(ref Evidence) bool {
			return !slices.ContainsFunc(files, func(file reviewedDocument) bool {
				return ref.materialKey() == file.doc.materialKey()
			})
		})
	default:
		return false
	}
}

// resolvedFilingDateRemark 用途 判断文本是否只描述已被当前原件回应的日期疑问。
// 参数 remark 为模型给出的单条日期说明或建议。
// 返回值 可用本批原件的对应字段结清时为真。
func resolvedFilingDateRemark(remark string) bool {
	text := comparable(remark)
	if containsOne(text, []string{
		"专家", "计划", "未来", "早于", "晚于", "不一致", "冲突", "日期关系异常",
		"另需", "另有", "另外", "其他", "同时", "但是", "签署", "签字", "盖章", "填表日期",
	}) {
		return false
	}
	operation := containsOne(text, []string{"投入运行", "投运", "上线"})
	if operation && containsOne(text, []string{"表二08", "备案表", "补充实际投入运行日期",
		"投入运行与定级时间关系"}) && containsOne(text, []string{"未见", "缺", "待核", "补充", "未填", "无法"}) {
		return true
	}
	if !strings.Contains(text, "报告") || !operation &&
		!containsOne(text, []string{"定级日期", "定级时间", "正式定级", "同口径日期", "同口径实填日期"}) {
		return false
	}
	return containsOne(text, []string{"未见", "未载", "只载", "仅载", "仅有", "只有", "未提供", "缺少",
		"无可比", "没有", "无法比对", "无法跨材料"})
}
