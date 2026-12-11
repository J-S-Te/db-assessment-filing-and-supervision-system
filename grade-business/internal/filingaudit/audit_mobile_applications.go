package filingaudit

import (
	"regexp"
	"slices"
	"strings"
)

const mobileApplicationPairKey = "form_report_mobile_application"
const mobileApplicationValueLabels = filingMobileApplicationLabels + "|APP名称|APP"

var reportMobileApplicationLabel = regexp.MustCompile(
	`^(?:(?:本|该)(?:系统|定级对象)(?:配套的?|的)?)?(?:移动应用软件(?:或小程序)?|移动应用|小程序|(?i:APP))[ 　]*(?:名称[ 　]*(?:[:：]|为|是)|[:：])[ 　]*(.+)$`)
var reportContextualMobileName = regexp.MustCompile(
	`[，,][ 　]*(?:应用|移动应用(?:软件(?:或小程序)?)?|小程序|(?i:APP))[ 　]*名称[ 　]*(?:[:：]|为|是)[ 　]*([^，,。；;]+)`)
var reportMobileApplicationExample = regexp.MustCompile(`例如|比如|诸如|包括但不限于|部分(?:应用|小程序)|(?:等|等多个)(?:应用|小程序)`)
var reportMobileApplicationQuote = regexp.MustCompile(
	`(?:[“"「《]([^”"」》]{1,48})[”"」》][ 　]*(?:移动应用软件|移动应用|小程序|(?i:APP))|(?:移动应用软件|移动应用|小程序|(?i:APP))[ 　]*[“"「《]([^”"」》]{1,48})[”"」》])`)

// mobileApplicationField 用途 在表四本栏的物理行读取移动应用名称。
// 参数 doc 为备案表，rows 为当前表四的候选行。
// 返回值 带实际值段坐标的填写内容，重复栏名或不明确的值格保持待核。
func mobileApplicationField(doc Document, rows []*filingFormRow) filingBranchInput {
	var input filingBranchInput
	for _, row := range rows {
		for i, cell := range row.Cells {
			heading := cell.Text
			matched, hasInline, _ := branchLabel(heading, filingMobileApplicationLabels)
			pureLabel := matched && !hasInline
			if !pureLabel && branchCellPosition(doc, cell) != nil {
				heading = fieldText(doc.Lines[cell.Line].Text)
				matched, hasInline, _ = branchLabel(heading, filingMobileApplicationLabels)
			}
			if !matched {
				continue
			}
			label := branchLabelEvidence(doc, cell)
			if label.Location == "" && legacyFormCell(doc, cell) {
				label = doc.evidenceAt(cell.Location, evidenceQuote(heading))
			}
			if input.target.Location != "" {
				return filingBranchInput{label: input.label, target: input.target}
			}
			var inline string
			if hasInline {
				inline = strings.TrimSpace(strings.TrimLeft(heading[strings.IndexAny(heading, ":："):], ":："))
			}
			input = mobileApplicationRowValue(doc, row.Cells[i:], label, inline, pureLabel)
			if input.known && branchBlank(input.text) {
				if nearby := mobileApplicationNearbyValue(doc, label, pureLabel); nearby.known {
					input = nearby
				}
			}
			break // 右侧带填写前缀的实格是本行的值，不再作为第二个待找字段。
		}
	}
	return input
}

// mobileApplicationNearbyValue 用途 补齐转档或纵向合并导致值格未出现在同一物理行的表四名称。
// 参数 doc、label、pureLabel 为备案表、名称标签及标签格是否只有标签。
// 返回值 标签后、下一技术栏前唯一可定位的实填段；其他栏文字不借用。
func mobileApplicationNearbyValue(doc Document, label Evidence, pureLabel bool) filingBranchInput {
	if !pureLabel || label.Location == "" {
		return filingBranchInput{}
	}
	start := slices.IndexFunc(doc.Lines, func(line Line) bool { return line.Location == label.Location })
	if start < 0 {
		return filingBranchInput{}
	}
	startStructure := doc.Lines[start].Structure
	for i := start + 1; i < len(doc.Lines) && i <= start+5; i++ {
		line := doc.Lines[i]
		if startStructure != nil && (line.Structure == nil || line.Structure.Table != startStructure.Table || line.Structure.Row != startStructure.Row) {
			break
		}
		text := strings.TrimSpace(fieldText(line.Text))
		if text == "" {
			continue
		}
		value := mobileApplicationValueText(text)
		if value == text && branchKnownTechnologyLabel(text) {
			break
		}
		if branchBlank(value) {
			continue
		}
		ref := filingLineEvidence(doc, line, text)
		ref.WordAnchor, ref.PDFAnchor = originalWordAnchor(line), line.PDFAnchor
		return filingBranchInput{text: value, known: true, label: label, target: ref, evidence: []Evidence{ref}}
	}
	return filingBranchInput{}
}

