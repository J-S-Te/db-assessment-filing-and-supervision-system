package filingaudit

import (
	"slices"
	"strings"
)

type identityFieldSpec struct {
	field, number, key, title string
}

var identityFieldSpecs = [...]identityFieldSpec{
	{"unit", "01", "filing_unit_name", "表一 01 单位名称与名录"},
	{"credit", "02", "filing_unit_credit_code", "表一 02 统一社会信用代码与名录"},
	{"district_code", "05", "district_code", "表一 05 行政区划代码"},
	{"relation", "11", "filing_affiliation", "表一 11 隶属关系"},
}

type identityFieldReading struct {
	text     string
	evidence []Evidence
}

// planIdentitySubchecks 用途 为每份备案表登记单位字段及与定级报告结论表的对象名称核验。
// 参数 docs 为本批原件及材料范围，unit 为本批绑定的可信单位名录。
// 返回值 字段级已核、缺陷或待取证回执。
func planIdentitySubchecks(docs []Document, unit Unit) []AuditSubcheck {
	var forms, reports []Document
	for _, doc := range docs {
		switch doc.Kind {
		case form:
			forms = append(forms, doc)
		case report:
			reports = append(reports, doc)
		}
	}
	var plan []AuditSubcheck
	pairedReports := make(map[materialKey]bool)
	for _, doc := range forms {
		if item, found := industrySelectionSubcheck(doc); found {
			plan = append(plan, item)
		}
		if !identityWordMaterial(doc) {
			continue
		}
		recognized := recognizedIdentityForm(doc)
		if recognized {
			for _, spec := range identityFieldSpecs {
				outcome := evaluateIdentityField(doc, spec, unit)
				plan = append(plan, plannedFieldSubcheck(doc, UnitInformationRuleID, spec.key, spec.title, outcome))
			}
		}
		// 先按同批所有已分类原件配对，避免筛掉 PDF 或不可读原件后出现伪一一对应。
		paired := identityReportForForm(doc, forms, reports)
		if !identityWordMaterial(paired) {
			paired = Document{}
		}
		if recognized || identityReportAnchor(paired).Location != "" {
			plan = append(plan, identityNameSubcheck(doc, paired))
			if paired.Kind != "" {
				pairedReports[paired.materialKey()] = true
			}
		}
	}
	for _, doc := range reports {
		if identityWordMaterial(doc) && !pairedReports[doc.materialKey()] &&
			identityReportAnchor(doc).Location != "" {
			plan = append(plan, identityNameSubcheck(Document{}, doc))
		}
	}
	return plan
}

// identityWordMaterial 用途 确认字段台账适用可识别的 Word 材料。
// 参数 doc 为调用方登记的原件及现有 Word 解析结构。
// 返回值 原件扩展名或已提取的结构能确认 Word 时为真。
func identityWordMaterial(doc Document) bool {
	name := strings.ToLower(doc.FileName)
	return strings.HasSuffix(name, ".doc") || strings.HasSuffix(name, ".docx") ||
		slices.ContainsFunc(doc.Lines, func(line Line) bool { return line.FormRow != nil || line.Structure != nil })
}

// recognizedIdentityForm 用途 只对能辨明表一或表二的备案表登记其固定字段。
// 参数 doc 为已确认是 Word 的备案表原件。
// 返回值 有备案表物理结构或可靠目标字段标签时为真。
func recognizedIdentityForm(doc Document) bool {
	for _, line := range doc.Lines {
		if row := line.FormRow; row != nil && (row.Table == 1 || row.Table == 2) {
			return true
		}
		for _, spec := range identityFieldSpecs {
			if _, ok := identityInlineReading(doc, line, spec); ok {
				return true
			}
		}
	}
	return false
}

// evaluateIdentityField 用途 在同一份备案表中复用单位名录、区划和隶属关系的本地规则。
// 参数 doc 为备案表原件，spec 指定表一字段，unit 为可信名录。
// 返回值 只含本字段真实引文的本地结果。
func evaluateIdentityField(doc Document, spec identityFieldSpec, unit Unit) evaluation {
	readings := identityFieldReadings(doc, spec)
	var outcome evaluation
	for _, reading := range readings {
		outcome.addEvidence(reading.evidence...)
	}
	if len(readings) != 1 || readings[0].text == "" || len(outcome.Evidence) == 0 {
		outcome.Manual = append(outcome.Manual, "请核对"+spec.title+"的唯一可定位实填原文")
		return outcome
	}
	items := []value{{text: readings[0].text, source: outcome.Evidence[0]}}
	switch spec.field {
	case "unit":
		outcome.matchDirectory("单位名称", items, unit.Name, comparable)
	case "credit":
		outcome.matchDirectory("统一社会信用代码", items, unit.Code, codeValue)
	case "district_code":
		districtCodeCheck(&outcome, items)
	case "relation":
		affiliationCheck(&outcome, items)
	}
	if len(outcome.Failed) != 0 {
		outcome.findings = []reviewFinding{{
			Kind: "defect", Field: spec.key, Place: spec.title, Source: "local_rules",
			Text: strings.Join(outcome.Failed, "；"), Evidence: outcome.Evidence,
		}}
	}
	return outcome
}

