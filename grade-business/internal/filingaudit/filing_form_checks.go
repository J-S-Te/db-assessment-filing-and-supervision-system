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
	// Legacy 标记该行由旧版 DOC 的文字层按栏名补出，没有 Word 物理单元格坐标。
	Legacy bool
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

const filingDataCaptionField = "filing_data_caption"
const filingDataCaptionRule = "表六按实际数据分类单元逐张编号，第一张（1/1）、第二张（2/1），以此类推。斜杠前是表六顺序号，斜杠后固定是 1，不表示总张数。不能从斜杠后的数字推断缺张。仅一张表六且表内完整实填时，双侧均空的默认页码按（1/1）核对。"

var selectedPersonalData = regexp.MustCompile(`[☑☒√✓✔]\s*[0-9０-９]*\s*涉及(?:敏感个人信息|未成年人的?个人信息|一般个人信息)`)
var personalCountBlank = regexp.MustCompile(`[_＿]{2,}\s*万条`)

// personalCountValue 匹配万条数量，数字写在占位线中间（如“√2__4___万条”）同样算实填。
var personalCountValue = regexp.MustCompile(`[0-9０-９]+(?:[.．][0-9０-９]+)?[_＿\s]*万条`)

// filingQuantityOrdinal 识别数字前的选项框标记，含勾选和未勾选的框。
var filingQuantityOrdinal = regexp.MustCompile(`[☑☒✓✔√□☐]$`)

// filingQuantityFilled 用途 确认数量栏在占位线内填有数字，而不是只带有勾选序号。
// 参数 text 为值格原文，pattern 为匹配“数字加单位”的规则。
// 返回值 存在不紧随选项框标记的数字及单位时为真。
func filingQuantityFilled(text string, pattern *regexp.Regexp) bool {
	return slices.ContainsFunc(pattern.FindAllStringIndex(text, -1), func(position []int) bool {
		return !filingQuantityOrdinal.MatchString(strings.TrimSpace(text[:position[0]]))
	})
}

