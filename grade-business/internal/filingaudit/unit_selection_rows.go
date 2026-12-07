package filingaudit

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
)

type unitSelectionField struct {
	ordinal string
	labels  []string
	key     string
	field   string
	title   string
}

var unitTypeSelection = unitSelectionField{"12", []string{"单位类型", "单位类别"},
	"filing_unit_type_selection", "unit_type", "表一 12 单位类型"}
var unitIndustrySelection = unitSelectionField{"13", []string{"行业类别", "行业类型"},
	"filing_industry_selection", "industry_category", "表一 13 行业类别"}

var unitSelectionMark = regexp.MustCompile(`[☑☒✓✔√□☐]`)
var unitTypeOption = regexp.MustCompile(`^([☑☒✓✔√□☐])\s*([1-49１-４９])\s*(党委机关|政府机关|事业单位|企业|其他)`)
var unitIndustryOption = regexp.MustCompile(`^([☑☒✓✔√□☐])\s*([0-9０-９]{2,3})\s*([\p{Han}A-Za-z（）()·]+)`)

type unitSelectionRow struct {
	field      unitSelectionField
	heading    string
	valueLines []Line
	marks      []Evidence
	complete   bool
}

// planUnitSelectionSubchecks 用途 独立记录表一 12、13 的物理行勾选实填事实。
// 参数 docs 为本次预审所用的完整原件。
// 返回值 各物理表的字段回执，已另有行业多选缺陷的行由既有多选规则发布。
func planUnitSelectionSubchecks(docs []Document) []AuditSubcheck {
	var plan []AuditSubcheck
	for _, doc := range docs {
		if doc.Kind != form {
			continue
		}
		for _, table := range filingSubcheckTables(doc, 1) {
			for _, field := range []unitSelectionField{unitTypeSelection, unitIndustrySelection} {
				row := readUnitSelectionRow(doc, table, field)
				if row.heading == "" || (field.ordinal == "13" && row.complete && len(row.marks) > 1) {
					continue
				}
				plan = append(plan, unitSelectionSubcheck(doc, row))
			}
		}
	}
	return plan
}

// unitSelectionSubcheck 用途 仅将已读的选项数量和实填原文记作已核。
// 参数 doc 为同版备案表，row 为对应物理行及解析出的勾选。
// 返回值 字段回执，空白、缺段或符号不完整的行保留证据不足。
func unitSelectionSubcheck(doc Document, row unitSelectionRow) AuditSubcheck {
	title := row.field.title + "勾选实填"
	outcome := evaluation{Evidence: row.marks}
	if row.complete && len(row.marks) > 0 {
		outcome.Notes = []string{fmt.Sprintf("%s已核对完整选项，实际勾选%d项", row.field.title, len(row.marks))}
	} else {
		outcome.Manual = []string{row.field.title + "的实际勾选无法确认，请核对完整栏位"}
	}
	check := plannedFieldSubcheck(doc, UnitInformationRuleID, row.field.key, title, outcome)
	setFieldOccurrence(&check, doc, row.heading)
	if len(row.marks) > 0 {
		check.target = doc.evidenceAt(row.marks[0].Location, "")
	}
	return check
}

// readUnitSelectionRow 用途 从单张表的唯一字段行读取按原文定位的勾选。
// 参数 doc、table 为备案表及物理表，field 定义栏号和字段名称。
// 返回值 当前物理行、可核实的选项及整行是否可读。
func readUnitSelectionRow(doc Document, table filingSubcheckRows, field unitSelectionField) unitSelectionRow {
	result := unitSelectionRow{field: field}
	var cells []filingFormCell
	for _, row := range table.rows {
		if candidate := filingLabeledCells(row.Cells, field.ordinal, field.labels); len(candidate) != 0 {
			if len(cells) != 0 {
				return result
			}
			cells, result.heading = candidate, candidate[0].Location
		}
	}
	if len(cells) < 2 || doc.AttachmentID == "" || cells[0].Line < 0 || cells[0].Line >= len(doc.Lines) {
		return result
	}
	label := doc.Lines[cells[0].Line].Structure
	if label == nil || label.Table != table.table.page+1 || label.Row < 1 || label.Column < 1 {
		return result
	}
	result.valueLines = physicalUnitSelectionLines(doc, cells, *label)
	if len(result.valueLines) > 0 {
		result.marks, result.complete = parseUnitSelectionOptions(doc, field, result.valueLines)
	}
	return result
}

