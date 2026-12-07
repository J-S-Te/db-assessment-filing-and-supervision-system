package filingaudit

import (
	"regexp"
	"slices"
	"strings"
)

const dateIndependentReviewNotice = "原件内有独立事项需继续核实"
const dateFieldReviewNotice = "请核对本项实际字段与原件依据"
const reportDateInChinese = `[0-9]{4}年[0-9]{1,2}月(?:[0-9]{1,2}日)?`
const reportConstructionDateNote = `建设(?:时间|日期|年月)(?:为)?` + reportDateInChinese
const reportSignatureDateNote = `(?:报告)?落款(?:日期|时间)?(?:为)?` + reportDateInChinese
const filingCommissionDateNote = `(?:备案表)?(?:表二08)?(?:实际)?(?:投入运行|投运)(?:日期|时间)?(?:为)?` +
	reportDateInChinese

var compliantDateSequence = regexp.MustCompile(
	`^(?:备案表)?(?:表二08)?(?:实际)?投入运行(?:日期|时间)(?:为)?(?:[0-9]{4}年[0-9]{1,2}月[0-9]{1,2}日|[0-9]{8})?` +
		`(?:早于|先于)(?:本次)?定级(?:日期|时间)(?:[0-9]{4}年[0-9]{1,2}月[0-9]{1,2}日|[0-9]{8})?` +
		`(?:时间关系合理|时间先后合理|符合先投运后定级的时间顺序)$`)

var unavailableDateComparison = regexp.MustCompile(
	`^(?:定级)?报告(?:(?:未(?:明确)?记载|未填写|无)(?:同一|相同|可比|同)?(?:口径)?(?:的)?` +
		`(?:定级日期|定级时间|实际投入运行日期|投入运行日期|实际投运日期|定级(?:日期|时间)?(?:或|与|及|和)(?:实际)?(?:投入运行|投运)(?:日期|时间))` +
		`|(?:仅|只)(?:有|载|写|记载)(?:建设日期|建设时间|建设年月|落款日期|报告落款日期)(?:(?:或|及|和)(?:落款日期|建设日期|建设年月))?)` +
		`(?:不作差异|不列为差异|不判不一致|无需补写|不作跨材料比对|不进行跨材料比对)$`)

var reportDateContextNote = regexp.MustCompile(
	`^(?:定级)?报告(?:仅|只)(?:有|载|写|记载)` + reportConstructionDateNote +
		`(?:及|和|与)` + reportSignatureDateNote + `与` + filingCommissionDateNote +
		`(?:不冲突|无冲突)(?:不因(?:定级)?报告未单列定级(?:日期|时间)判不一致)?$`)

var reportDatesNotComparableNote = regexp.MustCompile(
	`^(?:定级)?报告(?:` + reportSignatureDateNote + `(?:及|和|与)?` + reportConstructionDateNote + `|` +
		reportConstructionDateNote + `(?:及|和|与)?` + reportSignatureDateNote + `)` +
		`未明确构成定级(?:日期|时间)?(?:或|及|与)(?:实际)?(?:投入运行|投运)(?:日期|时间)` +
		`未发现与` + filingCommissionDateNote + `的可比矛盾$`)

// filterDateSummaryIssues 用途 避免日期规则的合规说明、免比较说明及重复状态提示转成待办。
// 参数 issues 为日期规则已提取的结构化事项与摘要条目。
// 返回值 仅有独立业务含义的日期问题，结构化证据不足、冲突和任务缺项保持原样。
func filterDateSummaryIssues(issues []Issue) []Issue {
	hasIndependentIssue := slices.ContainsFunc(issues, func(issue Issue) bool {
		return (issue.Field != "" || len(issue.Evidence) != 0) &&
			!IsIncompleteRuleMessage(issue.Message) && !dateNonActionableSummary(issue)
	})
	return slices.DeleteFunc(issues, func(issue Issue) bool {
		if dateNonActionableSummary(issue) {
			return true
		}
		if !hasIndependentIssue || issue.Source != "summary" || issue.Field != "" || len(issue.Evidence) != 0 {
			return false
		}
		text := auditIssueTextKey(issue.Message)
		return text == dateIndependentReviewNotice || text == dateFieldReviewNotice
	})
}

// dateNonActionableSummary 用途 识别单独陈述时间顺序合理或没有可跨材料比较日期的正向说明。
// 参数 issue 为日期规则生成的候选待办。
// 返回值 仅有信息说明且不含独立核查内容时为真。
func dateNonActionableSummary(issue Issue) bool {
	if issue.Source != "summary" || issue.Field != "" {
		return false
	}
	text := auditIssueTextKey(issue.Message)
	return compliantDateSequence.MatchString(text) ||
		unavailableDateComparison.MatchString(text) ||
		reportDateContextNote.MatchString(text) || reportDatesNotComparableNote.MatchString(text)
}