// identityFieldReadings 用途 优先只从真实表一单元格取值，文字回退限于可辨的同段标签。
// 参数 doc 为已划分材料范围的备案表，spec 为待查栏位。
// 返回值 按原件顺序排列的独立读取项，已定位的空格也保留出处。
func identityFieldReadings(doc Document, spec identityFieldSpec) []identityFieldReading {
	var readings []identityFieldReading
	hasTable := false
	for _, line := range doc.Lines {
		row := line.FormRow
		if row == nil || row.Table != 1 {
			continue
		}
		hasTable = true
		for start, cell := range row.Cells {
			cells := filingLabeledCells(row.Cells[start:], spec.number, labels[spec.field])
			if len(cells) != 0 {
				readings = append(readings, identityRowReading(doc, spec, cells))
				break
			}
			if cell.Line >= 0 && cell.Line < len(doc.Lines) {
				if reading, ok := identityInlineReading(doc, doc.Lines[cell.Line], spec); ok {
					readings = append(readings, reading)
					break
				}
			}
		}
	}
	if hasTable {
		return readings
	}
	for _, line := range doc.Lines {
		if reading, ok := identityInlineReading(doc, line, spec); ok {
			readings = append(readings, reading)
		}
	}
	return readings
}

// identityInlineReading 用途 从一个真实段落读取明确标注的目标字段，保留未填写标签的位置。
// 参数 doc 为备案表，line 为待核原段，spec 为表一字段定义。
// 返回值 同段的实际原文及是否识别到目标字段，无法确认标签时为空。
func identityInlineReading(doc Document, line Line, spec identityFieldSpec) (identityFieldReading, bool) {
	if line.Location == "" {
		return identityFieldReading{}, false
	}
	actual := fieldText(line.Text)
	line.Text, _ = strings.CutPrefix(actual, spec.number)
	line.Text = strings.TrimSpace(line.Text)
	key, raw, _ := fieldAt([]Line{line}, 0, auditFieldLabels)
	if key == spec.field && filled(raw) {
		return identityFieldReading{text: raw, evidence: []Evidence{filingLineEvidence(doc, line, raw)}}, true
	}
	label := strings.TrimRight(line.Text, "：: \t")
	if key != spec.field && !slices.Contains(labels[spec.field], label) {
		return identityFieldReading{}, false
	}
	if spec.field == "unit" && line.Text == actual && !strings.ContainsAny(actual, "：:") {
		return identityFieldReading{}, false
	}
	return identityFieldReading{evidence: []Evidence{filingLineEvidence(doc, line, actual)}}, true
}

// identityRowReading 用途 读取实际标签右侧值格或同栏连续的隶属关系选项。
// 参数 doc 为真实备案表，spec 为栏目，cells 从已核对的标签格开始。
// 返回值 实际字段文字及所用原件段落，空格仅引用其原件标签。
func identityRowReading(doc Document, spec identityFieldSpec, cells []filingFormCell) identityFieldReading {
	var reading identityFieldReading
	if spec.field == "relation" {
		for _, cell := range cells[1:] {
			text, _, boundary := strings.Cut(fieldText(cell.Text), "单位类型")
			if match := filingAffiliationOption.FindStringIndex(strings.TrimSpace(text)); match == nil || match[0] != 0 {
				break
			}
			reading.text = strings.TrimSpace(reading.text + " " + text)
			reading.evidence = append(reading.evidence, filingLineEvidence(doc, Line{Location: cell.Location}, text))
			if boundary {
				break
			}
		}
	} else if len(cells) > 1 {
		text := fieldText(cells[1].Text)
		if filled(text) && auditFieldLabels[comparable(text)] == "" {
			reading.text = text
			reading.evidence = []Evidence{filingCellEvidence(doc, cells[1])}
		}
	}
	reading.evidence = slices.DeleteFunc(reading.evidence, func(ref Evidence) bool {
		return ref.Location == "" || ref.Quote == ""
	})
	if len(reading.evidence) == 0 {
		if ref := filingCellEvidence(doc, cells[0]); ref.Location != "" && ref.Quote != "" {
			reading.evidence = []Evidence{ref}
		}
		reading.text = ""
	}
	return reading
}