// attachFilingFormRows 用途 保留可识别的备案表一至表六实际行列。
// 参数 lines、tables 为从同一 Word 原件解析的段落及顶层表格。
// 返回值 无，无法确认属于对应表时仍保留普通文字。
func attachFilingFormRows(lines []Line, tables []wordtext.Table) {
	captions := make(map[int]int)
	for _, caption := range filingFormCaptions(lines) {
		captions[caption.end] = caption.number
	}
	for page, table := range tables {
		if len(table.Rows) == 0 || len(table.Rows[0]) == 0 {
			continue
		}
		number := 0
		for index := table.Rows[0][0].FirstParagraph - 1; index >= 0; index-- {
			line := lines[index]
			if line.Structure != nil && line.Structure.Table != 0 {
				break
			}
			if fieldText(line.Text) != "" {
				number = captions[index]
				break
			}
		}
		if number == 0 {
			continue
		}
		for index, row := range table.Rows {
			if len(table.RepeatedHeaders) > 0 && table.RepeatedHeaders[index] ||
				len(row) == 0 || row[0].FirstParagraph >= len(lines) {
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
	case "protection_level":
		inspectFilingProtectionLevels(&result, doc)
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

// inspectCountBlock 用途 按同一字段块的真实单元格核对各级合计和填报总数。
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
	if !hasTotal || len(counts) != 6-block.minLevel {
		return ""
	}
	return publishFilingCountCalculation(out, block, counts, total)
}

// publishFilingCountCalculation 用途 记录带级别的分项算式和实际总数。
// 参数 out、block、counts、total、defects 为核验输出、字段块、分项和实填总数。
// 返回值 一致时的完整算式，发生冲突时在缺陷中保存该算式。
func publishFilingCountCalculation(out *evaluation, block filingCountBlock, counts map[int]int,
	total int,
) string {
	labels := []string{"", "一", "二", "三", "四", "五"}
	var sum int
	terms := make([]string, 0, len(counts))
	for level := block.minLevel; level <= 5; level++ {
		count := counts[level]
		if count > math.MaxInt-sum {
			out.Failed = append(out.Failed, block.label+" 各级数量之和超过可填写的总数")
			return ""
		}
		sum += count
		terms = append(terms, fmt.Sprintf("%s级 %d", labels[level], count))
	}
	note := fmt.Sprintf("%s：%s = %d，实填总数 %d", block.label, strings.Join(terms, " + "), sum, total)
	if sum != total {
		out.Failed = append(out.Failed, fmt.Sprintf("%s。分级数量之和为 %d，与填报总数不一致", note, sum))
		return ""
	}
	return note + "，一致"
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
	for _, line := range doc.Lines {
		text := comparable(line.Text)
		if _, tail, found := strings.Cut(text, "表六为数据摸底调查表"); found &&
			strings.HasPrefix(tail, "由第三级及以上") {
			out.Failed = append(out.Failed, "备案表填表说明把表六适用范围写为第三级及以上，原始2025版模板为第二级及以上")
			out.addEvidence(filingLineEvidence(doc, line, textFromTableSix(line.Text)))
		}
	}
	checkFilingDataCaptions(doc, out)
	for _, table := range filingSubcheckTables(doc, 6) {
		for _, check := range planDataFilingConditions(doc, table) {
			if check.Status == "issue_found" {
				out.Failed = append(out.Failed, check.Message)
				out.addEvidence(check.Evidence...)
			}
		}
	}
}

// checkFilingDataCaptions 用途 按实际表六顺序核对每张标题的编号，允许完整单表采用默认题签。
// 参数 doc、out 为备案表完整原件和承载数据核对结果。
// 返回值 检出的标题证据，表格与标题无法一一对应时为空。
func checkFilingDataCaptions(doc Document, out *evaluation) []Evidence {
	var pages []int
	for _, line := range doc.Lines {
		if row := line.FormRow; row != nil && row.Table == 6 && !slices.Contains(pages, row.Page) {
			pages = append(pages, row.Page)
		}
	}
	var captions []filingFormCaption
	for _, caption := range filingFormCaptions(doc.Lines) {
		if caption.number == 6 {
			captions = append(captions, caption)
		}
	}
	if len(pages) == 0 || len(captions) != len(pages) {
		return nil
	}
	if len(captions) == 1 {
		caption := captions[0]
		match := filingCaptionPage.FindStringSubmatch(caption.text)
		if len(match) == 3 && strings.TrimSpace(match[1]) == "" && strings.TrimSpace(match[2]) == "" &&
			completeSingleFilingDataTable(doc) {
			if ref := caption.pageEvidence(doc); ref.Location != "" {
				out.Notes = append(out.Notes, "表六仅有一张且表内已实填，标题按 1/1 核对")
				return []Evidence{ref}
			}
		}
	}
	var refs []Evidence
	for index, caption := range captions {
		if ref := checkFilingDataCaption(doc, caption, index+1, len(captions), out); ref.Location != "" {
			refs = append(refs, ref)
		}
	}
	return refs
}

// completeSingleFilingDataTable 用途 确认单张表六的必填栏均有内容，才能接受默认题签。
// 参数 doc 为含逻辑表格和段落坐标的备案表。
// 返回值 已确认只有一张表且完整实填时为真。
func completeSingleFilingDataTable(doc Document) bool {
	tables := filingSubcheckTables(doc, 6)
	if len(tables) != 1 || doc.UnreadableReason != "" {
		return false
	}
	table := tables[0]
	for _, labels := range [][]string{
		{"数据名称"}, {"拟定数据级别"}, {"数据类别"}, {"数据安全责任部门"}, {"数据安全负责人"},
		{"个人信息涉及情况"}, {"数据总量"}, {"数据月增长量", "月增长量"},
		{"数据来源"}, {"本单位内部数据流转", "单位间数据流转情况", "单位间数据流转"},
		{"与其他数据处理者的交互情况", "与其他数据处理者交互情况"},
		{"数据存储", "数据存储位置", "数据存储位置名称"},
	} {
		cell, ok := findFilingConditionCell(table, labels...)
		text := fieldText(cell.value.Text)
		if !ok || !filingConditionCellReadable(doc, cell.value) || !filled(text) ||
			filingTemplateLabel(text) || filingUnwrittenValue.MatchString(text) ||
			(strings.ContainsAny(text, "□☐") && !strings.ContainsAny(text, "☑☒✓✔√")) {
			return false
		}
		if slices.Contains(labels, "数据总量") && !filingQuantityFilled(text, filingGrowthQuantity) {
			return false
		}
	}
	return !slices.ContainsFunc(planDataFilingConditions(doc, table), func(check AuditSubcheck) bool {
		return check.Status != "checked"
	})
}

// checkFilingDataCaption 用途 核对一张表六已填的页码分量并分别记录空白项。
// 参数 doc、caption 为原件和当前题签，sheet、total 为实际张次和张数，out 为核对结果。
// 返回值 对应号码原文的证据，无法识别题签的页码格式时为空。
func checkFilingDataCaption(doc Document, caption filingFormCaption, sheet, total int, out *evaluation) Evidence {
	match := filingCaptionPage.FindStringSubmatch(caption.text)
	if len(match) != 3 {
		return Evidence{}
	}
	ref := caption.pageEvidence(doc)
	number, _ := strconv.Atoi(comparable(match[1]))
	denominator, _ := strconv.Atoi(comparable(match[2]))
	if match[1] == "" || match[2] == "" {
		out.Manual = append(out.Manual, fmt.Sprintf("备案表表六第 %d 张标题页码未填完整", sheet))
	}
	switch {
	case match[1] != "" && number != sheet || match[2] != "" && denominator != 1 && denominator != total:
		expected := fmt.Sprintf("（%d/1）", sheet)
		if total > 1 {
			expected = fmt.Sprintf("（%d/1）或（%d/%d）", sheet, sheet, total)
		}
		out.Failed = append(out.Failed,
			fmt.Sprintf("备案表表六第 %d 张标注（%s/%s），与同批 %d 张的编号不一致，应为%s",
				sheet, match[1], match[2], total, expected))
		out.addEvidence(ref)
	case number == sheet && denominator == total && total > 1:
		out.Notes = append(out.Notes, fmt.Sprintf("表六按同批总张数标注（%d/%d）", sheet, total))
	}
	return ref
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