var dateTerminalComparisonRecap = regexp.MustCompile(
	`^(?:定级)?报告(?:(?:仅|只)(?:见|有|载|记载)(?:报告)?落款(?:日期|时间)?(?:为)?(` + reportDateInChinese + `))?` +
		`(?:未(?:明确)?(?:见|载|记载|填写|注明)|无)(?:同口径|可比)(?:的)?定级(?:日期|时间)(?:或|与|及|和)` +
		`(?:实际)?(?:投入运行|投运)(?:日期|时间)(?:(?:跨材料|跨件)日期(?:关系|比对)?` +
		`(?:待核(?:实)?|需核(?:实)?)(?:定级)?报告是否(?:另有|有)(?:明确)?(?:记载|实填))?$`)

// reconcileDateTerminalSummary 用途 将同一对象的跨材料日期补查案语归回两个真实字段。
// 参数 check、receipts、docs 为日期终态、字段台账和本批原件。
// 返回值 有表内实填证据的日期回执，供终态投影并保留原件入口。
func reconcileDateTerminalSummary(check *Result, receipts []AuditSubcheck, docs []Document) []AuditSubcheck {
	formDoc, reportDoc := uniqueFilingReportPair(docs)
	if check.RuleID != "classification_date" || formDoc == nil || reportDoc == nil ||
		!separateMaterialSources(formDoc.evidenceAt("", ""), reportDoc.evidenceAt("", "")) ||
		!sameDateComparisonObject(*formDoc, *reportDoc) {
		return nil
	}
	pending := pairedTerminalDateReceipts(receipts, *formDoc)
	if len(pending) != 2 {
		return nil
	}
	lines := protectionMessageLines(check.Message)
	kept := slices.DeleteFunc(slices.Clone(lines), func(line string) bool {
		match := dateTerminalComparisonRecap.FindStringSubmatch(auditIssueTextKey(line))
		return len(match) == 2 && (match[1] == "" ||
			terminalDateContextInReport(dateValue(match[1]), *reportDoc, check.Evidence))
	})
	if len(kept) != len(lines) {
		check.Message = strings.Join(kept, "\n")
	}
	return pending
}

// pairedTerminalDateReceipts 用途 验证两项不同日期各有实填依据且均需同口径报告补核。
// 参数 receipts 为字段台账，formDoc 为唯一配对的本次备案表。
// 返回值 定级时间和投运日期的两条唯一待核回执，存在明确差异或歧义时为空。
func pairedTerminalDateReceipts(receipts []AuditSubcheck, formDoc Document) []AuditSubcheck {
	var paired []AuditSubcheck
	for _, field := range comparedDateFields {
		key := crossDateFieldPrefix + field.id
		index := slices.IndexFunc(receipts, func(item AuditSubcheck) bool {
			return item.RuleID == "classification_date" && item.Key == key
		})
		if index < 0 || slices.ContainsFunc(receipts[index+1:], func(item AuditSubcheck) bool {
			return item.RuleID == "classification_date" && item.Key == key
		}) {
			return nil
		}
		item := receipts[index]
		if item.Status != "insufficient_evidence" || len(item.Evidence) != 1 {
			return nil
		}
		ref := item.Evidence[0]
		label, day := comparableReviewField("classification_date", ref.Quote)
		if ref.Kind != "" || ref.materialKey() != formDoc.materialKey() ||
			!locatedFilingCountEvidence(ref) || dateValue(ref.Quote) == "" && (label != field.id || day == "") {
			return nil
		}
		paired = append(paired, item)
	}
	return paired
}

// terminalDateContextInReport 用途 确认摘要所提日期在当前报告的已有引文和原文中可定位。
// 参数 date、doc、refs 为报告背景日期、当前报告及规则的原文。
// 返回值 日期位置真实可查时为真，日期背景仅用于缩小重复范围。
func terminalDateContextInReport(date string, doc Document, refs []Evidence) bool {
	return date != "" && slices.ContainsFunc(refs, func(ref Evidence) bool {
		_, value, _ := labeledCitation(ref.Quote)
		return ref.Kind == "" && ref.materialKey() == doc.materialKey() &&
			locatedFilingCountEvidence(ref) && (dateValue(ref.Quote) == date || dateValue(value) == date) &&
			slices.ContainsFunc(doc.Lines, func(line Line) bool {
				return line.Location == ref.Location && strings.Contains(comparable(line.Text), comparable(ref.Quote))
			})
	})
}
