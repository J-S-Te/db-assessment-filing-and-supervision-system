package filingaudit

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

const reportDataClassificationField = "report_data_classification"
const finalDataFloorField = "final_protection_data_floor"

const carriedGradeOptions = "一般数据|重要数据|核心数据|重要及以上数据"

type carriedDataClass uint8

const (
	carriedGeneral carriedDataClass = 1 << iota
	carriedImportant
	carriedCore
	carriedImportantOrHigher = carriedImportant | carriedCore
)

type carriedGradeReading struct {
	name  string
	class carriedDataClass
	ref   Evidence
}

var carriedGradeDeclaration = regexp.MustCompile(
	`^(.{1,130}?)(?:的?数据(?:级别|等级|分级)(?:为|[：:])|均(?:属于|划分为|划为|为)|` +
		`属于|属|归为|被划分为|划分为|被划为|划为|列为|定为|[：:]|为)\s*(一般数据|重要及以上数据|重要数据|核心数据)$`)
var carriedGradeField = regexp.MustCompile(`^数据(?:级别|等级|分级)\s*[：:]\s*(.+)$`)
var carriedGradeSubjectPrefix = regexp.MustCompile(
	`^(?:(?:本|该)?系统(?:实际)?(?:承载|处理|产生|管理)?的|所(?:承载|处理)的)\s*`)
var carriedGradeDescriptiveQualifier = regexp.MustCompile(`[（(](?:含|包含|包括|例如)[^（）()]+[）)]`)
var nonCurrentCarriedGrade = regexp.MustCompile(
	`(?:曾|以前|以往|历史|原先|此前|目前尚|拟将|拟认定|拟定为|未|不|无|仅举例|可能|建议|应当|或)` +
		`(?:含有|认定|涉及|作为|属于|属|划分为|划为|列为|为|有|[，,：:]|$)|` +
		`(?:历史上|曾经|原分类|此前|其他系统|其它系统|其他对象|另一系统|其他单位|` +
		`拟定|可能|暂定|建议|不属于|未认定|待认定|不认定)`)

// dataClass 用途 将实填数据级别及模板中的合并选项映射到其覆盖的类别。
// 参数 label 为报告实际结论或表六选中值的完整文字。
// 返回值 数据类别范围，未知或不完整时为零。
func dataClass(label string) carriedDataClass {
	switch comparable(label) {
	case "一般数据":
		return carriedGeneral
	case "重要数据":
		return carriedImportant
	case "核心数据":
		return carriedCore
	case "重要及以上数据":
		return carriedImportantOrHigher
	default:
		return 0
	}
}

// label 用途 给出原件级别选项的统一显示文字。
// 参数 无，接收者为已验证类别范围。
// 返回值 原件采用的等级口径，未知时为空。
func (class carriedDataClass) label() string {
	switch class {
	case carriedGeneral:
		return "一般数据"
	case carriedImportant:
		return "重要数据"
	case carriedCore:
		return "核心数据"
	case carriedImportantOrHigher:
		return "重要及以上数据"
	default:
		return ""
	}
}

// carriedGradeScope 用途 统一同一明确的数据名称或完整名单的书写差异。
// 参数 raw 为实填表六名称或报告正向分级的主语。
// 返回值 可作交叉比较的数据名称集合，无法确定范围时为空。
func carriedGradeScope(raw string) string {
	raw = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(raw), "其中"))
	raw = strings.Trim(carriedGradeSubjectPrefix.ReplaceAllString(raw, ""), " \t“”\"")
	raw = carriedGradeDescriptiveQualifier.ReplaceAllString(raw, "")
	if strings.ContainsAny(raw, "（）()") {
		return ""
	}
	names := carriedDataNames(raw)
	if len(names) == 0 || slices.ContainsFunc(names, func(name string) bool {
		return !filingInventoryName(name) || strings.HasSuffix(name, "等数据") ||
			slices.Contains([]string{"数据", "本系统数据", "全部数据", "上述数据", "所有数据", "承载数据", "业务数据"}, name)
	}) {
		return ""
	}
	return strings.Join(names, "、")
}

