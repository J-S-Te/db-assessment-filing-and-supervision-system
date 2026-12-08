package filingaudit

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
)

type filingProtectionPart struct {
	label         Evidence
	marks         []value
	plain         []value
	impacts       []protectionImpactChoice
	hasBoxes      bool
	labelsRead    int
	unknownChecks bool
}

var filingProtectionGradeMark = regexp.MustCompile(`[☑☒✓✔√]\s*(?:[0-9０-９]{2}\s*)?(第[一二三四五1-5]级)`)
var filingProtectionImpactMark = regexp.MustCompile(
	`[☑☒✓✔√]\s*(?:[0-9０-９]{1,2}\s*)?(?:仅\s*)?对\s*([^☑☒✓✔√□☐；;。]+?)\s*造成\s*(特别严重损害|严重损害|一般损害)`)
var filingProtectionFields = [...]string{"business_level", "system_level", "level"}

// inspectFilingProtectionLevels 用途 核对同一物理表三等级取高，并返回实填等级供跨材料比较。
// 参数 out 为本地核验结果，doc 为一份备案表原件。
// 返回值 按字段分组的原件等级和对象证据。多张表三只保留各表独立核验。
func inspectFilingProtectionLevels(out *evaluation, doc Document) map[string][]value {
	return protectionFieldsWithFilingChecks(doc, out)
}

// applyFilingTableProtectionFields 用途 用真实表三等级取代泛化文字取值，避免跨物理表拼接。
// 参数 doc、fields、out 为备案表、原文字段、可选的专项核验结果。
// 返回值 无。
func applyFilingTableProtectionFields(doc Document, fields map[string][]value, out *evaluation) {
	tables := filingSubcheckTables(doc, 3)
	if len(tables) == 0 {
		return
	}
	for _, key := range filingProtectionFields {
		delete(fields, key)
	}
	for _, table := range tables {
		parts := filingTableProtectionParts(doc, table)
		if out != nil {
			verifyFilingTableProtection(out, parts)
		}
		if len(tables) == 1 {
			for i, part := range parts {
				grade, evidence := part.grade()
				if grade != "" {
					fields[filingProtectionFields[i]] = []value{{grade, evidence}}
				}
			}
		}
	}
}

// filingTableProtectionParts 用途 读取同一表三内物理行的各实际等级和可定位的对应字段。
// 参数 doc、table 为当前原件及实际物理表三。
// 返回值 业务信息、系统服务、最终等级三个独立实填范围。
func filingTableProtectionParts(doc Document, table filingSubcheckRows) [3]filingProtectionPart {
	var parts [3]filingProtectionPart
	current := -1
	for _, row := range table.rows {
		for _, cell := range row.Cells {
			if next := filingProtectionPartIndex(cell.Text); next >= 0 {
				current = next
				parts[current].label = filingCellEvidence(doc, cell)
				parts[current].labelsRead++
				continue
			}
			if current >= 0 && containsOne(cell.Text, []string{"定级时间", "定级报告", "评审情况", "上级行业主管"}) {
				current = -1
			}
			if current >= 0 {
				parts[current].addCell(doc, cell)
			}
		}
	}
	return parts
}

// filingProtectionPartIndex 用途 识别备案表三的实际等级栏，保留业务、服务和最终三个口径。
// 参数 raw 为含原始栏名、可含栏号的独立单元格。
// 返回值 对应分项下标，无法定位时为负数。
func filingProtectionPartIndex(raw string) int {
	name := comparable(raw)
	for i, key := range filingProtectionFields {
		ordinal := fmt.Sprintf("0%d", i+1)
		nameWithoutPrefix := strings.TrimPrefix(strings.TrimPrefix(name, ordinal), "确定")
		for _, label := range labels[key] {
			if nameWithoutPrefix == comparable(label) {
				return i
			}
		}
	}
	return -1
}