// physicalUnitSelectionLines 用途 校验值格的行列、段号连续性和原解析内容。
// 参数 doc 为原件，cells 为同一标签和实填格，label 为物理标题格的位置。
// 返回值 完整可回读的值格段落，无法确认行列边界时为空。
func physicalUnitSelectionLines(doc Document, cells []filingFormCell, label wordLocation) []Line {
	first := cells[1].Line
	end := cells[0].End
	column := label.Column + max(label.ColumnSpan, 1)
	for _, cell := range cells[1:] {
		span, ok := verifiedUnitSelectionCell(doc, cell, label, column)
		if !ok || cell.Line != end {
			return nil
		}
		end, column = cell.End, column+span
	}
	if end < len(doc.Lines) {
		next := doc.Lines[end].Structure
		if next != nil && next.Table == label.Table && next.Row == label.Row {
			return nil
		}
	}
	return doc.Lines[first:end]
}

// verifiedUnitSelectionCell 用途 核对单元格全部段落属于预期物理列且未漏段。
// 参数 doc、cell 为解析原件和值格，label 和 column 为预期行列。
// 返回值 本列宽度及范围和内容是否与原件解析一致。
func verifiedUnitSelectionCell(doc Document, cell filingFormCell, label wordLocation, column int) (int, bool) {
	if cell.Line < 0 || cell.Line >= cell.End || cell.End > len(doc.Lines) ||
		doc.Lines[cell.Line].Location != cell.Location {
		return 0, false
	}
	lines := doc.Lines[cell.Line:cell.End]
	first := originalWordAnchor(lines[0])
	if first.Paragraph < 1 {
		return 0, false
	}
	parts := make([]string, 0, len(lines))
	for i, line := range lines {
		actual := originalWordAnchor(line)
		if actual.Table != label.Table || actual.Row != label.Row || actual.Column != column ||
			actual.Paragraph != first.Paragraph+i {
			return 0, false
		}
		parts = append(parts, fieldText(line.Text))
	}
	return max(lines[0].Structure.ColumnSpan, 1),
		strings.Join(strings.Fields(strings.Join(parts, " ")), " ") ==
			strings.Join(strings.Fields(fieldText(cell.Text)), " ")
}

// parseUnitSelectionOptions 用途 按原件所在段解析编号与标记，忽略末尾其他项的说明。
// 参数 doc、field 与 lines 为同一物理栏的原件、字段和完整实填段落。
// 返回值 可定位的实际勾选与整组选项是否完整可读。
func parseUnitSelectionOptions(doc Document, field unitSelectionField, lines []Line) ([]Evidence, bool) {
	pattern := unitTypeOption
	if field.ordinal == "13" {
		pattern = unitIndustryOption
	}
	codes := make(map[string]bool)
	var selected []Evidence
	for i, line := range lines {
		if len(line.WordImages) != 0 {
			return selected, false
		}
		raw := fieldText(line.Text)
		for raw != "" {
			match := pattern.FindStringSubmatch(raw)
			if len(match) == 0 || codes[comparable(match[2])] {
				return selected, false
			}
			codes[comparable(match[2])] = true
			other := strings.HasPrefix(match[3], "其他") &&
				(field.ordinal == "12" && comparable(match[2]) == "9" ||
					field.ordinal == "13" && strings.TrimLeft(comparable(match[2]), "0") == "99")
			if match[1] != "□" && match[1] != "☐" {
				quote := match[0]
				if other {
					quote = strings.TrimSuffix(quote, match[3]) + "其他"
				}
				selected = append(selected, filingLineEvidence(doc, line, quote))
			}
			raw = strings.TrimSpace(raw[len(match[0]):])
			if other {
				// 说明文字不参与计数，但后续选项或图片会使栏位范围不明确。
				trailingOption := slices.ContainsFunc(lines[i+1:], func(next Line) bool {
					return len(next.WordImages) != 0 || pattern.MatchString(fieldText(next.Text))
				})
				return selected, !unitSelectionMark.MatchString(raw) && !trailingOption
			}
		}
	}
	return selected, len(codes) > 0
}
