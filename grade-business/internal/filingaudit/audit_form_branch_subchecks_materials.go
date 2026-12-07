package filingaudit

import (
	"slices"
	"strings"
)

type filingBranchObject struct {
	number, name string
	evidence     []Evidence
}

// planFilingMaterialsBranch 用途 按同对象表三03的等级判断表五适用性，再核对清单实际填写。
// 参数 doc、group、tables 为原件、当前物理表五及同份原件的候选表。
// 返回值 表五适用性与可安全登记的字段回执。
func planFilingMaterialsBranch(doc Document, group filingSubcheckRows, tables []filingSubcheckRows) []AuditSubcheck {
	grade, input, refs := filingMaterialsGrade(doc, group, tables)
	title := "表五适用性"
	outcome := evaluation{Evidence: refs}
	if grade == "" {
		outcome.Manual = []string{"请核对表五对象和同对象表三 03 实填等级"}
	} else {
		outcome.Notes = []string{"同对象表三 03 实填为" + protectionGradeLabel(grade)}
	}
	applicability := filingBranchCheck(doc, group, "assets", "materials_applicability", title, input, outcome)
	if grade != "" && grade < "3" && applicability.Status == "checked" {
		applicability.Status = "not_applicable"
		return []AuditSubcheck{applicability}
	}
	checks := []AuditSubcheck{applicability}
	for _, spec := range filingBranchMaterialRows {
		fields := planFilingChecklistBranch(doc, group, spec)
		if grade == "" {
			for i := range fields {
				if fields[i].Status == "issue_found" {
					fields[i].Status = "insufficient_evidence"
					fields[i].Message = fields[i].Title + "实际填写已读取，请先核对表五适用性"
					fields[i].finding = reviewFinding{}
				}
			}
		}
		checks = append(checks, fields...)
	}
	return checks
}

// filingMaterialsGrade 用途 只从唯一可归属表三读取当前表五对象的最终等级。
// 参数 doc、materials、tables 为原件、当前物理表五及同原件候选表。
// 返回值 唯一明确的等级、表五对象格的位置、归属与等级证据。
func filingMaterialsGrade(doc Document, materials filingSubcheckRows, tables []filingSubcheckRows) (string, filingBranchInput, []Evidence) {
	right := filingBranchObjectAt(doc, materials)
	input := filingBranchInput{target: doc.evidenceAt(materials.first, "")}
	if len(right.evidence) > 0 {
		input.target = right.evidence[0]
	}
	var matched []filingSubcheckRows
	var matchedRefs []Evidence
	var countLevel string
	for _, table := range tables {
		if table.table.number != 3 {
			continue
		}
		left := filingBranchObjectAt(doc, table)
		if compatibleFilingBranchObjects(left, right) &&
			(left.number != "" && left.number == right.number || left.name != "" && left.name == right.name) {
			matched = append(matched, table)
			matchedRefs = slices.Concat(right.evidence, left.evidence)
		}
	}
	if len(matched) == 0 {
		if table, refs, level := singleFilingGradingTable(doc, tables, right); level != "" {
			matched, matchedRefs = []filingSubcheckRows{table}, refs
			countLevel = level
		}
	}
	if len(matched) != 1 {
		return "", input, right.evidence
	}
	grade := branchFieldInput(doc, matched[0].rows, "定级对象安全保护等级|定级对象的安全保护等级")
	matchedRefs = append(matchedRefs, grade.label)
	if !grade.known {
		return "", input, matchedRefs
	}
	matchedRefs = append(matchedRefs, grade.evidence...)
	levels := branchSelectedOptions(grade.text, "第一级|第二级|第三级|第四级|第五级")
	var selected string
	if len(levels) == 1 {
		selected = levelValue(levels[0])
	}
	if len(levels) == 0 && branchActualValue(grade.text) && strings.HasSuffix(comparable(grade.text), "级") {
		selected = levelValue(grade.text)
	}
	if countLevel != "" && countLevel != selected {
		return "", input, matchedRefs
	}
	return selected, input, matchedRefs
}