// addCell 用途 读取与等级直接相连的实勾，并区别没有勾选控件的独立实填值。
// 参数 doc、cell 为已定位到对应等级栏的原件和物理单元格。
// 返回值 无。
func (part *filingProtectionPart) addCell(doc Document, cell filingFormCell) {
	part.hasBoxes = part.hasBoxes || strings.ContainsAny(cell.Text, "☑☒✓✔√□☐")
	grades := filingProtectionGradeMark.FindAllStringSubmatch(cell.Text, -1)
	for _, checked := range grades {
		grade := levelValue(checked[1])
		ref := filingDetailEvidence(doc, cell, checked[0])
		ref.Quote = evidenceQuote(checked[0])
		if grade != "" && ref.Location != "" {
			part.marks = append(part.marks, value{grade, ref})
		}
	}
	part.addImpactChoices(doc, cell, len(grades))
	if grade := levelValue(cell.Text); grade != "" {
		if ref := filingCellEvidence(doc, cell); ref.Location != "" {
			part.plain = append(part.plain, value{grade, ref})
		}
	}
}

// addImpactChoices 用途 读取当前栏的实勾客体和程度，并保留无法归类的实勾状态。
// 参数 doc、cell 为备案表原件和当前值格，gradeMarks 为该格已解析的实勾等级数量。
// 返回值 无。
func (part *filingProtectionPart) addImpactChoices(doc Document, cell filingFormCell, gradeMarks int) {
	marks := filingProtectionImpactMark.FindAllStringSubmatch(cell.Text, -1)
	part.unknownChecks = part.unknownChecks ||
		countFilingProtectionMarks(cell.Text) != gradeMarks+len(marks)
	for _, match := range marks {
		subject := protectionSubjectIndex(match[1])
		degree := slices.Index(protectionDegrees[:], match[2])
		if subject < 0 || degree < 0 {
			part.unknownChecks = true
			continue
		}
		ref := filingDetailEvidence(doc, cell, match[0])
		ref.Quote = evidenceQuote(match[0])
		part.impacts = append(part.impacts, protectionImpactChoice{subject, degree, ref})
	}
}

// countFilingProtectionMarks 用途 计算单元格中真正勾选的标记数量，检测未能识别的选项。
// 参数 text 为已保留实际勾选字形的值格原文。
// 返回值 实勾字形总数。
func countFilingProtectionMarks(text string) int {
	count := 0
	for _, mark := range "☑☒✓✔√" {
		count += strings.Count(text, string(mark))
	}
	return count
}

// grade 用途 获取该物理栏唯一有证据的实填等级，实际存在选择框时只使用勾选。
// 参数 无。
// 返回值 唯一等级和原件证据。无实勾或存在多个不同等级时为空。
func (part filingProtectionPart) grade() (string, Evidence) {
	if part.hasBoxes {
		return uniqueProtectionGrade(part.marks)
	}
	return uniqueProtectionGrade(part.plain)
}

// verifyFilingTableProtection 用途 分别确认同一物理表三 01、02、03 并复算最终等级。
// 参数 out、parts 为备案核验结果及同一表的三个实际等级范围。
// 返回值 无，任一分项不明确时保留待核。
func verifyFilingTableProtection(out *evaluation, parts [3]filingProtectionPart) {
	var grades [3]string
	for i, part := range parts {
		grade, ref := part.grade()
		grades[i] = grade
		if grade != "" {
			out.addEvidence(part.label, ref)
		} else if part.label.Location != "" {
			label := part.label.Quote
			out.Manual = append(out.Manual, "备案表表三"+label+"实填等级或实际勾选待核")
		}
	}
	if grades[0] == "" || grades[1] == "" || grades[2] == "" {
		return
	}
	higher := max(grades[0], grades[1])
	calculation := fmt.Sprintf("备案表表三 01 业务信息填%s、02 系统服务填%s，较高者为%s",
		protectionGradeLabel(grades[0]), protectionGradeLabel(grades[1]), protectionGradeLabel(higher))
	if grades[2] != higher {
		out.Failed = append(out.Failed, fmt.Sprintf("【前后不一致】备案表表三 03 定级对象安全保护等级填%s，%s",
			protectionGradeLabel(grades[2]), calculation))
		return
	}
	out.Notes = append(out.Notes, calculation+"，与 03 实填一致")
}
