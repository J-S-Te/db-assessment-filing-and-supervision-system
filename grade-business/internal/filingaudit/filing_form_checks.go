package filingaudit

import (
	"fmt"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"grade-business/internal/wordtext"
)

type filingFormRow struct {
	Table int
	Page  int
	Cells []filingFormCell
}

type filingFormCell struct {
	Text     string
	Line     int
	End      int
	Location string
}

// scopedFilingFormRow 用途为把原件单元格下标换成当前材料范围内的下标。
// 参数 row 为原件表格行，locations 为范围内的原始段号索引，lineCount 为范围的行数。
// 返回值 保留原始出处的独立行。无法完整归属时只保留普通正文。
func scopedFilingFormRow(row *filingFormRow, locations map[string]int, lineCount int) *filingFormRow {
	scoped := *row
	scoped.Cells = slices.Clone(row.Cells)
	for index := range scoped.Cells {
		cell := &scoped.Cells[index]
		start, found := locations[cell.Location]
		length := cell.End - cell.Line
		if !found || length < 0 || length > lineCount-start {
			return nil
		}
		cell.Line, cell.End = start, start+length
	}
	return &scoped
}

var tableSixTitle = regexp.MustCompile(`^\s*表六\s*[(（]\s*([0-9]+)\s*[/／]\s*([0-9]+)\s*[)）]\s*数据摸底调查表`)

const filingDataCaptionField = "filing_data_caption"
const filingDataCaptionRule = "表六按实际数据分类单元逐张编号，第一张（1/1）、第二张（2/1），以此类推。斜杠前是表六顺序号，斜杠后固定是 1，不表示总张数。不能从斜杠后的数字推断缺张。"

var selectedPersonalData = regexp.MustCompile(`[☑☒√✓]\s*[0-9]*\s*涉及(?:敏感个人信息|未成年人的?个人信息|一般个人信息)`)
var personalCountBlank = regexp.MustCompile(`[_＿]{2,}\s*万条`)
var personalCountValue = regexp.MustCompile(`[0-9０-９]+(?:[.．][0-9０-９]+)?\s*万条`)

// attachFilingFormRows 用途 保留表一数量、表二编号和表六字段的实际行列。
// 参数 lines、tables 为从同一 Word 原件解析的段落及顶层表格。
// 返回值 无，无法确认属于对应表时仍保留普通文字。
func attachFilingFormRows(lines []Line, tables []wordtext.Table) {
	for page, table := range tables {
		caption := comparable(table.Caption)
		var number int
		switch {
		case strings.HasPrefix(caption, "表一") && strings.Contains(caption, "单位基本情况"):
			number = 1
		case strings.HasPrefix(caption, "表二") && strings.Contains(caption, "定级对象情况"):
			number = 2
		case strings.HasPrefix(caption, "表六") && strings.Contains(caption, "数据摸底调查表"):
			number = 6
		default:
			continue
		}
		for _, row := range table.Rows {
			if len(row) == 0 || row[0].FirstParagraph >= len(lines) {
				continue
			}
			fields := make([]filingFormCell, 0, len(row))
			for _, cell := range row {
				field := filingFormCell{Text: maskPersonalData(cell.Text), Line: cell.Paragraph, End: cell.End}
				if cell.Paragraph < len(lines) {
					field.Location = lines[cell.Paragraph].Location
				}
				fields = append(fields, field)
			}
			lines[row[0].FirstParagraph].FormRow = &filingFormRow{Table: number, Page: page, Cells: fields}
		}
	}
}

// filingFormFinding 用途 复算当前规则对应的备案表字段。
// 参数 doc 为单份备案表原件，ruleID 为本次复算的正式规则编号。
// 返回值 本地核对发现及对应的原件依据。
func filingFormFinding(doc Document, ruleID string) evaluation {
	var result evaluation
	switch ruleID {
	case "object_number":
		inspectFilingCounts(doc, &result)
		var relation evaluation
		verifyFilingCountRelation(&relation, doc)
		if len(relation.Failed) > 0 {
			result.Failed = append(result.Failed, relation.Failed...)
			result.addEvidence(relation.Evidence...)
		}
		var number evaluation
		evaluateFilingNumber(&number, doc)
		if len(number.Failed) > 0 {
			result.Failed = append(result.Failed, number.Failed...)
			result.addEvidence(number.Evidence...)
		}
	case "carried_data":
		inspectFilingDataTables(doc, &result)
	case UnitInformationRuleID:
		fields := collect([]Document{doc})[form]
		districtCodeCheck(&result, fields["district_code"])
		affiliationCheck(&result, fields["relation"])
	case "classification_date":
		evaluateFilingFormDates(&result, []Document{doc})
	}
	return result
}