// mobileApplicationRowValue 用途 在标签所在合并格或同一物理行右侧定位实际填写段。
// 参数 doc、cells、label、inline、pureLabel 为备案表、从标签开始的格、标签出处、同行值及整格是否仅为标签。
// 返回值 实填值及其出处，存在多个不明确值格时保持待核。
func mobileApplicationRowValue(doc Document, cells []filingFormCell, label Evidence, inline string, pureLabel bool) filingBranchInput {
	input := mobileApplicationValueInput(doc, cells[0], label, inline)
	if !input.known && !legacyFormCell(doc, cells[0]) {
		return input
	}
	if pureLabel {
		input.text, input.evidence, input.target = "", nil, label
	}
	for _, cell := range cells[1:] {
		if branchKnownTechnologyLabel(cell.Text) && mobileApplicationValueText(cell.Text) == cell.Text {
			break
		}
		right := mobileApplicationValueInput(doc, cell, label, "")
		if !right.known {
			return right
		}
		if !branchBlank(right.text) && !branchBlank(input.text) {
			return filingBranchInput{label: label, target: input.target}
		}
		if !branchBlank(right.text) || branchBlank(input.text) {
			input = right
		}
	}
	return input
}

// mobileApplicationValueInput 用途 读取实填的段落并恢复原件格坐标。
// 参数 doc、cell、label、inline 为备案表、当前单元格、字段标签及标签后同段值。
// 返回值 只含实填文字的字段读数，多段填写保留原有分界。
func mobileApplicationValueInput(doc Document, cell filingFormCell, label Evidence, inline string) filingBranchInput {
	input := branchCellInput(doc, cell, label)
	if !input.known {
		return input
	}
	var values []string
	input.evidence = nil
	for _, line := range doc.Lines[cell.Line:cell.End] {
		quote := fieldText(line.Text)
		value := mobileApplicationValueText(quote)
		if line.Location == label.Location {
			value = inline
		}
		if branchBlank(value) {
			continue
		}
		values = append(values, value)
		ref := filingLineEvidence(doc, line, quote)
		ref.WordAnchor, ref.PDFAnchor = originalWordAnchor(line), line.PDFAnchor
		input.evidence = append(input.evidence, ref)
	}
	input.text = strings.Join(values, "\n")
	if len(input.evidence) != 0 {
		input.target = input.evidence[0]
	}
	return input
}

// mobileApplicationValueText 用途 去掉值格中用于引出实际名称的形如“小程序名称：”的题签。
// 参数 raw 为值格或实填段原文。
// 返回值 供比对的名称文字。没有已知前缀时保留输入。
func mobileApplicationValueText(raw string) string {
	if matched, inline, value := branchLabel(raw, mobileApplicationValueLabels); matched && inline {
		return value
	}
	return raw
}

