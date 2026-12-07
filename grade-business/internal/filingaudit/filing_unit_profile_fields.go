package filingaudit

import (
	"slices"
	"strings"
)

const unitPostcodeField = "filing_unit_postcode"
const unitLeadIdentityField = "filing_unit_lead_identity"
const unitLeadResponsibilityField = "filing_unit_lead_responsibility"

// planFilingUnitProfileSubchecks 用途 登记表一04邮编及06负责人姓名和职务的可确认实填。
// 参数 doc 为带物理表结构的当批备案表。
// 返回值 有真实值格的回执。邮编与地址的匹配及分管职责仍需独立依据。
func planFilingUnitProfileSubchecks(doc Document) []AuditSubcheck {
	tables := filingSubcheckTables(doc, 1)
	if len(tables) != 1 || doc.AttachmentID == "" {
		return nil
	}
	table := tables[0]
	var postcode, lead [][]Evidence
	for _, row := range table.rows {
		for col := range row.Cells {
			cells := filingLabeledCells(row.Cells[col:], "04", []string{"邮政编码", "邮编"})
			if len(cells) != 0 {
				value := unitProfileAdjacentValue(doc, cells, table.table.page+1, 0)
				postcode = append(postcode, []Evidence{value})
				break
			}
		}
		cells := filingLabeledCells(row.Cells, "06", []string{"单位负责人"})
		if len(cells) != 0 {
			lead = append(lead, filingUnitLeadValues(doc, cells, table.table.page+1))
		}
	}
	var out []AuditSubcheck
	out = appendUnitProfileReceipt(out, doc, postcode, unitPostcodeField, "表一 04 邮政编码", "已填写邮政编码")
	return appendUnitProfileReceipt(out, doc, lead, unitLeadIdentityField, "表一 06 单位负责人姓名与职务", "已读取姓名及职务")
}

// filingUnitLeadValues 用途 读取单位负责人首行姓名和职务，避免跨通讯行或字段串用。
// 参数 doc 为备案表，cells 为从单位负责人题签开始的实体行，table 为实际物理表序号。
// 返回值 按姓名、职务顺序的实际填写凭据，未能唯一定位时为空。
func filingUnitLeadValues(doc Document, cells []filingFormCell, table int) []Evidence {
	if cells[0].Line < 0 || cells[0].Line >= len(doc.Lines) {
		return nil
	}
	owner := doc.Lines[cells[0].Line].Structure
	if owner == nil || owner.Table != table || owner.Row < 1 {
		return nil
	}
	var name, title []Evidence
	for i := 1; i < len(cells); i++ {
		switch comparable(cells[i].Text) {
		case "姓名":
			name = append(name, unitProfileAdjacentValue(doc, cells[i:], table, owner.Row))
		case "职务职称", "职务", "职称":
			title = append(title, unitProfileAdjacentValue(doc, cells[i:], table, owner.Row))
		}
	}
	if len(name) == 1 && len(title) == 1 {
		return []Evidence{name[0], title[0]}
	}
	return nil
}

// unitProfileAdjacentValue 用途 从同一 Word 实体行的相邻值格提取单一、完整的实际文字。
// 参数 doc 为原件，cells 从目标题签开始，table 为物理表，row 不为零时表示必须命中该行。
// 返回值 可定位且非空白的原文值格。跳行、合并错位或图片承载值时为空。
func unitProfileAdjacentValue(doc Document, cells []filingFormCell, table, row int) Evidence {
	if len(cells) < 2 || cells[0].Line < 0 || cells[0].Line >= len(doc.Lines) ||
		cells[1].End-cells[1].Line != 1 {
		return Evidence{}
	}
	label := doc.Lines[cells[0].Line].Structure
	if label == nil || label.Table != table || label.Row < 1 || label.Column < 1 ||
		(row != 0 && row != label.Row) {
		return Evidence{}
	}
	value := cells[1]
	if _, ok := verifiedUnitSelectionCell(doc, value, *label, label.Column+max(label.ColumnSpan, 1)); !ok {
		return Evidence{}
	}
	line := doc.Lines[value.Line]
	text := fieldText(line.Text)
	if len(line.WordImages) != 0 || !filled(text) || filingUnwrittenValue.MatchString(text) ||
		auditFieldLabels[comparable(text)] != "" {
		return Evidence{}
	}
	return filingLineEvidence(doc, line, text)
}

// appendUnitProfileReceipt 用途 仅为一个可定位的实际物理字段登记已核的实填状态。
// 参数 out、doc 为前序回执及原件，rows 为候选字段，key、title、message 为回执说明。
// 返回值 原有回执以及证据唯一时新增的实填回执。
func appendUnitProfileReceipt(out []AuditSubcheck, doc Document, rows [][]Evidence,
	key, title, message string,
) []AuditSubcheck {
	if len(rows) != 1 || len(rows[0]) == 0 || slices.ContainsFunc(rows[0], func(ref Evidence) bool {
		return !locatedFilingCountEvidence(ref) || strings.TrimSpace(ref.Quote) == ""
	}) {
		return out
	}
	check := plannedFieldSubcheck(doc, UnitInformationRuleID, key, title,
		evaluation{Notes: []string{title + message}, Evidence: rows[0]})
	setFieldOccurrence(&check, doc, rows[0][0].Location)
	return append(out, check)
}