// reportCarriedGradeReadings 用途 在 R04 实际段落中提取当前正向承载数据分级及原文。
// 参数 doc 为当前报告原件及可定位段落。
// 返回值 按原件顺序排列的数据类别声明，示例、否定及未明确的推定不纳入。
func reportCarriedGradeReadings(doc Document) []carriedGradeReading {
	var result []carriedGradeReading
	actual := actualProtectionLines(doc.Lines)
	for i, section := range semanticSectionCodes(doc) {
		if section != reportCarriedData || actual[i].Text == "" || doc.Lines[i].Matrix != nil {
			continue
		}
		line, body := doc.Lines[i], actual[i].Text
		if heading, inline := reportDataHeading(body); heading == reportCarriedData {
			body = inline
		}
		body = strings.TrimLeft(strings.TrimPrefix(body, "R04-05"), " \t　：:")
		for _, clause := range auditFactClauses(body) {
			if item, ok := reportCarriedGradeClause(doc, line, clause); ok {
				result = append(result, item)
			}
		}
	}
	return result
}

// reportCarriedGradeClause 用途 核实单个分句是否对实际承载数据作了明确的正向分级。
// 参数 doc、line 为原件与段落，clause 为其可连续引用的实填分句。
// 返回值 数据分级及坐标，缺少实际分级时为假。
func reportCarriedGradeClause(doc Document, line Line, clause string) (carriedGradeReading, bool) {
	if nonActualProtectionText.MatchString(clause) || nonCurrentCarriedGrade.MatchString(clause) {
		return carriedGradeReading{}, false
	}
	var name, label string
	if field := carriedGradeField.FindStringSubmatch(clause); field != nil {
		label = field[1]
	} else if match := carriedGradeDeclaration.FindStringSubmatch(clause); match != nil {
		name, label = carriedGradeScope(strings.TrimSpace(match[1])), match[2]
	}
	class := dataClass(label)
	if class == 0 {
		return carriedGradeReading{}, false
	}
	ref, ok := semanticOriginalAnchor(doc, doc.evidenceAt(line.Location, evidenceQuote(maskPersonalData(clause))))
	return carriedGradeReading{name, class, ref}, ok
}

// formCarriedGradeReadings 用途 读取各张物理表六已实际选定或明确实填的拟定数据级别。
// 参数 doc 为备案表原件及其可追踪到的物理或旧版逻辑单元格。
// 返回值 有实值坐标的数据分级，一张表六内多个选中级别保持待核。
func formCarriedGradeReadings(doc Document) []carriedGradeReading {
	var grades []carriedGradeReading
	for _, table := range filingSubcheckTables(doc, 6) {
		input := branchFieldInput(doc, table.rows, "拟定数据级别|数据级别")
		if !input.known {
			continue
		}
		class := dataClass(input.text)
		if selected := branchSelectedOptions(input.text, carriedGradeOptions); len(selected) == 1 {
			class = dataClass(selected[0])
		}
		if class == 0 {
			continue
		}
		name, known := filingTableSixData(doc, table)
		if !known {
			name.text = carriedDataNameInput(doc, table).text
		}
		for _, ref := range input.evidence {
			if anchor, ok := semanticOriginalAnchor(doc, ref); ok && strings.Contains(comparable(ref.Quote), class.label()) {
				grades = append(grades, carriedGradeReading{carriedGradeScope(name.text), class, anchor})
				break
			}
		}
	}
	return grades
}

// uniqueCarriedGradeScopes 用途 合并同范围的兼容级别，排除材料内部互相冲突的多种实填等级。
// 参数 items 为一份材料的实际数据分级读取结果。
// 返回值 每个明确数据名称组合可确认的等级及代表原句。
func uniqueCarriedGradeScopes(items []carriedGradeReading) map[string]carriedGradeReading {
	grades := make(map[string]carriedGradeReading)
	for _, item := range items {
		if prior, present := grades[item.name]; present {
			combined := prior.class & item.class
			if combined == prior.class {
				continue
			}
			item.class = combined
		}
		grades[item.name] = item
	}
	return grades
}

