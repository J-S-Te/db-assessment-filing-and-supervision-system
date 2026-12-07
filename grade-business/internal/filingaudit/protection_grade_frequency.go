package filingaudit

import (
	"fmt"
	"slices"
	"strings"
)

const protectionGradeFrequencyRule = "同一对象、同一等级口径在定级报告全文出现不同实填等级时，按独立位置统计。出现次数最多且无并列的等级作为复核主值，指出其余值的实际位置。并列则保留冲突，交人工确认。只统计封面、正文、结论表和明确选中的矩阵等级，忽略未选格、模板示例、历史等级及其他对象。同一位置只记一次。业务信息、系统服务和最终等级分别统计，等级计算和规则下限仍单独核对。"

var reportGradeFields = [...]struct{ key, name string }{
	{"business_level", "业务信息安全保护等级"}, {"system_level", "系统服务安全保护等级"}, {"level", "最终安全保护等级"},
}

type gradeFrequency struct {
	positions []levelCriterion
	counts    [6]int
	leader    int
	conflict  bool
}

// reportGradeFrequency 用途 统计同一报告同一等级字段的明确实填位置。
// 参数 doc、facts 为本份原件及其等级原文，field 为分项或最终等级索引。
// 返回值 各实际等级次数、唯一主值及是否存在同口径冲突。
func reportGradeFrequency(doc Document, facts reportProtection, field int) gradeFrequency {
	if facts.multipleObjects {
		return gradeFrequency{}
	}
	positions := facts.final
	if field < 2 {
		positions = facts.parts[field].grade
		selected := readMatrixSelection(doc, field+1).grades
		if len(selected) == 1 {
			index := selected[0]
			cell := doc.Lines[index].Matrix
			if grade := levelValue(cell.ActualText); cell.X <= 3 && cell.Y <= 3 && grade != "" &&
				(field != 0 || !matrixGradeBeforeDataFloor(doc, cell, facts)) {
				positions = append(slices.Clone(positions), levelCriterion{int(grade[0] - '0'), index})
			}
		}
	}
	var tally gradeFrequency
	for _, position := range positions {
		if !slices.Contains(tally.positions, position) {
			tally.positions = append(tally.positions, position)
			tally.counts[position.index]++
		}
	}
	most, distinct := 0, 0
	for grade, count := range tally.counts {
		if count == 0 {
			continue
		}
		distinct++
		if count > most {
			tally.leader, most = grade, count
		} else if count == most {
			tally.leader = 0
		}
	}
	tally.conflict = distinct > 1
	return tally
}

// matrixGradeBeforeDataFloor 用途 区分实际底纹交叉值与按数据分类下限形成的实填业务信息等级。
// 参数 doc、cell、facts 为报告、实际选中格、业务信息论证及同范围核验出的下限。
// 返回值 下限确实提高了与正文相符的模板交叉值时为真。
func matrixGradeBeforeDataFloor(doc Document, cell *matrixCell, facts reportProtection) bool {
	if facts.dataFloor.level == 0 {
		return false
	}
	part := facts.parts[0]
	subject, degree, subjectOK, degreeOK := protectionPartCriteria(doc, part)
	grade, gradeOK := unambiguousCriterion(part.grade)
	return subjectOK && degreeOK && gradeOK && grade.index == facts.dataFloor.level &&
		cell.X == degree.index+1 && cell.Y == subject.index+1 &&
		protectionMatrix[subject.index][degree.index] < grade.index
}

// primaryReportGrade 用途 用同一等级的唯一高频值处理明确的报告内冲突。
// 参数 doc、values、tally 为原报告、已解析的正文等级和全文位置统计。
// 返回值 唯一主值及其原件位置，无法确认时保留空值。
func primaryReportGrade(doc Document, values []value, tally gradeFrequency) (string, Evidence) {
	if !tally.conflict {
		return uniqueProtectionGrade(values)
	}
	for _, position := range tally.positions {
		if position.index == tally.leader {
			return fmt.Sprint(tally.leader), reportGradeValue(doc, position).source
		}
	}
	return "", Evidence{}
}

// recordGradeFrequency 用途 把全文的主值及不同写法归入该等级的一条审核问题。
// 参数 out、doc 为本地审核结果及原件，tally、field 为实际次数及等级口径，start 为该口径的首条既有问题。
// 返回值 无。
func recordGradeFrequency(out *evaluation, doc Document, tally gradeFrequency, field string, start int) {
	if !tally.conflict {
		return
	}
	var counts, positions []string
	for grade, count := range tally.counts {
		if count > 0 {
			counts = append(counts, fmt.Sprintf("%s %d 处", levelLabel(grade), count))
		}
	}
	for _, position := range tally.positions {
		ref := reportGradeValue(doc, position).source
		out.addEvidence(ref)
		if tally.leader != position.index && len(positions) < 6 {
			positions = append(positions, ref.Location+"为"+levelLabel(position.index))
		}
	}
	message := "定级报告" + field + "在全文有不同实填值（" + strings.Join(counts, "、") + "）"
	if tally.leader != 0 {
		message += "，复核以" + levelLabel(tally.leader) + "为主，核对" + strings.Join(positions, "、")
	} else {
		message += "，出现次数并列，" + strings.Join(positions, "、") + "，请人工确认主值"
	}
	for i := start; i < len(out.Failed); i++ {
		if strings.HasPrefix(out.Failed[i], "【前后不一致】") {
			out.Failed[i] += "，" + message
			return
		}
	}
	out.Failed = append(out.Failed, "【前后不一致】"+message)
}
