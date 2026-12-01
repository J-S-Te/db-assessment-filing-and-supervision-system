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

// attachFilingFormRows 用途 保留表一数量、表二编号及表六字段的行列和段落范围。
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

// filingFormFindings 用途 复算备案表的单位信息、日期、数量和表六检查。
// 参数 doc 为单份备案表原件。
// 返回值 按正式审核项分组的本地核对事实。
func filingFormFindings(doc Document) map[string]evaluation {
	if doc.Kind != form {
		return nil
	}
	var counts, data, unit, dates evaluation
	fields := collect([]Document{doc})[form]
	inspectFilingCounts(doc, &counts)
	var relation evaluation
	verifyFilingCountRelation(&relation, doc)
	if len(relation.Failed) > 0 {
		counts.Failed = append(counts.Failed, relation.Failed...)
		counts.addEvidence(relation.Evidence...)
	}
	var number evaluation
	checkStructuredFilingNumbers(&number, doc)
	if len(number.Failed) > 0 {
		counts.Failed = append(counts.Failed, number.Failed...)
		counts.addEvidence(number.Evidence...)
	}
	inspectFilingDataTables(doc, &data)
	districtCodeCheck(&unit, fields["district_code"])
	affiliationCheck(&unit, fields["relation"])
	evaluateFilingFormDates(&dates, []Document{doc})
	return map[string]evaluation{
		"object_number": counts, "carried_data": data, "system_and_unit": unit, "classification_date": dates,
	}
}

// inspectFilingCounts 按 Word 表一各字段块读取分级值，避免跨块拼接。
// 参数 doc、out 为本次备案表和数量规则的核对结果。
// 返回值 无，只对所有应有单元格都可解析的字段块判定矛盾。
func inspectFilingCounts(doc Document, out *evaluation) {
	for _, block := range filingCountBlocks(doc) {
		inspectCountBlock(doc, out, block)
	}
}

// inspectCountBlock 检查一个表一 14 或 15 字段块的实际合计。
// 参数 doc、out、block 为本表、核验结果及一组按物理顺序排列的单元格。
// 返回值 确认完整时的分项算式，识别到差异时同时记录独立缺陷。
func inspectCountBlock(doc Document, out *evaluation, block filingCountBlock) string {
	cells := block.cells
	if len(cells) < 4 {
		return ""
	}
	total, err := strconv.Atoi(objectCountValue(cells[1].Text))
	if err != nil {
		return ""
	}
	counts, refs := filingGradeCounts(doc, cells[2:], block.minLevel)
	if len(counts) != 6-block.minLevel {
		return ""
	}
	sum := 0
	terms := make([]string, 0, len(counts))
	out.addEvidence(filingCellEvidence(doc, cells[1]))
	out.addEvidence(refs...)
	for level := block.minLevel; level <= 5; level++ {
		count := counts[level]
		if count > math.MaxInt-sum {
			out.Failed = append(out.Failed, block.label+" 各级数量之和超过可填写的总数")
			return ""
		}
		sum += count
		terms = append(terms, strconv.Itoa(count))
	}
	if sum != total {
		out.Failed = append(out.Failed, fmt.Sprintf("%s 分级数量之和为 %d，填报总数为 %d，请核对各级数量", block.label, sum, total))
		return ""
	}
	return fmt.Sprintf("%s 各级数量 %s = %d，与填报总数一致", block.label, strings.Join(terms, " + "), total)
}

// filingGradeCounts 读取级别标签后紧邻的数量单元格。
// 参数 doc、cells、minLevel 为实际备案表、字段块和该表允许的起始级别。
// 返回值 各级确切数值以及标签和数字的原文出处。
func filingGradeCounts(doc Document, cells []filingFormCell, minLevel int) (map[int]int, []Evidence) {
	counts := make(map[int]int)
	var refs []Evidence
	for i, cell := range cells[:len(cells)-1] {
		label := comparable(cell.Text)
		if !strings.HasSuffix(label, "定级对象数") {
			continue
		}
		level, err := strconv.Atoi(levelValue(strings.TrimSuffix(label, "定级对象数")))
		if err != nil || level < minLevel || level > 5 {
			return nil, nil
		}
		count, err := strconv.Atoi(objectCountValue(cells[i+1].Text))
		if _, duplicate := counts[level]; err != nil || duplicate {
			return nil, nil
		}
		counts[level] = count
		refs = append(refs, filingCellEvidence(doc, cell), filingCellEvidence(doc, cells[i+1]))
	}
	return counts, refs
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
		findings := filingFormFindings(doc)
		for index, current := range results {
			finding := findings[current.RuleID]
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
