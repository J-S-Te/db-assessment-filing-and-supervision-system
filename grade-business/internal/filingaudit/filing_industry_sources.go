package filingaudit

import (
	"regexp"
	"slices"
	"strings"
)

var industryFieldHeading = regexp.MustCompile(`^\s*(?:13\s*[.．、]?\s*)?行业(?:类别|类型)(?:$|[：:\s☑☒✓✔√□☐])`)
var industryFieldEnd = regexp.MustCompile(`^\s*(?:1[45]\s*[.．、]?\s*(?:本次备案|已备案|累计|定级对象)|(?:本次备案|已备案|累计)(?:的)?定级对象|表[二三四五六七八九十])`)
var nextFilingTable = regexp.MustCompile(`^表[二三四五六七八九十]`)
var selectedOtherIndustry = regexp.MustCompile(`[☑☒✓✔√]\s*0?99\s*其他$`)
var otherIndustryOption = regexp.MustCompile(`([☑☒✓✔√□☐]\s*|^|[：: \t　]+)0?99\s*其他`)

type industryFieldRange struct {
	start, end int
	rowIndex   int
}

type industryOtherLocation struct {
	line, endOfOption int
}

// industryFieldRanges 用途 定位备案表表一行业字段的物理范围，旧版使用可确认的题头与下一字段。
// 参数 doc 为保留原始段落顺序的备案表。
// 返回值 不含无关字段的行业行范围和 Word 行结构下标。
func industryFieldRanges(doc Document) []industryFieldRange {
	if doc.Kind != form {
		return nil
	}
	var fields []industryFieldRange
	for i, line := range doc.Lines {
		row := line.FormRow
		if row == nil || row.Table != 1 {
			continue
		}
		cells := filingLabeledCells(row.Cells, "13", []string{"行业类别", "行业类型"})
		if len(cells) >= 2 {
			start := cells[1].Line
			end := min(cells[len(cells)-1].End, len(doc.Lines))
			if start >= 0 && start < end {
				fields = append(fields, industryFieldRange{start, end, i})
			}
		}
	}
	if len(fields) != 0 {
		return fields
	}
	return flatIndustryFieldRanges(doc)
}

// flatIndustryFieldRanges 用途 在旧 Word 和 PDF 文字层上限定表一 13 的原文范围。
// 参数 doc 为没有可用物理行业行的备案表。
// 返回值 由后续字段、表题或原件文字末尾结束的表一字段范围。
func flatIndustryFieldRanges(doc Document) []industryFieldRange {
	var fields []industryFieldRange
	inTableOne, heading := false, -1
	for i, line := range doc.Lines {
		text := fieldText(line.Text)
		caption := comparable(text)
		if strings.HasPrefix(caption, "表一") && strings.Contains(caption, "单位基本情况") {
			inTableOne, heading = true, -1
		}
		if !inTableOne {
			continue
		}
		if heading >= 0 && industryFieldEnd.MatchString(text) {
			fields = append(fields, industryFieldRange{heading, i, -1})
			heading = -1
		}
		if nextFilingTable.MatchString(caption) {
			inTableOne = false
		}
		if heading < 0 && industryFieldHeading.MatchString(text) {
			heading = i
		}
	}
	if heading >= 0 {
		fields = append(fields, industryFieldRange{heading, len(doc.Lines), -1})
	}
	return fields
}

// industryOtherInField 用途 定位末尾 099 或 99 其他选项与后面的独立说明。
// 参数 doc、field 为备案表和已经定位的行业字段范围。
// 返回值 原文行与选项结束位置，以及能否确认出现该选项。
func industryOtherInField(doc Document, field industryFieldRange) (industryOtherLocation, bool) {
	for i := field.start; i < field.end; i++ {
		text := doc.Lines[i].Text
		match := otherIndustryOption.FindStringIndex(text)
		if match != nil {
			return industryOtherLocation{i, match[1]}, true
		}
	}
	return industryOtherLocation{}, false
}

// suppressIndustryRemarksForModel 用途 生成可参加内容核对的原件副本，排除行业的仅留存说明。
// 参数 docs 为保存原文的当前批次，调用者仍可用它保存实填说明。
// 返回值 保持附件、材料范围和各段位置的核对副本。
func suppressIndustryRemarksForModel(docs []Document) []Document {
	sanitized := slices.Clone(docs)
	for i, doc := range sanitized {
		sanitized[i] = suppressIndustryRemarkForModel(doc)
	}
	return sanitized
}

// suppressIndustryRemarkForModel 用途 同步隐藏正文及物理单元格中“其他”的说明。
// 参数 doc 为待核对的单份材料，内容不会被修改。
// 返回值 保留勾选和原件坐标的核对副本。无说明时复用原件。
func suppressIndustryRemarkForModel(doc Document) Document {
	original := doc
	for _, field := range industryFieldRanges(original) {
		other, found := industryOtherInField(original, field)
		if !found {
			continue
		}
		doc.Lines = slices.Clone(doc.Lines)
		line := &doc.Lines[other.line]
		line.Text = line.Text[:other.endOfOption]
		for i := other.line + 1; i < field.end; i++ {
			doc.Lines[i].Text = ""
		}
		if field.rowIndex >= 0 {
			clearIndustryRemarkCells(doc.Lines, field.rowIndex, other.line)
		}
	}
	return doc
}

// clearIndustryRemarkCells 用途 保持行业行的结构化单元格与已筛选的段落一致。
// 参数 lines、rowIndex、first 为副本段落、该物理行的起点、含 99 选项的段落下标。
// 返回值 无。
func clearIndustryRemarkCells(lines []Line, rowIndex, first int) {
	row := *lines[rowIndex].FormRow
	row.Cells = slices.Clone(row.Cells)
	for i := 1; i < len(row.Cells); i++ {
		cell := &row.Cells[i]
		if cell.End <= first || cell.Line < 0 || cell.Line >= len(lines) {
			continue
		}
		paragraphs := make([]string, 0, min(cell.End, len(lines))-cell.Line)
		for _, line := range lines[cell.Line:min(cell.End, len(lines))] {
			paragraphs = append(paragraphs, line.Text)
		}
		cell.Text = strings.TrimSpace(strings.Join(paragraphs, " "))
	}
	lines[rowIndex].FormRow = &row
}
