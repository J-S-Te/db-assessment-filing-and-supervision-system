package filingaudit

import (
	"fmt"
	"slices"
	"strings"
)

var protectionMatrixPairFields = [2]struct{ key, reportLabel, formLabel, code string }{
	{"compare_business_matrix_selection", "R09 表一", "表三 01", "R09"},
	{"compare_service_matrix_selection", "R13 表二", "表三 02", "R13"},
}

type protectionImpactChoice struct {
	subject, degree int
	ref             Evidence
}

type reportMatrixSelection struct {
	impact protectionImpactChoice
	axes   [2]Evidence
	grade  string
	x, y   int
}

// protectionMatrixAlignmentApplicable 用途 识别能够进入实勾与灰格核验范围的材料。
// 参数 formDoc、reportDoc 为本次备案表与报告候选。
// 返回值 任一原件已经识别出物理表三或报告定级矩阵时为真。
func protectionMatrixAlignmentApplicable(formDoc, reportDoc Document) bool {
	return slices.ContainsFunc(formDoc.Lines, func(line Line) bool {
		return line.FormRow != nil && line.FormRow.Table == 3 && !line.FormRow.Legacy &&
			line.Structure != nil && line.Structure.Table > 0
	}) || slices.ContainsFunc(reportDoc.Lines, func(line Line) bool {
		return line.Matrix != nil && matrixPhysicalTable(line) > 0
	})
}

// plannedProtectionMatrixPairs 用途 将报告两张矩阵与备案表两个实勾分项各自登记为本地核验回执。
// 参数 formDoc、reportDoc 为本次候选材料，object 为已有原件证明的同对象标识。
// 返回值 两个分项独立的回执，缺少配对依据或实填依据时为待核。
func plannedProtectionMatrixPairs(formDoc, reportDoc Document, object string) []AuditSubcheck {
	target := reportDoc
	if target.Kind != report {
		target = formDoc
	}
	outcomes := protectionMatrixPairOutcomes(formDoc, reportDoc, object)
	var checks []AuditSubcheck
	for i, field := range protectionMatrixPairFields {
		title := "定级报告 " + field.reportLabel + " 灰色选中格与备案表" + field.formLabel + "勾选"
		check := plannedFieldSubcheck(target, "protection_level", field.key, title, outcomes[i])
		if check.Status == "insufficient_evidence" && len(outcomes[i].Manual) != 0 {
			check.Message = outcomes[i].Manual[0]
		}
		checks = append(checks, check)
	}
	return checks
}

// protectionMatrixPairOutcomes 用途 逐项比较报告灰色单元格与同对象备案表的实际勾选。
// 参数 formDoc、reportDoc 为备案表和报告，object 为双方原件验证的共同对象。
// 返回值 表一对 01、表二对 02 的独立回执依据。
func protectionMatrixPairOutcomes(formDoc, reportDoc Document, object string) [2]evaluation {
	var outcomes [2]evaluation
	paired := object != "" && formDoc.Kind == form && reportDoc.Kind == report &&
		separateMaterialSources(formDoc.evidenceAt("", ""), reportDoc.evidenceAt("", "")) &&
		semanticSameObject(formDoc, reportDoc)
	if !paired {
		for i, field := range protectionMatrixPairFields {
			outcomes[i].Manual = []string{"请按同一定级对象核对定级报告 " + field.reportLabel +
				" 与备案表" + field.formLabel + "实际勾选"}
		}
		return outcomes
	}
	parts := filingMatrixAlignmentParts(formDoc)
	for i := range protectionMatrixPairFields {
		selected := reportGrayMatrixSelection(reportDoc, i+1)
		outcomes[i] = compareProtectionMatrixSelection(formDoc, parts[i], selected, i, object)
	}
	return outcomes
}

// filingMatrixAlignmentParts 用途 读取唯一物理表三，并核实该表显式写出的对象标识。
// 参数 doc 为已与报告配对的备案表。
// 返回值 同一物理表内的两项实勾候选及最终等级，无法唯一定位时返回空值。
func filingMatrixAlignmentParts(doc Document) [3]filingProtectionPart {
	tables := filingSubcheckTables(doc, 3)
	if len(tables) != 1 || slices.ContainsFunc(tables[0].rows, func(row *filingFormRow) bool {
		return row.Legacy
	}) {
		return [3]filingProtectionPart{}
	}
	fields := reportedLevelFields(doc)
	if names, known := filingTableTwoNames(doc); known {
		fields["system"] = names
	}
	var object filingBranchObject
	if names, _ := valuesFor(fields["system"], comparable); len(names) == 1 {
		object.name = names[0]
	}
	if numbers, _ := valuesFor(fields["object"], objectNumberValue); len(numbers) == 1 {
		object.number = numbers[0]
	}
	if !gradeTableMatchesObject(doc, tables[0], object) {
		return [3]filingProtectionPart{}
	}
	return filingTableProtectionParts(doc, tables[0])
}