// identityReportForForm 用途 为名称回执关联唯一候选报告，优先使用与名称无关的对象编号。
// 参数 doc 为当前备案表，forms 和 reports 为本批全部已分类原件，含非 Word 或未读原件。
// 返回值 唯一可对应的报告。多件材料没有相同编号或候选重复时为空。
func identityReportForForm(doc Document, forms, reports []Document) Document {
	if len(forms) == 1 && len(reports) == 1 && !hasAmbiguousObjectNumbers([]Document{doc, reports[0]}) {
		return reports[0]
	}
	id := identityObjectNumber(doc)
	if id == "" {
		return Document{}
	}
	formCount := 0
	for _, candidate := range forms {
		if identityObjectNumber(candidate) == id {
			formCount++
		}
	}
	if formCount != 1 {
		return Document{}
	}
	var paired Document
	for _, candidate := range reports {
		if identityObjectNumber(candidate) != id {
			continue
		}
		if paired.Kind != "" {
			return Document{}
		}
		paired = candidate
	}
	return paired
}

// identityObjectNumber 用途 取可独立识别对象的唯一实填编号。
// 参数 doc 为备案表或定级报告原件。
// 返回值 编号缺失或歧义时为空，否则保留归一编号。
func identityObjectNumber(doc Document) string {
	numbers, _ := valuesFor(reportedLevelFields(doc)["object"], objectNumberValue)
	if len(numbers) != 1 {
		return ""
	}
	return numbers[0]
}

// identityReportAnchor 用途 确认报告 R14 结论表的真实名称列，即使实际值格没有可读文字也可登记。
// 参数 doc 为保有章节和表格位置的报告原件。
// 返回值 实填名称原文或已定位的同列名称表头。只有通用名称正文时为空。
func identityReportAnchor(doc Document) Evidence {
	if names := reportConclusionNames(doc); len(names) > 0 {
		return names[0].source
	}
	inConclusion := false
	for _, line := range doc.Lines {
		text := fieldText(line.Text)
		if cell := line.Structure; cell != nil && cell.Table != 0 {
			if inConclusion && comparable(text) == "定级对象名称" &&
				slices.ContainsFunc(doc.Lines, func(other Line) bool {
					pos := other.Structure
					if pos == nil || pos.Table != cell.Table || pos.Row != cell.Row {
						return false
					}
					key := protectionFieldKeys[comparable(fieldText(other.Text))]
					return key == "level" || key == "business_level" || key == "system_level"
				}) {
				return filingLineEvidence(doc, line, text)
			}
			continue
		}
		prefix := headingPrefix.FindString(text)
		if comparable(strings.TrimPrefix(text, prefix)) == reportConclusionTitle {
			inConclusion = true
		} else if strings.ContainsAny(prefix, "一二三四五六七八九十") {
			inConclusion = false
		}
	}
	return Evidence{}
}

// identityNameSubcheck 用途 核对表二 01 与报告 R14 的两个实填名称。
// 参数 formDoc 和 reportDoc 为拟配对的两份独立材料，未能定位的一侧为空。
// 返回值 保持两侧实际名称格出处的独立回执。
func identityNameSubcheck(formDoc, reportDoc Document) AuditSubcheck {
	title := "表二 01 与定级报告 R14 的定级对象名称"
	names, _ := filingTableTwoNames(formDoc)
	reportNames := reportConclusionNames(reportDoc)
	var outcome evaluation
	for _, field := range slices.Concat(names, reportNames) {
		outcome.addEvidence(field.source)
	}
	if len(reportNames) == 0 {
		if header := identityReportAnchor(reportDoc); header.Location != "" {
			outcome.addEvidence(header)
		}
	}
	scope := formDoc
	if scope.Kind == "" {
		scope = reportDoc
	}
	if len(names) != 1 || len(reportNames) != 1 ||
		names[0].source.Location == "" || reportNames[0].source.Location == "" {
		outcome.Manual = append(outcome.Manual, "缺少可定位且属于同一对象的备案表表二 01 或定级报告 R14 实填名称")
		return plannedFieldSubcheck(scope, SystemInformationRuleID, reportConclusionNameField, title, outcome)
	}
	finding := reviewFinding{
		Kind: "checked", Field: reportConclusionNameField, Code: "R14", Place: "R14 结论表",
		Source: "local_rules", Evidence: []Evidence{reportNames[0].source},
		Text: "待核对定级报告 R14 实填名称",
	}
	compareReportConclusionName(&finding, formDoc, reportDoc, comparable(reportNames[0].text))
	switch finding.Kind {
	case "checked":
		outcome.Notes = append(outcome.Notes, finding.Text)
	case "cross_defect":
		outcome.Failed = append(outcome.Failed, finding.Text)
		outcome.findings = append(outcome.findings, finding)
	default:
		outcome.Manual = append(outcome.Manual, finding.Text)
	}
	return plannedFieldSubcheck(scope, SystemInformationRuleID, reportConclusionNameField, title, outcome)
}