// inspectFilingCounts 按 Word 表一各字段块读取分级值，避免跨块拼接。
// 参数 doc、out 为本次备案表和数量规则的核对结果。
// 返回值 无，只对所有应有单元格都可解析的字段块判定矛盾。
func inspectFilingCounts(doc Document, out *evaluation) {
	for _, block := range filingCountBlocks(doc) {
		inspectCountBlock(doc, out, block)
	}
}

// inspectCountBlock 用途 按同一字段块的真实单元格核对固定值、各级合计和填报总数。
// 参数 doc、out、block 为原件、核验输出及表一 14 或 15 的物理字段块。
// 返回值 完整且一致的分项算式。已证实的冲突和具体待核位置记入 out。
func inspectCountBlock(doc Document, out *evaluation, block filingCountBlock) string {
	total, ref, hasTotal := filingPhysicalTotal(doc, block)
	if !hasTotal {
		cell := block.cells[min(1, len(block.cells)-1)]
		out.Manual = append(out.Manual, block.label+" 实填总数空白或不可读（"+
			filingCellEvidence(doc, cell).Location+"）")
		out.addEvidence(filingCellEvidence(doc, block.cells[0]))
	} else {
		out.addEvidence(ref)
	}
	counts := filingGradeCounts(doc, out, block)
	var defects []string
	if hasTotal && block.key == filingCurrentCount && total != 1 {
		defects = append(defects, filingCurrentCountWrong(total))
	}
	if !hasTotal || len(counts) != 6-block.minLevel {
		out.Failed = append(out.Failed, defects...)
		return ""
	}
	return publishFilingCountCalculation(out, block, counts, total, defects)
}

// publishFilingCountCalculation 用途 记录带级别的分项算式和实际总数，保留已有的固定值冲突。
// 参数 out、block、counts、total、defects 为核验输出、字段块、分项、实填总数和已证实的缺陷。
// 返回值 一致时的完整算式，发生冲突时在缺陷中保存该算式。
func publishFilingCountCalculation(out *evaluation, block filingCountBlock, counts map[int]int,
	total int, defects []string,
) string {
	labels := []string{"", "一", "二", "三", "四", "五"}
	var sum int
	terms := make([]string, 0, len(counts))
	for level := block.minLevel; level <= 5; level++ {
		count := counts[level]
		if count > math.MaxInt-sum {
			out.Failed = append(out.Failed, append(defects, block.label+" 各级数量之和超过可填写的总数")...)
			return ""
		}
		sum += count
		terms = append(terms, fmt.Sprintf("%s级 %d", labels[level], count))
	}
	note := fmt.Sprintf("%s：%s = %d，实填总数 %d", block.label, strings.Join(terms, " + "), sum, total)
	if sum != total {
		defects = append(defects, fmt.Sprintf("分级数量之和为 %d，与填报总数不一致", sum))
	}
	if len(defects) != 0 {
		out.Failed = append(out.Failed, note+"。"+strings.Join(defects, "；"))
		return ""
	}
	return note + "，一致"
}

// filingCurrentCountWrong 用途 说明表一 14 实填总数与固定值 1 的冲突。
// 参数 total 为从原件读取的本次备案对象总数。
// 返回值 能直接对应实填数量的缺陷说明。
func filingCurrentCountWrong(total int) string {
	return fmt.Sprintf("表一 14 本次备案的定级对象总数必须为 1，实填为 %d", total)
}