// reportGrayMatrixSelection 用途 从同一报告矩阵中读取唯一实际灰色交叉格及其真实轴名。
// 参数 doc 为报告原件，table 为业务信息或系统服务矩阵的表号。
// 返回值 完整的实际客体、程度、等级和坐标；不能取证时等级为空。
func reportGrayMatrixSelection(doc Document, table int) reportMatrixSelection {
	selection := readMatrixSelection(doc, table)
	if selection.ambiguous {
		return reportMatrixSelection{}
	}
	var gray []int
	for _, index := range selection.grades {
		if grayMatrixFill(doc.Lines[index].Matrix.DirectFill) {
			gray = append(gray, index)
		}
	}
	if len(gray) != 1 {
		return reportMatrixSelection{}
	}
	line := doc.Lines[gray[0]]
	cell := line.Matrix
	ref := anchoredProtectionEvidence(doc, line, cell.ActualText)
	grade := levelValue(cell.ActualText)
	if grade == "" || ref.Location == "" || ref.WordAnchor.Table != matrixPhysicalTable(line) ||
		cell.X < 1 || cell.X > 3 || cell.Y < 1 || cell.Y > 3 {
		return reportMatrixSelection{}
	}
	axes := reportMatrixAxisEvidence(doc, cell, ref.WordAnchor.Table)
	subject := protectionSubjectIndex(axes[0].Quote)
	degree := slices.Index(protectionDegrees[:], comparable(axes[1].Quote))
	if subject < 0 || degree < 0 {
		return reportMatrixSelection{}
	}
	return reportMatrixSelection{protectionImpactChoice{subject, degree, ref}, axes, grade, cell.X, cell.Y}
}

// grayMatrixFill 用途 确认 Word 保存的是灰色纯色底纹。
// 参数 fill 为原件读取的 RGB 颜色。
// 返回值 三个颜色分量相同且介于黑白之间时为真。
func grayMatrixFill(fill string) bool {
	fill = strings.ToUpper(fill)
	return len(fill) == 6 && fill != "000000" && fill != "FFFFFF" &&
		strings.Trim(fill, "0123456789ABCDEF") == "" && fill[:2] == fill[2:4] && fill[:2] == fill[4:]
}

// reportMatrixAxisEvidence 用途 查找实际选中格同行和同列的客体、程度标题。
// 参数 doc、selected、physicalTable 为同一报告、交叉格和该格的物理表编号。
// 返回值 两个可独立定位的轴标题，物理格无法唯一定位时保留空值。
func reportMatrixAxisEvidence(doc Document, selected *matrixCell, physicalTable int) [2]Evidence {
	var axes [2]Evidence
	var count [2]int
	for _, line := range doc.Lines {
		cell := line.Matrix
		if cell == nil || cell.Table != selected.Table || matrixPhysicalTable(line) != physicalTable {
			continue
		}
		for i, coord := range [2][2]int{{0, selected.Y}, {selected.X, 0}} {
			if cell.X == coord[0] && cell.Y == coord[1] {
				count[i]++
				axes[i] = anchoredProtectionEvidence(doc, line, cell.ActualText)
			}
		}
	}
	for i, total := range count {
		if total != 1 || axes[i].WordAnchor.Table != physicalTable {
			axes[i] = Evidence{}
		}
	}
	return axes
}

// anchoredProtectionEvidence 用途 从真实原文建立可打开的 Word 段落和精确物理单元格证据。
// 参数 doc、line、text 为原件、所在段落和必须在同一段实际出现的引文。
// 返回值 可直接复核的单元格证据，文本或坐标不可靠时为空。
func anchoredProtectionEvidence(doc Document, line Line, text string) Evidence {
	quote := evidenceQuote(text)
	anchor := originalWordAnchor(line)
	if doc.AttachmentID == "" || anchor.Table < 1 || anchor.Row < 1 || anchor.Column < 1 ||
		quote == "" || !strings.Contains(evidenceQuote(line.Text), quote) {
		return Evidence{}
	}
	ref := doc.evidenceAt(line.Location, quote)
	ref.WordAnchor = anchor
	return ref
}

// filingMatrixOptionEvidence 用途 校验实勾文字的位置，并补齐物理单元格坐标。
// 参数 doc、ref 为实际表三及从栏目读取的勾选引文。
// 返回值 具有唯一原始段落归属的可打开证据，无法定位时为空。
func filingMatrixOptionEvidence(doc Document, ref Evidence) Evidence {
	if !gradeExplicitInOriginal(doc, ref) {
		return Evidence{}
	}
	for _, line := range doc.Lines {
		if line.Location == ref.Location {
			return anchoredProtectionEvidence(doc, line, ref.Quote)
		}
	}
	return Evidence{}
}