// planBatchMobileApplication 用途 按已绑定对象对照表四名称与报告 R02-08 明示的名称。
// 参数 object 为只关联一份报告的备案对象。
// 返回值 两侧均有实填原文时的比对回执，未启用或无可比原文时不生成比对结论。
func planBatchMobileApplication(object filingBatchObject) (AuditSubcheck, bool) {
	if len(object.sheets[4]) != 1 {
		return AuditSubcheck{}, false
	}
	sheet := object.sheets[4][0]
	adoption := branchFieldInput(*sheet.doc, sheet.group.rows, filingMobileAdoptionLabels)
	if !adoption.known || technologyChoice(adoption.text) != filingTechAdopted {
		return AuditSubcheck{}, false
	}
	value := mobileApplicationField(*sheet.doc, sheet.group.rows)
	filingNames := mobileApplicationNames(value.text)
	if !value.known || len(filingNames) == 0 || !HasDirectQuote(value.evidence) {
		return AuditSubcheck{}, false
	}
	reportNames, reportRefs := readReportMobileApplications(object.reports[0])
	if len(reportNames) == 0 {
		return AuditSubcheck{}, false
	}
	status, message := "checked", "表四与定级报告 R02-08 填写的移动应用或小程序名称一致。"
	if !slices.Equal(filingNames, reportNames) {
		status = "issue_found"
		message = "表四与定级报告 R02-08 填写的移动应用或小程序名称不一致，请按实际名称统一填报。"
	}
	check := batchCrossReceipt(object, "assets", mobileApplicationPairKey, "表四与报告移动应用或小程序名称",
		message, status, slices.Concat(value.evidence, reportRefs))
	check.target = value.target
	if status == "issue_found" {
		check.finding.Code, check.finding.CheckKey = "R02-08", check.Key
		check.finding.Place = check.Title
	}
	return check, true
}

// readReportMobileApplications 用途 从 R02-08 或合写的 R02 正文提取明确命名的移动应用。
// 参数 doc 为与备案表确认同一对象的定级报告。
// 返回值 可比对名称集合与逐条实际原文，其他小节、模板、否定或计划描述不参与比对。
func readReportMobileApplications(doc Document) ([]string, []Evidence) {
	sections := semanticSectionCodes(doc)
	subsections := semanticReportSubsections(doc, sections)
	var names []string
	var refs []Evidence
	for i, line := range doc.Lines {
		if reportAnnexHeading.MatchString(fieldText(line.Text)) {
			break
		}
		if sections[i] != "R02" || subsections[i] != "" && subsections[i] != "R02-08" ||
			reportMobileApplicationExample.MatchString(line.Text) {
			continue
		}
		for _, clause := range strings.FieldsFunc(fieldText(line.Text), func(ch rune) bool {
			return strings.ContainsRune("。；;\n", ch)
		}) {
			for _, app := range reportMobileApplicationValues(clause) {
				if ref, ok := semanticOriginalAnchor(doc, doc.evidenceAt(line.Location, evidenceQuote(clause))); ok {
					names = append(names, mobileApplicationNames(app)...)
					refs = appendUniqueEvidence(refs, ref)
				}
			}
		}
	}
	slices.Sort(names)
	return slices.Compact(names), refs
}

// reportMobileApplicationValues 用途 区分具名移动应用与只提及技术类型的文字。
// 参数 clause 为定级报告某个实际段落分句。
// 返回值 角色标签或当前系统采用声明明确给出的名称。
func reportMobileApplicationValues(clause string) []string {
	clause = strings.TrimSpace(clause)
	if marker := explicitSemanticSubheading.FindString(clause); marker != "" {
		clause = strings.TrimSpace(strings.TrimPrefix(clause, marker))
	}
	if batchSpeculation.MatchString(clause) || batchExample.MatchString(clause) ||
		nonActualProtectionText.MatchString(clause) {
		return nil
	}
	if match := reportMobileApplicationLabel.FindStringSubmatch(clause); match != nil {
		return match[1:]
	}
	if !batchTechUse["mobile"].MatchString(clause) {
		return nil
	}
	var names []string
	for _, match := range reportContextualMobileName.FindAllStringSubmatch(clause, -1) {
		names = append(names, match[1])
	}
	if len(names) != 0 {
		return names
	}
	for _, match := range reportMobileApplicationQuote.FindAllStringSubmatch(clause, -1) {
		names = append(names, match[1]+match[2])
	}
	return names
}

// mobileApplicationNames 用途 规范化表与报告名称，兼容分隔符、顺序和版式差异。
// 参数 text 为名称值格或报告中明确声明的应用名称。
// 返回值 排序去重的名称集合，空值、模板提示和仅技术类型不计入。
func mobileApplicationNames(text string) []string {
	var names []string
	for _, raw := range strings.FieldsFunc(text, func(ch rune) bool {
		return strings.ContainsRune("、，,；;\n", ch)
	}) {
		name := comparable(raw)
		if branchActualValue(raw) && !branchKnownTechnologyLabel(raw) &&
			!slices.Contains([]string{"移动应用", "移动应用软件", "app", "小程序"}, name) {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	return slices.Compact(names)
}