// singleFilingGradingTable 用途 只在表一14声明一个对象且表二有可核对象时按单对象范围关联。
// 参数 doc、tables、right 为原件、候选物理表及当前表五已有的对象标识。
// 返回值 唯一可用的表三、单对象范围证据和表一实填的等级；关联不明确时等级为空。
func singleFilingGradingTable(doc Document, tables []filingSubcheckRows, right filingBranchObject) (filingSubcheckRows, []Evidence, string) {
	var objectTable, gradeTable filingSubcheckRows
	var materialTables int
	for _, table := range tables {
		switch table.table.number {
		case 2:
			if len(objectTable.rows) > 0 {
				return filingSubcheckRows{}, nil, ""
			}
			objectTable = table
		case 3:
			if len(gradeTable.rows) > 0 {
				return filingSubcheckRows{}, nil, ""
			}
			gradeTable = table
		case 5:
			materialTables++
		}
	}
	level, countRefs := filingCurrentCountGrade(doc)
	if level == "" || len(gradeTable.rows) == 0 || materialTables != 1 {
		return filingSubcheckRows{}, nil, ""
	}
	object := filingBranchObjectAt(doc, objectTable)
	grade := filingBranchObjectAt(doc, gradeTable)
	if len(object.evidence) == 0 || !compatibleFilingBranchObjects(object, right) ||
		!compatibleFilingBranchObjects(object, grade) || !compatibleFilingBranchObjects(grade, right) {
		return filingSubcheckRows{}, nil, ""
	}
	return gradeTable, slices.Concat(countRefs, object.evidence, grade.evidence, right.evidence), level
}

// filingBranchObjectAt 用途 从指定物理表获取可定位的对象编号或名称。
// 参数 doc、table 为原件及其一张物理表。
// 返回值 原件明确写出的对象标识，未知值留空。
func filingBranchObjectAt(doc Document, table filingSubcheckRows) filingBranchObject {
	if table.table.number == 2 {
		return filingTableTwoObjectAt(doc, table)
	}
	var object filingBranchObject
	number := branchFieldInput(doc, table.rows, strings.Join(labels["object"], "|"))
	if number.known && branchActualValue(number.text) {
		object.number = objectNumberValue(number.text)
		if object.number != "" {
			object.evidence = append(object.evidence, number.evidence...)
		}
	}
	name := branchFieldInput(doc, table.rows, strings.Join(labels["system"], "|"))
	if name.known && branchActualValue(name.text) {
		object.name = comparable(name.text)
		object.evidence = append(object.evidence, name.evidence...)
	}
	return object
}

// filingTableTwoObjectAt 用途 从当前物理表二读取并排或分行的对象名称和编号。
// 参数 doc 为原件，table 为同一张表内的可核物理行。
// 返回值 仅保留唯一实填的对象标识及对应的原件证据。
func filingTableTwoObjectAt(doc Document, table filingSubcheckRows) filingBranchObject {
	var names, numbers []value
	for _, row := range table.rows {
		if cells := filingTableTwoField(row.Cells, "01", filingTableTwoNameLabels); len(cells) >= 2 && filled(cells[1].Text) {
			names = append(names, value{cells[1].Text, filingCellEvidence(doc, cells[1])})
		}
		if cells := filingTableTwoField(row.Cells, "02", labels["object"]); len(cells) >= 2 {
			if raw, ok := filingObjectCellValue(cells[1:]); ok {
				numbers = append(numbers, value{raw, filingCellEvidence(doc, cells[1])})
			}
		}
	}
	knownNames, nameRefs := valuesFor(names, comparable)
	knownNumbers, numberRefs := valuesFor(numbers, objectNumberValue)
	var object filingBranchObject
	if len(knownNames) > 1 || len(knownNumbers) > 1 {
		return object
	}
	if len(knownNames) == 1 {
		object.name, object.evidence = knownNames[0], nameRefs
	}
	if len(knownNumbers) == 1 {
		object.number = knownNumbers[0]
		object.evidence = append(object.evidence, numberRefs...)
	}
	return object
}

// compatibleFilingBranchObjects 用途 排除两张表已明确写出不同的同类对象标识。
// 参数 left、right 为候选物理表中的可核对象编号或名称。
// 返回值 同类标识无明确冲突时为真，本返回值不独立证明同一对象。
func compatibleFilingBranchObjects(left, right filingBranchObject) bool {
	return (left.number == "" || right.number == "" || left.number == right.number) &&
		(left.name == "" || right.name == "" || left.name == right.name)
}
