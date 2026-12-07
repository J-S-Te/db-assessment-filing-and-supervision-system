package filingaudit

import (
	"fmt"
	"regexp"
	"strings"
)

type businessDataGrade struct {
	class string
	first Evidence
	last  Evidence
}

type businessDataFloor struct {
	level int
	facts businessDataGrade
	name  string
}

var namedBusinessDataGrade = regexp.MustCompile(
	`^([^，：:、；。]{2,60}?)(?:的数据(?:级别|等级)(?:为|[：:])|属于|归为|被划为|划为|列为|定为|为)(一般|重要|核心)数据$`)

var nonCurrentBusinessDataGrade = regexp.MustCompile(
	`历史|此前|曾经|拟定|拟将|可能|暂定|不是|不为|不属于|其他定级对象|可认定`)

// reportBusinessDataFloor 用途 用报告 R04 和 R06 同一具名数据的明确分级独立取业务信息等级下限。
// 参数 doc 为报告原件，facts 为可用于识别多对象歧义的等级结果。
// 返回值 可证实的最高下限及同一数据在两个小节的出处，没有可信对应时为零值。
func reportBusinessDataFloor(doc Document, facts reportProtection) businessDataFloor {
	if facts.multipleObjects {
		return businessDataFloor{}
	}
	carried, business := namedReportDataGrades(doc)
	var floor businessDataFloor
	for name, group := range carried {
		corresponding := business[name]
		if group.class == "" || corresponding.class != group.class {
			continue
		}
		level := map[string]int{"重要": 3, "核心": 4}[group.class]
		if level > floor.level || level > 0 && level == floor.level && name < floor.name {
			floor = businessDataFloor{level: level,
				facts: businessDataGrade{class: group.class, first: group.first, last: corresponding.first}, name: name}
		}
	}
	return floor
}

// namedReportDataGrades 用途 提取有小节范围和明确实际类别的数据分级声明。
// 参数 doc 为保留原始位置的同一定级报告。
// 返回值 承载数据、业务信息描述两节分开记录的具名类别。
func namedReportDataGrades(doc Document) (map[string]businessDataGrade, map[string]businessDataGrade) {
	carried, business := make(map[string]businessDataGrade), make(map[string]businessDataGrade)
	var grades map[string]businessDataGrade
	actual := actualProtectionLines(doc.Lines)
	for index, line := range doc.Lines {
		body := actual[index].Text
		if section, inline := reportDataHeading(line.Text); section != "" {
			grades = carried
			if section == reportBusinessInfo {
				grades = business
			}
			body = inline
		} else if endsReportDataSection(line.Text) {
			grades = nil
		}
		if grades == nil || body == "" || line.Location == "" {
			continue
		}
		for _, clause := range strings.FieldsFunc(body, func(r rune) bool {
			return strings.ContainsRune("，,；;。\n", r)
		}) {
			addReportNamedDataGrade(grades, doc, line, strings.TrimSpace(clause))
		}
	}
	return carried, business
}

// addReportNamedDataGrade 用途 在同一小节登记实际数据名称和等级。同名多级时取消其确定性。
// 参数 grades、doc、line、clause 为当前小节的登记表、报告、出处原行及候选原文。
// 返回值 无。
func addReportNamedDataGrade(grades map[string]businessDataGrade, doc Document, line Line, clause string) {
	if nonActualProtectionText.MatchString(clause) || nonCurrentBusinessDataGrade.MatchString(clause) {
		return
	}
	match := namedBusinessDataGrade.FindStringSubmatch(strings.Join(strings.Fields(clause), ""))
	if len(match) != 3 || !filled(match[1]) {
		return
	}
	name := comparable(match[1])
	if containsOne(name, []string{"其他系统", "另一系统", "其他单位"}) {
		return
	}
	if old, found := grades[name]; found {
		if old.class != match[2] {
			grades[name] = businessDataGrade{}
		}
		return
	}
	grades[name] = businessDataGrade{class: match[2], first: doc.evidenceAt(line.Location, evidenceQuote(clause))}
}

// checkBusinessDataFloor 用途 以两个小节核定的数据类别复算 R09 实填等级下限。
// 参数 out、doc、facts 为结论、原报告及其等级证据和已核实的下限。
// 返回值 无。
func checkBusinessDataFloor(out *evaluation, doc Document, facts reportProtection) {
	floor := facts.dataFloor
	if floor.level == 0 {
		return
	}
	grade, ok := unambiguousCriterion(facts.parts[0].grade)
	out.addEvidence(floor.facts.first, floor.facts.last)
	basis := fmt.Sprintf("定级报告 R04、R06 将“%s”列为%s数据，业务信息安全保护等级下限为%s",
		floor.name, floor.facts.class, levelLabel(floor.level))
	if !ok {
		out.Manual = append(out.Manual, basis+"，R09 实填业务信息安全保护等级待核")
		return
	}
	out.addEvidence(reportGradeValue(doc, grade).source)
	if grade.index < floor.level {
		out.Failed = append(out.Failed, "【明确缺陷】R09 实填"+levelLabel(grade.index)+"，低于下限。"+basis)
	}
}