// checkUnstructuredCurrentCount 用途 在缺少物理表格时核对能明确定位的第 14 项固定总数。
// 参数 out、doc 为审核结果和当前备案表原件。
// 返回值 无。缺少唯一实填依据时由字段取证继续处理。
func checkUnstructuredCurrentCount(out *evaluation, doc Document) {
	if slices.ContainsFunc(filingCountBlocks(doc), func(block filingCountBlock) bool {
		return block.key == filingCurrentCount
	}) {
		return
	}
	fields := collect([]Document{doc})[form]
	values, refs := valuesFor(fields[filingCurrentCount], objectCountValue)
	if len(values) == 1 && values[0] != "1" {
		total, _ := strconv.Atoi(values[0])
		out.Failed = append(out.Failed, filingCurrentCountWrong(total))
		out.addEvidence(refs...)
	}
}

// filingGradeCounts 用途 从同一字段块读取各级标签后紧邻的数量，记录无法分配的空值。
// 参数 doc、out、block 为原件、核对输出和对应的数量字段块。
// 返回值 可确定归属的各级数量，缺失、重复和不可读值均不入算式。
func filingGradeCounts(doc Document, out *evaluation, block filingCountBlock) map[int]int {
	counts := make(map[int]int)
	seen := make(map[int]bool)
	for i := 2; i < len(block.cells); i++ {
		cell := block.cells[i]
		label := comparable(cell.Text)
		if !strings.HasSuffix(label, "定级对象数") {
			continue
		}
		level, err := strconv.Atoi(levelValue(strings.TrimSuffix(label, "定级对象数")))
		if err != nil || level < block.minLevel || level > 5 {
			continue
		}
		labelRef := filingCellEvidence(doc, cell)
		out.addEvidence(labelRef)
		if seen[level] {
			delete(counts, level)
			out.Manual = append(out.Manual, fmt.Sprintf("%s %s重复，待核对（%s）",
				block.label, label, labelRef.Location))
			continue
		}
		seen[level] = true
		amount, amountRef, readable := filingGradeCountCell(doc, block.cells, i, labelRef)
		if !readable {
			out.Manual = append(out.Manual, fmt.Sprintf("%s %s实填数量空白或不可读（%s）",
				block.label, label, amountRef.Location))
			continue
		}
		counts[level] = amount
		out.addEvidence(amountRef)
	}
	for level := block.minLevel; level <= 5; level++ {
		if !seen[level] {
			out.Manual = append(out.Manual, fmt.Sprintf("%s 第%d级未定位到对应数量格（%s）",
				block.label, level, filingCellEvidence(doc, block.cells[0]).Location))
		}
	}
	return counts
}

// filingGradeCountCell 用途 从实际级别标签的下一个物理单元格读取数字和位置。
// 参数 doc、cells、index、label 为原件、该字段单元格、标签下标和标签原文。
// 返回值 数量、所引用的格及是否可用于加总。没有值格时保留标签位置。
func filingGradeCountCell(doc Document, cells []filingFormCell, index int, label Evidence) (int, Evidence, bool) {
	if index+1 >= len(cells) || strings.HasSuffix(comparable(cells[index+1].Text), "定级对象数") {
		return 0, label, false
	}
	cell := cells[index+1]
	count, err := strconv.Atoi(objectCountValue(cell.Text))
	ref := filingCellEvidence(doc, cell)
	return count, ref, err == nil && ref.Location != ""
}

// inspectFilingDataTables 核对固定适用说明、实际表六张数和个人信息条数。
// 参数 doc、out 为实际表单与承载数据核对结果。
// 返回值 无，只记录可以从本份原件独立核实的问题。
func inspectFilingDataTables(doc Document, out *evaluation) {
	personal := make(map[int]Evidence)
	quantity := make(map[int]Evidence)
	for _, line := range doc.Lines {
		text := comparable(line.Text)
		if _, tail, found := strings.Cut(text, "表六为数据摸底调查表"); found &&
			strings.HasPrefix(tail, "由第三级及以上") {
			out.Failed = append(out.Failed, "备案表填表说明把表六适用范围写为第三级及以上，原始2025版模板为第二级及以上")
			out.addEvidence(filingLineEvidence(doc, line, textFromTableSix(line.Text)))
		}
		if row := line.FormRow; row != nil && row.Table == 6 && len(row.Cells) >= 2 {
			label, cell := comparable(row.Cells[0].Text), row.Cells[1]
			switch {
			case label == "个人信息涉及情况" && selectedPersonalData.MatchString(cell.Text):
				personal[row.Page] = filingCellEvidence(doc, cell)
			case label == "数据总量" && personalCountBlank.MatchString(cell.Text) &&
				!personalCountValue.MatchString(cell.Text):
				quantity[row.Page] = filingCellEvidence(doc, cell)
			}
		}
	}
	checkFilingDataCaptions(doc, out)
	for _, line := range doc.Lines {
		row := line.FormRow
		if row == nil || row.Table != 6 || len(row.Cells) == 0 || comparable(row.Cells[0].Text) != "数据总量" {
			continue
		}
		if selected, exists := personal[row.Page]; exists && quantity[row.Page].Quote != "" {
			out.Failed = append(out.Failed, "备案表表六勾选了涉及个人信息，数据总量的个人信息万条栏空白")
			out.addEvidence(selected, quantity[row.Page])
		}
	}
}

