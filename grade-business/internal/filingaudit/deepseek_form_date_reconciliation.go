package filingaudit

import (
	"slices"
	"strings"
	"time"
)

// preserveVerifiedFilingDateCoverage 用途 保留原件已核实的表内日期，结清模型对相同字段的误报。
// 参数 checks、files 为终审已验证结果和实际解析的原件。
// 返回值 无。其他日期疑点、原件引文及明确缺陷仍保留。
func preserveVerifiedFilingDateCoverage(checks []Result, files []reviewedDocument) {
	index := slices.IndexFunc(checks, func(item Result) bool { return item.RuleID == "classification_date" })
	if index < 0 || (checks[index].Status != "manual" && checks[index].Status != "pass") {
		return
	}
	proof, ok := verifiedFilingDatesWithoutReportDates(files)
	if !ok {
		return
	}
	check := &checks[index]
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
