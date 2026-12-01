package filingaudit

import (
	"fmt"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"grade-business/internal/wordtext"
)

type filingFormRow struct {
	Table int
	Page  int
	Cells []filingFormCell
}

type filingFormCell struct {
	Text string
	Line int
}

var tableSixTitle = regexp.MustCompile(`^\s*表六\s*[(（]\s*([0-9]+)\s*/\s*([0-9]+)\s*[)）]\s*数据摸底调查表`)
var selectedPersonalData = regexp.MustCompile(`[☑☒√✓]\s*[0-9]*\s*涉及(?:敏感个人信息|未成年人的?个人信息|一般个人信息)`)
var personalCountBlank = regexp.MustCompile(`[_＿]{2,}\s*万条`)
var personalCountValue = regexp.MustCompile(`[0-9０-９]+(?:[.．][0-9０-９]+)?\s*万条`)

// attachFilingFormRows 保留表一数量块和表六字段的实际行列。
// 参数 lines、tables 为从同一 Word 原件解析的段落及顶层表格。
// 返回值 无，无法确认属于对应表时仍保留普通文字。
func attachFilingFormRows(lines []Line, tables []wordtext.Table) {
	for page, table := range tables {
		caption := comparable(table.Caption)
		var number int
		switch {
		case strings.HasPrefix(caption, "表一") && strings.Contains(caption, "单位基本情况"):
			number = 1
		case strings.HasPrefix(caption, "表六") && strings.Contains(caption, "数据摸底调查表"):
			number = 6
		default:
			continue
		}
		for _, row := range table.Rows {
			if len(row) == 0 || row[0].Paragraph >= len(lines) {
				continue
			}
			fields := make([]filingFormCell, 0, len(row))
			for _, cell := range row {
				fields = append(fields, filingFormCell{maskPersonalData(cell.Text), cell.Paragraph})
			}
			lines[row[0].Paragraph].FormRow = &filingFormRow{Table: number, Page: page, Cells: fields}
		}
	}
}

// filingFormFindings 用途 从可定位的原文核实区划代码位数、数量合计和表六要求。
// 参数 doc 为单份实际备案表。
// 返回值 按正式审核项归并的可确定问题。
func filingFormFindings(doc Document) map[string]evaluation {
	if doc.Kind != form {
		return nil
	}
	var counts, data, unit evaluation
	inspectFilingCounts(doc, &counts)
	inspectFilingDataTables(doc, &data)
	inspectDistrictCode(collect([]Document{doc})[form]["district_code"], &unit)
	return map[string]evaluation{"object_number": counts, "carried_data": data, "system_and_unit": unit}
}

const districtCodeLength = 6

// inspectDistrictCode 用途 核对表一 05 填报值是否为六位数字。
// 参数 values 为已提取的填报值，out 用于记录位数异常和原文位置。
// 返回值 无。
func inspectDistrictCode(values []value, out *evaluation) {
	requirement := fmt.Sprintf("表一 05 行政区划代码应填写 %d 位数字", districtCodeLength)
	for _, item := range values {
		digits := strings.Map(func(ch rune) rune {
			switch {
			case unicode.IsSpace(ch):
				return -1
			case ch >= '０' && ch <= '９':
				return ch - '０' + '0'
			default:
				return ch
			}
		}, item.text)
		var message string
		switch {
		case strings.IndexFunc(digits, func(ch rune) bool { return ch < '0' || ch > '9' }) >= 0:
			message = requirement + "，填报值含非数字字符"
		case len(digits) != districtCodeLength:
			message = fmt.Sprintf("%s，实际填写了 %d 位", requirement, len(digits))
		default:
			continue
		}
		if !slices.Contains(out.Failed, message) {
			out.Failed = append(out.Failed, message)
		}
		out.addEvidence(item.source)
	}
}

// inspectFilingCounts 按 Word 表一各字段块读取分级值，避免跨块拼接。
// 参数 doc、out 为本次备案表和数量规则的核对结果。
// 返回值 无，只对所有应有单元格都可解析的字段块判定矛盾。
func inspectFilingCounts(doc Document, out *evaluation) {
	var block []filingFormCell
	for _, line := range doc.Lines {
		row := line.FormRow
		if row == nil || row.Table != 1 || len(row.Cells) == 0 {
			continue
		}
		if row.Cells[0].Text != "" {
			inspectCountBlock(doc, out, block)
			block = nil
		}
		block = append(block, row.Cells...)
	}
	inspectCountBlock(doc, out, block)
}