// compareProtectionMatrixSelection 用途 核对一组灰格三元组与表三对应分项实际勾选。
// 参数 formDoc、part 为备案表与该栏已读勾选，selected 为报告灰格，index 为对应分项，object 为共同对象。
// 返回值 有确定冲突、一致或可定位证据缺口的分项结论。
func compareProtectionMatrixSelection(formDoc Document, part filingProtectionPart,
	selected reportMatrixSelection, index int, object string,
) evaluation {
	field := protectionMatrixPairFields[index]
	var out evaluation
	var gaps []string
	if selected.grade == "" {
		gaps = append(gaps, "定级报告 "+field.reportLabel+" 的唯一灰色交叉格、实际轴名或物理坐标")
	} else {
		out.addEvidence(selected.impact.ref, selected.axes[0], selected.axes[1])
	}
	impacts, grade, filingRefs := filingMatrixActualChoices(formDoc, part)
	out.addEvidence(filingRefs...)
	if len(impacts) == 0 || grade == "" {
		gaps = append(gaps, "备案表"+field.formLabel+"的实际客体程度勾选、唯一勾选等级或物理坐标")
	}
	if len(gaps) != 0 {
		out.Manual = []string{"待核对" + strings.Join(gaps, "及")}
		return out
	}
	if len(impacts) == 1 && impactMatches(impacts[0], selected.impact) && grade == selected.grade {
		out.Notes = []string{"定级报告 " + field.reportLabel + " 灰色选中格与备案表" +
			field.formLabel + "的实际勾选一致"}
		return out
	}
	message := protectionMatrixConflict(field.reportLabel, field.formLabel, selected, impacts, grade, filingRefs)
	out.Failed = []string{message}
	out.findings = []reviewFinding{{Kind: "cross_defect", Field: field.key, CheckKey: field.key,
		Code: field.code, Subject: object, Source: "local_rules", Text: message, Evidence: out.Evidence}}
	return out
}

// filingMatrixActualChoices 用途 取得表三栏位中所有可证实的实勾组合及唯一实勾等级。
// 参数 doc、part 为备案表原件和已分栏的候选实勾。
// 返回值 去重的组合、等级及原件坐标；存在未能读取的实勾时只能返回部分证据。
func filingMatrixActualChoices(doc Document, part filingProtectionPart) ([]protectionImpactChoice, string, []Evidence) {
	var impacts []protectionImpactChoice
	var refs []Evidence
	complete := part.labelsRead == 1 && !part.unknownChecks
	for _, item := range part.impacts {
		item.ref = filingMatrixOptionEvidence(doc, item.ref)
		if item.ref.Location == "" {
			complete = false
			continue
		}
		if !slices.ContainsFunc(impacts, func(prior protectionImpactChoice) bool { return impactMatches(prior, item) }) {
			impacts = append(impacts, item)
			refs = append(refs, item.ref)
		}
	}
	var grade string
	if len(part.marks) == 1 {
		if ref := filingMatrixOptionEvidence(doc, part.marks[0].source); ref.Location != "" {
			grade = part.marks[0].text
			refs = append(refs, ref)
		}
	}
	if !complete {
		return nil, "", refs
	}
	return impacts, grade, refs
}

// impactMatches 用途 比较两个实际侵害组合是否同时具有相同客体和程度。
// 参数 first、second 为双方实际客体与程度。
// 返回值 两项均相同为真。
func impactMatches(first, second protectionImpactChoice) bool {
	return first.subject == second.subject && first.degree == second.degree
}

// protectionMatrixConflict 用途 描述双方实际三元组，并逐一标出客体程度值格与等级值格。
// 参数 reportLabel、formLabel 为双方模板栏名，selected、impacts、grade、filingRefs 为实际读值和出处。
// 返回值 可在原件按单元格复核的跨材料差异。
func protectionMatrixConflict(reportLabel, formLabel string, selected reportMatrixSelection,
	impacts []protectionImpactChoice, grade string, filingRefs []Evidence,
) string {
	var options []string
	for _, item := range impacts {
		options = append(options, protectionSubjects[item.subject]+"＋"+protectionDegrees[item.degree]+
			"（"+protectionWordCell(item.ref)+"）")
	}
	reportGrade := selected.impact.ref
	return fmt.Sprintf("【明确缺陷】定级报告 %s 灰色选中格（X=%d，Y=%d，%s）为%s＋%s＋%s，备案表%s实际勾选%s，等级为%s（%s），两份材料不一致",
		reportLabel, selected.x, selected.y, protectionWordCell(reportGrade),
		protectionSubjects[selected.impact.subject], protectionDegrees[selected.impact.degree], protectionGradeLabel(selected.grade),
		formLabel, strings.Join(options, "、"), protectionGradeLabel(grade), protectionWordCell(filingRefs[len(filingRefs)-1]))
}

// protectionWordCell 用途 将证据的原件位置表示为读者可直接定位的物理表格坐标。
// 参数 ref 为带有 Word 原件锚点的实际选中格或勾选项。
// 返回值 物理表序号、行号、列号的简明说明。
func protectionWordCell(ref Evidence) string {
	anchor := ref.WordAnchor
	return fmt.Sprintf("原件第%d张表第%d行第%d列", anchor.Table, anchor.Row, anchor.Column)
}