// carriedGradeCrossFindings 用途 复算同对象同数据口径下两份材料的实填级别冲突。
// 参数 filing、doc 为当前备案表和定级报告原件。
// 返回值 依据两侧实际类别重建的双边缺陷，不具备对应关系时返回空。
func carriedGradeCrossFindings(filing, doc Document) []reviewFinding {
	if filing.Kind != form || doc.Kind != report || !sameDateComparisonObject(filing, doc) ||
		!separateMaterialSources(filing.evidenceAt("", ""), doc.evidenceAt("", "")) {
		return nil
	}
	first := formCarriedGradeReadings(filing)
	left := uniqueCarriedGradeScopes(first)
	right := uniqueCarriedGradeScopes(reportCarriedGradeReadings(doc))
	var findings []reviewFinding
	for _, reading := range first {
		a, b := left[reading.name], right[reading.name]
		if reading.name == "" || a.class == 0 || b.class == 0 || a.class&b.class != 0 {
			continue
		}
		delete(left, reading.name)
		text := fmt.Sprintf("备案表表六 02 将“%s”列为%s，定级报告 R04 列为%s，两处数据级别不一致",
			reading.name, a.class.label(), b.class.label())
		findings = append(findings, reviewFinding{Kind: "cross_defect", FindingType: "mismatch", Code: "R04",
			Field: reportDataClassificationField, CheckKey: "filing_report_data_pair", Subject: reading.name,
			Expected: b.class.label(), Actual: a.class.label(), Text: text, Source: "local_rules", Evidence: []Evidence{a.ref, b.ref}})
	}
	return findings
}

// localCarriedGradeConflicts 用途 对当前批次已有唯一对应关系的两份材料发布数据分类冲突。
// 参数 docs 为所有独立主件，可能包含多个定级对象。
// 返回值 按对象原件顺序排列的可证实双边数据分级缺陷。
func localCarriedGradeConflicts(docs []Document) []reviewFinding {
	forms, reports := splitFormReports(docs)
	var findings []reviewFinding
	for _, filing := range forms {
		doc := semanticPairedReport(filing, forms, reports)
		if len(forms) == 1 && len(reports) == 1 {
			doc = reports[0]
		}
		findings = append(findings, carriedGradeCrossFindings(filing, doc)...)
	}
	return findings
}

type carriedFloorMaterial struct {
	level    int
	grade    Evidence
	readings []carriedGradeReading
}

// carriedFinalGradeFindings 用途 根据同对象一侧确认的数据分类及任一侧的实填最终等级核对预审下限。
// 参数 docs 为本次审核读取的附件及其物理拆分范围。
// 返回值 有可核原文的等级下限缺陷，跨材料证据只允许来自已配对的同一个对象。
func carriedFinalGradeFindings(docs []Document) []reviewFinding {
	forms, reports := splitFormReports(docs)
	materials := make(map[materialKey]carriedFloorMaterial)
	for _, doc := range docs {
		materials[doc.materialKey()] = readCarriedFloorMaterial(doc)
	}
	peers := make(map[materialKey]Document)
	for _, filing := range forms {
		design := semanticPairedReport(filing, forms, reports)
		if len(forms) == 1 && len(reports) == 1 && sameDateComparisonObject(filing, reports[0]) &&
			separateMaterialSources(filing.evidenceAt("", ""), reports[0].evidenceAt("", "")) {
			design = reports[0]
		}
		if design.Kind == report {
			peers[filing.materialKey()] = design
			peers[design.materialKey()] = filing
		}
	}

	var findings []reviewFinding
	for _, doc := range docs {
		material := materials[doc.materialKey()]
		peer := peers[doc.materialKey()]
		other := materials[peer.materialKey()]
		if item := carriedFloorFindingFor(doc.Kind, doc.Kind, material, material); item.Kind != "" {
			findings = append(findings, item)
		} else if item := carriedFloorFindingFor(doc.Kind, peer.Kind, material, other); item.Kind != "" {
			findings = append(findings, item)
		}
	}
	return findings
}