// checkFilingDataCaptions 用途 按实际表六先后顺序核对每张标题的 n/1 编号。
// 参数 doc、out 为备案表完整原件和承载数据核对结果。
// 返回值 检出的标题证据，表格与标题无法一一对应时为空。
func checkFilingDataCaptions(doc Document, out *evaluation) []Evidence {
	var pages []int
	var captions []Line
	for _, line := range doc.Lines {
		if tableSixTitle.MatchString(line.Text) {
			captions = append(captions, line)
		}
		if row := line.FormRow; row != nil && row.Table == 6 && !slices.Contains(pages, row.Page) {
			pages = append(pages, row.Page)
		}
	}
	if len(pages) == 0 || len(captions) != len(pages) {
		return nil
	}
	var refs []Evidence
	for index, line := range captions {
		match := tableSixTitle.FindStringSubmatch(line.Text)
		number, _ := strconv.Atoi(match[1])
		sheet := index + 1
		ref := filingLineEvidence(doc, line, line.Text)
		if number != sheet || match[2] != "1" {
			out.Failed = append(out.Failed,
				fmt.Sprintf("备案表表六第 %d 张标注（%s/%s），标题应为（%d/1）", sheet, match[1], match[2], sheet))
			out.addEvidence(ref)
		}
		refs = append(refs, ref)
	}
	return refs
}

// textFromTableSix 提取长段落中表六适用规则的可引用原文。
// 参数 text 为填表说明所在行。
// 返回值 包含表六适用条件的原文片段。
func textFromTableSix(text string) string {
	if i := strings.Index(text, "表六"); i >= 0 {
		return text[i:]
	}
	return text
}

// filingCellEvidence 用途 保存已核验单元格的实际出处。
// 参数 doc、cell 为表单及其物理单元格。
// 返回值 对应原文位置及脱敏摘录。
func filingCellEvidence(doc Document, cell filingFormCell) Evidence {
	if cell.Location != "" {
		return filingLineEvidence(doc, Line{Location: cell.Location}, cell.Text)
	}
	if cell.Line < 0 || cell.Line >= len(doc.Lines) {
		return Evidence{}
	}
	return filingLineEvidence(doc, doc.Lines[cell.Line], cell.Text)
}

// filingLineEvidence 保存备案表当前原文的位置及摘录。
// 参数 doc、line、text 为备案表、实际行和该行可引用的片段。
// 返回值 对应原件的真实证据。
func filingLineEvidence(doc Document, line Line, text string) Evidence {
	return doc.evidenceAt(line.Location, evidenceQuote(text))
}

// preserveFilingFormFindings 将程序能复算的表单问题保留在终审及本地结果。
// 参数 results、docs 为正式检查列表和实际原件。
// 返回值 无，已有明确问题与本次复算问题一起保留。
func preserveFilingFormFindings(results []Result, docs []Document) {
	for _, doc := range docs {
		if doc.Kind != form {
			continue
		}
		for index, current := range results {
			finding := filingFormFinding(doc, current.RuleID)
			if len(finding.Failed) == 0 {
				continue
			}
			verified := Result{RuleID: current.RuleID, Status: "fail",
				Message: strings.Join(finding.Failed, "。") + "。", Evidence: finding.Evidence}
			verified.findings = mergeReviewFindings(verified.findings, current.findings)
			if current.Status == "fail" {
				verified = mergeProvenIssues(verified, current)
				verified.CrossMaterial = current.CrossMaterial
			}
			results[index] = verified
		}
	}
}