// inspectCountBlock 检查一个表一 14 或 15 字段块的实际合计。
// 参数 doc、out、cells 为本表、核验结果及该块按物理顺序排列的单元格。
// 返回值 无，捕获合计错填或本次仅一对象时的唯一性错误。
func inspectCountBlock(doc Document, out *evaluation, cells []filingFormCell) {
	if len(cells) < 4 {
		return
	}
	label := comparable(cells[0].Text)
	var field string
	expected := 5
	switch label {
	case "本次备案的定级对象数量":
		field, expected = "表一 14", 4
	case "定级对象总数含本次备案":
		field = "表一 15"
	default:
		return
	}
	total, err := strconv.Atoi(objectCountValue(cells[1].Text))
	if err != nil {
		return
	}
	counts, refs := filingGradeCounts(doc, cells[2:], 6-expected)
	if len(counts) != expected {
		return
	}
	sum, ones := 0, 0
	for _, count := range counts {
		if count > math.MaxInt-sum {
			out.Failed = append(out.Failed, field+"各级数量之和超过可填写的总数")
			out.addEvidence(refs...)
			return
		}
		sum += count
		if count == 1 {
			ones++
		}
	}
	if sum != total || expected == 4 && total == 1 && ones != 1 {
		out.Failed = append(out.Failed, fmt.Sprintf("%s 分级数量之和为 %d，填报总数为 %d，请核对各级数量", field, sum, total))
		out.addEvidence(filingCellEvidence(doc, cells[1]))
		out.addEvidence(refs...)
	}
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
		if err != nil || level < minLevel {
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
	var captions []Line
	personal := make(map[int]Evidence)
	quantity := make(map[int]Evidence)
	for _, line := range doc.Lines {
		text := comparable(line.Text)
		if _, tail, found := strings.Cut(text, "表六为数据摸底调查表"); found &&
			strings.HasPrefix(tail, "由第三级及以上") {
			out.Failed = append(out.Failed, "备案表填表说明把表六适用范围写为第三级及以上，原始2025版模板为第二级及以上")
			out.addEvidence(filingLineEvidence(doc, line, textFromTableSix(line.Text)))
		}
		if tableSixTitle.MatchString(line.Text) {
			captions = append(captions, line)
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
	checkFilingDataCaptions(doc, captions, out)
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

// checkFilingDataCaptions 用结构化 Word 表六数量核对标题分子和分母。
// 参数 doc、captions、out 为备案表、实际标题和承载数据核对结果。
// 返回值 无，原件结构不完整时不推断缺张。
func checkFilingDataCaptions(doc Document, captions []Line, out *evaluation) {
	var pages []int
	for _, line := range doc.Lines {
		if row := line.FormRow; row != nil && row.Table == 6 && !slices.Contains(pages, row.Page) {
			pages = append(pages, row.Page)
		}
	}
	if len(pages) == 0 || len(captions) != len(pages) {
		return
	}
	seen := make(map[int]bool)
	for _, line := range captions {
		match := tableSixTitle.FindStringSubmatch(line.Text)
		number, _ := strconv.Atoi(match[1])
		total, _ := strconv.Atoi(match[2])
		if total != len(pages) || number < 1 || number > total || seen[number] {
			out.Failed = append(out.Failed, fmt.Sprintf("备案表表六标注 %s/%s，实际读到 %d 张，标题张数或编号不一致", match[1], match[2], len(pages)))
			out.addEvidence(filingLineEvidence(doc, line, line.Text))
		}
		seen[number] = true
	}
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

// filingCellEvidence 保存已核验单元格的实际出处。
// 参数 doc、cell 为表单及其物理单元格。
// 返回值 对应原文位置及脱敏摘录。
func filingCellEvidence(doc Document, cell filingFormCell) Evidence {
	if cell.Line < 0 || cell.Line >= len(doc.Lines) {
		return Evidence{}
	}
	return filingLineEvidence(doc, doc.Lines[cell.Line], cell.Text)
}

// filingLineEvidence 保存备案表当前原文的位置及摘录。
// 参数 doc、line、text 为备案表、实际行和该行可引用的片段。
// 返回值 对应原件的真实证据。
func filingLineEvidence(doc Document, line Line, text string) Evidence {
	return Evidence{AttachmentID: doc.AttachmentID, FileName: doc.FileName,
		Location: line.Location, Quote: evidenceQuote(text)}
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