// readCarriedFloorMaterial 用途 提取单一对象范围内，能回到原件的数据分级和最终等级。
// 参数 doc 为一份备案表或报告的已解析范围。
// 返回值 可用于确定性等级下限计算的实填值及坐标。
func readCarriedFloorMaterial(doc Document) carriedFloorMaterial {
	if doc.UnreadableReason != "" || semanticSingleObject(doc).unresolved {
		return carriedFloorMaterial{}
	}
	fields := reportedLevelFields(doc)
	counts, _ := valuesFor(fields["current_count"], objectCountValue)
	if len(counts) > 1 || len(counts) == 1 && counts[0] != "1" {
		return carriedFloorMaterial{}
	}
	var result carriedFloorMaterial
	var grade string
	var gradeRef Evidence
	switch doc.Kind {
	case form:
		if len(filingSubcheckTables(doc, 2)) > 1 {
			return result
		}
		grade, gradeRef = uniqueProtectionGrade(fields["level"])
		result.readings = formCarriedGradeReadings(doc)
	case report:
		grade, gradeRef = carriedReportFinalGrade(doc)
		result.readings = reportCarriedGradeReadings(doc)
	}
	if anchor, ok := semanticOriginalAnchor(doc, gradeRef); ok {
		result.level, _ = strconv.Atoi(grade)
		result.grade = anchor
	}
	return result
}

// carriedFloorFindingFor 用途 用两处实际原文构造等级下限结论。
// 参数 dataKind、gradeKind 为来源类型，data、grade 分别提供分类数据及实填等级。
// 返回值 有证据表明等级低于下限时的明确缺陷。
func carriedFloorFindingFor(dataKind, gradeKind string, data, grade carriedFloorMaterial) reviewFinding {
	if grade.level == 0 || len(data.readings) == 0 {
		return reviewFinding{}
	}
	dataSource, gradeSource, code := "定级报告 R04", "定级报告 R14", "R14"
	if dataKind == form {
		dataSource = "备案表表六 02"
	}
	if gradeKind == form {
		gradeSource, code = "备案表表三 03", "表三"
	}
	item := carriedFloorDefect(grade.level, grade.grade, dataSource, gradeSource, code, data.readings)
	if item.Kind != "" && dataKind != gradeKind {
		item.Kind = "cross_defect"
	}
	return item
}

// carriedReportFinalGrade 用途 从已识别的 R14 结论取得唯一的实际最终等级。
// 参数 doc 为报告原件，包含正式结论正文、表格和对应段落位置。
// 返回值 结论实填等级和引用，未读取到对应正文或存在歧义时返回空。
func carriedReportFinalGrade(doc Document) (string, Evidence) {
	if grade, ref := filingCurrentReportGrade(doc); grade != "" {
		return grade, ref
	}
	sections := semanticSectionCodes(doc)
	return uniqueProtectionGrade(slices.DeleteFunc(coreFinalLevels(doc), func(item value) bool {
		index := slices.IndexFunc(doc.Lines, func(line Line) bool { return line.Location == item.source.Location })
		return index < 0 || sections[index] != "R14"
	}))
}

// carriedFloorDefect 用途 比较已证实的最终等级和该对象最高的确认数据级别下限。
// 参数 level、grade 为最终实填等级及原文，dataSource、gradeSource、code 标识原件栏目，readings 为实际数据分级。
// 返回值 当前对象等级低于本项目预审下限时的明确缺陷。
func carriedFloorDefect(level int, grade Evidence, dataSource, gradeSource, code string,
	readings []carriedGradeReading,
) reviewFinding {
	unique := uniqueCarriedGradeScopes(readings)
	var strongest carriedGradeReading
	var floor int
	for _, item := range readings {
		if reading := unique[item.name]; reading.class != 0 {
			minimum := 0
			switch reading.class {
			case carriedCore:
				minimum = 4
			case carriedImportant, carriedImportantOrHigher:
				minimum = 3
			}
			if minimum > floor {
				floor, strongest = minimum, reading
			}
		}
	}
	if level >= floor {
		return reviewFinding{}
	}
	text := fmt.Sprintf("%s所载%s触发本项目预审下限%s，%s实填最终安全保护等级为%s，低于该下限",
		dataSource, strongest.class.label(), levelLabel(floor), gradeSource, levelLabel(level))
	return reviewFinding{Kind: "defect", FindingType: "level_mismatch", Field: finalDataFloorField,
		Code: code, Subject: strongest.name, Expected: levelLabel(floor), Actual: levelLabel(level), Text: text,
		Source: "local_rules", Evidence: []Evidence{strongest.ref, grade}}
}
