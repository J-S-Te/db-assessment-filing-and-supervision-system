package filingaudit

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

var protectionSubjects = [...]string{
	"公民、法人和其他组织的合法权益", "社会秩序、公共利益", "国家安全或地区安全、国计民生",
}
var protectionDegrees = [...]string{"一般损害", "严重损害", "特别严重损害"}
var protectionMatrix = [3][3]int{{1, 2, 2}, {2, 3, 4}, {4, 5, 5}}

var protectionNegatedClaim = regexp.MustCompile(`(?:^|[，,；;。]|但)(?:但|且|也|亦|并|既)?\s*(?:不|未|无)(?:会|再)?(?:侵害|损害|涉及|影响|危害|造成|构成|属于)[^，,；;。]*`)
var degreePhrase = regexp.MustCompile(`特别严重损害|严重损害|一般损害`)
var degreeDeclaration = regexp.MustCompile(`(?:造成|构成|属于|判定为|确定为|程度为|程度[：:])(?:特别严重损害|严重损害|一般损害)`)
var nonActualProtectionText = regexp.MustCompile(`示例|样例|例如|填写说明|填表说明|模板|假设|如果|如有|若|[□☐]`)
var checkedProtectionOption = regexp.MustCompile(`[√☑■▣●◉✓]`)
var standaloneProtectionExample = regexp.MustCompile(`^(?:填写示例|填表示例|示例|样例|例如)\s*[:：]?$`)
var protectionFieldDeclaration = regexp.MustCompile(`^(.+?)\s*(?:确定为|定级为|填报为|填写为|评定为|为|[:：\t]| {2,})\s*(.*)$`)
var narrativeGradeDeclaration = regexp.MustCompile(
	`(业务信息安全保护等级|系统服务安全保护等级|定级对象安全保护等级|最终安全保护等级|最终等级|安全保护等级)(?:确定为|定级为|评定为|为|是)(第?[一二三四五1-5]级)(?:$|[（(）)])`)
var otherPeriodGrade = regexp.MustCompile(`历史|上次|原先|此前|既有等级|之前定级|拟定为|拟确定|建议定为|最低为|至少为|不得低于|不低于|可以定为`)

var protectionFieldKeys = func() map[string]string {
	fields := make(map[string]string)
	for _, key := range []string{"object", "system", "current_count", "level", "business_level", "system_level"} {
		for _, label := range labels[key] {
			fields[label] = key
		}
	}
	for _, label := range []string{"最终安全保护等级", "最终等级", "定级对象的安全保护等级", "本系统安全保护等级"} {
		fields[label] = "level"
	}
	return fields
}()

type protectionField struct {
	key  string
	line int
	value
}

// actualProtectionLines 用途 筛出可能包含本次实际填报值的正文，保留原始行序。
// 参数 lines 为同一文档的段落或物理页分行。
// 返回值 与原件等长的正文行，示例、说明和矩阵预印行保留空位。
func actualProtectionLines(lines []Line) []Line {
	actual := make([]Line, len(lines))
	skipExample := false
	for i, line := range lines {
		text := strings.TrimSpace(line.Text)
		if text == "" || line.Matrix != nil {
			continue
		}
		if standaloneProtectionExample.MatchString(text) {
			skipExample = true
			continue
		}
		if skipExample {
			skipExample = false
			continue
		}
		var sentences []string
		for _, sentence := range strings.FieldsFunc(text, func(r rune) bool {
			return strings.ContainsRune("。；;\n", r)
		}) {
			// 同一行既有勾选项又有空白选项时，不能把整行当成预印模板丢弃。
			if filled(sentence) && (!nonActualProtectionText.MatchString(sentence) ||
				checkedProtectionOption.MatchString(sentence)) {
				sentences = append(sentences, sentence)
			}
		}
		actual[i] = Line{Location: line.Location, Text: strings.Join(sentences, "；"), Structure: line.Structure}
	}
	return actual
}

// readProtectionFields 用途 识别有明确字段标签的对象标识和实填等级。
// 参数 doc 为原件，lines 为筛除示例和预印内容后与原件同序的段落。
// 返回值 可用于核验的字段值及其原始位置。
func readProtectionFields(doc Document, lines []Line) []protectionField {
	var fields []protectionField
	for index, line := range lines {
		clauses := strings.FieldsFunc(line.Text, func(r rune) bool {
			return strings.ContainsRune("，,；;。|｜", r)
		})
		for _, clause := range clauses {
			key, text := protectionFieldValue(clause)
			if doc.Kind == report && key == "" && !otherPeriodGrade.MatchString(clause) {
				if match := narrativeGradeDeclaration.FindStringSubmatch(strings.Join(strings.Fields(clause), "")); match != nil {
					key, text = protectionFieldKeys[match[1]], match[2]
				}
			}
			quote := strings.TrimSpace(clause)
			if key != "" && text == "" && len(clauses) == 1 && index+1 < len(lines) &&
				protectionFieldValueFollows(line.Structure, lines[index+1].Structure) {
				next := strings.TrimSpace(lines[index+1].Text)
				if strings.IndexAny(next, ":：；;，,|｜") < 0 && protectionFieldKeys[next] == "" {
					text, quote = next, quote+" "+next
				}
			}
			if key == "level" || key == "business_level" || key == "system_level" {
				if doc.Kind == report && otherPeriodGrade.MatchString(clause) {
					continue
				}
				text = levelValue(text)
			}
			if key != "" && filled(text) {
				ref := doc.evidenceAt(line.Location, evidenceQuote(quote))
				fields = append(fields, protectionField{key, index, value{text, ref}})
			}
		}
	}
	return fields
}

// protectionFieldValueFollows 用途 确认标签之后的原文可以是同一栏的值。
// 参数 label、next 为标签和下一段的物理位置。
// 返回值 在同一表格行内或没有表格定位时为真，跨表或跨行时为假。
func protectionFieldValueFollows(label, next *wordLocation) bool {
	if label == nil || label.Table == 0 {
		return next == nil || next.Table == 0
	}
	return next != nil && next.Table == label.Table && next.Row == label.Row &&
		(next.Column == label.Column || next.Column == label.Column+max(label.ColumnSpan, 1))
}

// protectionFieldValue 用途 从实际填写的独立字段取出名称及原始值。
// 参数 clause 为已排除示例和填写说明的短句。
// 返回值 已识别的字段和值，无法确认时返回空值。
func protectionFieldValue(clause string) (string, string) {
	clause = headingPrefix.ReplaceAllString(strings.TrimSpace(clause), "")
	if key := protectionFieldKeys[clause]; key != "" {
		return key, ""
	}
	if match := protectionFieldDeclaration.FindStringSubmatch(clause); match != nil {
		if key := protectionFieldKeys[strings.TrimSpace(match[1])]; key != "" {
			return key, strings.TrimSpace(match[2])
		}
	}
	return "", ""
}

// reportedLevelFields 用途 汇总可用于定级材料比较的实填字段，过滤示例和矩阵预印值。
// 参数 doc 为本次待核验的单份原件。
// 返回值 按字段分组的对象标识、实填等级和实际引文。
func reportedLevelFields(doc Document) map[string][]value {
	if doc.proof != nil {
		return cloneProtectionFields(doc.proof.loadFields())
	}
	return protectionFieldsWithFilingChecks(doc, nil)
}

// protectionFieldsWithFilingChecks 用途 读取对象及等级原文，在结构可靠时优先使用实际表三。
// 参数 doc 为本次原件，out 为可选的本地备案表等级核验结果。
// 返回值 可用的对象和等级实填值，含真实出处。
func protectionFieldsWithFilingChecks(doc Document, out *evaluation) map[string][]value {
	fields := make(map[string][]value)
	for _, item := range readProtectionFields(doc, actualProtectionLines(doc.Lines)) {
		fields[item.key] = append(fields[item.key], item.value)
	}
	if doc.Kind == form {
		structured := filingObjectFields(doc)
		if numbers, known := structured["object"]; known {
			fields["object"] = nil
			for _, number := range numbers {
				if normalized := objectNumberValue(number.text); normalized != "" {
					fields["object"] = append(fields["object"], value{normalized, number.source})
				}
			}
		}
		if counts, known := structured[filingCurrentCount]; known {
			fields[filingCurrentCount] = counts
		}
		applyFilingTableProtectionFields(doc, fields, out)
		// 旧版 DOC 没有表三物理行时，按矩阵唯一着色格取业务信息和系统服务等级。
		for index, table := range []int{1, 2} {
			key := []string{"business_level", "system_level"}[index]
			if len(fields[key]) != 0 {
				continue
			}
			if grade, ref, ok := filingMatrixSelectedLevel(doc, table); ok {
				fields[key] = []value{{text: grade, source: ref}}
			}
		}
		// 表三 01、02 在旧版文字层是两段勾选项，按模板顺序取两个唯一勾选等级。
		if business, system, ok := legacyFilingProtectionLevels(doc); ok {
			if len(fields["business_level"]) == 0 {
				fields["business_level"] = []value{business}
			}
			if len(fields["system_level"]) == 0 {
				fields["system_level"] = []value{system}
			}
		}
	}
	return fields
}

// legacyFilingProtectionLevels 用途 按 2025 版表三模板顺序读取旧版文字层的业务信息和系统服务等级。
// 参数 doc 为备案表。
// 返回值 业务信息等级、系统服务等级及是否恰好读到两个唯一勾选等级。
func legacyFilingProtectionLevels(doc Document) (value, value, bool) {
	inTable := false
	var levels []value
	tables := filingCaptionNumbers(doc.Lines)
	for index, line := range doc.Lines {
		text := comparable(fieldText(line.Text))
		if !inTable {
			if tables[index] == 3 {
				inTable = true
			}
			continue
		}
		if tables[index] != 0 || text == "定级对象安全保护等级" {
			break
		}
		if level := checkedLevelValue(line.Text); level != "" {
			levels = append(levels, value{level,
				doc.evidenceAt(line.Location, evidenceQuote(strings.TrimSpace(line.Text)))})
		}
	}
	if len(levels) != 2 {
		return value{}, value{}, false
	}
	return levels[0], levels[1], true
}

// filingMatrixSelectedLevel 用途 从旧版文字层的矩阵底纹取唯一选中等级。
// 参数 doc 为备案表，table 为 1 或 2 所指的分项矩阵。
// 返回值 等级名称、原件位置及是否找到唯一选中格。
func filingMatrixSelectedLevel(doc Document, table int) (string, Evidence, bool) {
	selection := readMatrixSelection(doc, table)
	if selection.ambiguous || len(selection.grades) != 1 {
		return "", Evidence{}, false
	}
	line := doc.Lines[selection.grades[0]]
	if line.Matrix == nil {
		return "", Evidence{}, false
	}
	grade := matrixFixedText(line.Matrix)
	if grade == "" || line.Location == "" {
		return "", Evidence{}, false
	}
	return grade, doc.evidenceAt(line.Location, evidenceQuote(grade)), true
}

// compatibleReportedLevelObjects 用途 检查候选双方的对象范围、名称和编号有无冲突。
// 参数 formDoc、reportDoc 为同一批唯一待比较的备案表与定级报告。
// 返回值 能以该材料组作为同一候选对象时为真。
func compatibleReportedLevelObjects(formDoc, reportDoc Document) bool {
	left, right := reportedLevelFields(formDoc), reportedLevelFields(reportDoc)
	for _, values := range [][]value{left["current_count"], right["current_count"]} {
		counts, _ := valuesFor(values, objectCountValue)
		if len(counts) > 1 || len(counts) == 1 && counts[0] != "1" {
			return false
		}
	}
	for field, normalize := range map[string]func(string) string{"system": dateObjectName, "object": codeValue} {
		first, _ := valuesFor(left[field], normalize)
		second, _ := valuesFor(right[field], normalize)
		if len(first) > 1 || len(second) > 1 || len(first) == 1 && len(second) == 1 && first[0] != second[0] {
			return false
		}
	}
	return true
}

// uniqueProtectionGrade 用途 确认同一材料的等级字段只有一个实际值。
// 参数 items 为同一等级字段的所有声明及出处。
// 返回值 唯一等级及原文，缺失或出现不同值时返回空值。
func uniqueProtectionGrade(items []value) (string, Evidence) {
	grades, refs := valuesFor(items, levelValue)
	if len(grades) != 1 || len(refs) == 0 {
		return "", Evidence{}
	}
	return grades[0], refs[0]
}

// finalGradeDefect 用途 复算报告最终等级与实填分项等级的关系。
// 参数 business、service、final 为已归一化的业务信息、系统服务及最终等级，缺失时为空。
// 返回值 已证实差异的统一说明，未能证实时为空字符串。
func finalGradeDefect(business, service, final string) string {
	higher := max(business, service)
	if final == "" || higher == "" || final == higher {
		return ""
	}
	message := "【明确缺陷】R14 报告最终安全保护等级填为" + protectionGradeLabel(final)
	if business != "" && service != "" {
		return message + "，与业务信息和系统服务两分项的较高者" + protectionGradeLabel(higher) + "不一致。"
	}
	if final < higher {
		component := "业务信息"
		if business == "" {
			component = "系统服务"
		}
		return message + "，低于已明确的" + component + "安全保护等级" + protectionGradeLabel(higher) + "。"
	}
	return ""
}

// protectionGradeLabel 用途 将已归一化的实填级别表示为审核用语。
// 参数 code 为已确认的一级至五级数字。
// 返回值 对应的中文等级名称。
func protectionGradeLabel(code string) string { return levelLabel(int(code[0] - '0')) }

type levelCriterion struct {
	index int
	line  int
}

type protectionNarrative struct {
	subjects []levelCriterion
	degrees  []levelCriterion
	grade    []levelCriterion
}

type reportProtection struct {
	parts           [2]protectionNarrative
	final           []levelCriterion
	grades          map[string][]value
	multipleObjects bool
	dataFloor       businessDataFloor
}

// readReportProtection 用途 从定级报告的正文小节和独立等级声明提取可交叉核对的证据。
// 参数 doc 为已解析的定级报告。
// 返回值 业务信息、系统服务及最终等级的原文位置和值。
func readReportProtection(doc Document) (facts reportProtection) {
	lines := actualProtectionLines(doc.Lines)
	facts.grades = make(map[string][]value)
	objects := make(map[string]string)
	fields := append(readProtectionFields(doc, lines), reportConclusionGrades(doc, lines)...)
	for _, item := range fields {
		grade, _ := strconv.Atoi(item.text)
		criterion := levelCriterion{grade, item.line}
		switch item.key {
		case "business_level":
			facts.parts[0].grade = append(facts.parts[0].grade, criterion)
		case "system_level":
			facts.parts[1].grade = append(facts.parts[1].grade, criterion)
		case "level":
			facts.final = append(facts.final, criterion)
		case "object", "system":
			key := comparable(item.text)
			facts.multipleObjects = facts.multipleObjects || objects[item.key] != "" && objects[item.key] != key
			objects[item.key] = key
			continue
		default:
			continue
		}
		facts.grades[item.key] = append(facts.grades[item.key], item.value)
	}
	part, section := 0, ""
	for index, line := range lines {
		if line.Text == "" {
			continue
		}
		text := strings.Join(strings.Fields(line.Text), "")
		if next, field, ok := protectionSection(text); ok {
			part, section = next, field
		}
		facts.parts[part].readCriterion(text, section, index)
	}
	return facts
}

// reportConclusionGrades 用途 将横排的报告结论表等级列对应到下一行实际值。
// 参数 doc、lines 为报告原件和保留物理列位置的实际内容。
// 返回值 能定位到唯一结论行的等级和原文。
func reportConclusionGrades(doc Document, lines []Line) []protectionField {
	type row struct{ table, number int }
	headers := make(map[row]map[int]string)
	lastRows := make(map[int]int)
	for _, line := range lines {
		cell := line.Structure
		if cell != nil && cell.Table != 0 {
			lastRows[cell.Table] = max(lastRows[cell.Table], cell.Row)
		}
		key := protectionFieldKeys[strings.Join(strings.Fields(line.Text), "")]
		if cell == nil || cell.Table == 0 || cell.Row == 0 ||
			(key != "level" && key != "business_level" && key != "system_level") {
			continue
		}
		position := row{cell.Table, cell.Row}
		if headers[position] == nil {
			headers[position] = make(map[int]string)
		}
		headers[position][cell.Column] = key
	}
	var fields []protectionField
	for index, line := range lines {
		cell := line.Structure
		if cell == nil || cell.Row < 2 || cell.Row != lastRows[cell.Table] {
			continue
		}
		head := headers[row{cell.Table, cell.Row - 1}]
		if len(head) < 2 || head[cell.Column] == "" {
			continue
		}
		if grade := levelValue(line.Text); grade != "" {
			fields = append(fields, protectionField{head[cell.Column], index, value{grade,
				filingLineEvidence(doc, line, line.Text)}})
		}
	}
	return fields
}

// protectionSection 用途 识别报告中两类定级分析的客体、程度及小节切换。
// 参数 text 为去除版式空白的段落。
// 返回值 分项、可提取的字段及是否识别出小节。
func protectionSection(text string) (int, string, bool) {
	text = headingPrefix.ReplaceAllString(text, "")
	for index, name := range []string{"业务信息", "系统服务"} {
		if !strings.HasPrefix(text, name) {
			continue
		}
		switch {
		case strings.Contains(text, "保护等级的确定"), strings.HasPrefix(text, name+"描述"):
			return index, "", true
		case strings.Contains(text, "侵害程度"), strings.Contains(text, "侵害客体论证") && strings.Contains(text, "损害"):
			return index, "degree", true
		case strings.Contains(text, "破坏时") &&
			(strings.Contains(text, "侵害客体") || strings.Contains(text, "侵害的客体")),
			strings.HasPrefix(text, name+"侵害客体论证"):
			return index, "subject", true
		}
	}
	if strings.HasPrefix(text, "安全保护等级的确定") {
		return 0, "", true
	}
	return 0, "", false
}

// readCriterion 用途 从当前小节收集明确的客体或程度，排除不确定和未选择的文字。
// 参数 text、section、line 为段落、所属小节和原文行索引。
// 返回值 无。
func (n *protectionNarrative) readCriterion(text, section string, line int) {
	if section == "" || strings.Contains(text, "填写说明") || strings.Contains(text, "参考示例") {
		return
	}
	if section == "subject" {
		text = protectionNegatedClaim.ReplaceAllString(text, "。")
	}
	for _, uncertain := range []string{"不涉及", "未选择", "不会", "未造成", "不造成", "不属于", "不构成", "待确定", "可能造成"} {
		if strings.Contains(text, uncertain) {
			return
		}
	}
	if section == "subject" {
		n.subjects = append(n.subjects, matchProtectionSubjects(text, line)...)
		if !degreeDeclaration.MatchString(text) {
			return
		}
	}
	for _, phrase := range degreePhrase.FindAllString(text, -1) {
		n.degrees = append(n.degrees, levelCriterion{slices.Index(protectionDegrees[:], phrase), line})
	}
}

// matchProtectionSubjects 用途 返回文字中明确出现的模板客体类别。
// 参数 text、line 为当前小节中的文字和原文行索引。
// 返回值 对应客体及其原文位置。
func matchProtectionSubjects(text string, line int) []levelCriterion {
	normalized := normalizeProtectionSubject(protectionNegatedClaim.ReplaceAllString(text, "。"))
	var found []levelCriterion
	for index, name := range protectionSubjects {
		if strings.Contains(normalized, comparable(name)) {
			found = append(found, levelCriterion{index, line})
		}
	}
	return found
}

var protectionSubjectAliases = strings.NewReplacer(
	"公众利益", "公共利益",
	"社会秩序和公众利益", "社会秩序公共利益",
	"社会秩序和公共利益", "社会秩序公共利益",
	"国家安全或地区安全和国计民生", "国家安全或地区安全国计民生",
)

// normalizeProtectionSubject 用途 统一模板客体名称的版式和等义连词。
// 参数 text 为文书中的实际客体或论证原文。
// 返回值 保留原有实际字义并统一约定等义词的匹配文本。
func normalizeProtectionSubject(text string) string {
	return protectionSubjectAliases.Replace(comparable(text))
}

// protectionSubjectIndex 用途 从一个独立模板值格识别完整的侵害客体。
// 参数 text 为单一客体的实际原文。
// 返回值 客体所在矩阵行的零基下标，无法确认时为负数。
func protectionSubjectIndex(text string) int {
	normalized := normalizeProtectionSubject(text)
	return slices.IndexFunc(protectionSubjects[:], func(subject string) bool {
		return normalized == normalizeProtectionSubject(subject)
	})
}

// unambiguousCriterion 用途 在同一小节只有一个确定取值时提取其位置。
// 参数 values 为同一字段的候选值与原文位置。
// 返回值 可核验的值，证据缺失或冲突时返回 false。
func unambiguousCriterion(values []levelCriterion) (levelCriterion, bool) {
	if len(values) == 0 {
		return levelCriterion{}, false
	}
	for _, value := range values[1:] {
		if value.index != values[0].index {
			return levelCriterion{}, false
		}
	}
	return values[0], true
}

// reportLevelLines 用途 提供需要优先保留的定级论证及等级原文索引。
// 参数 doc 为实际定级报告。
// 返回值 来自报告正文的相关段落索引集合。
func reportLevelLines(doc Document) map[int]bool {
	facts := readReportProtection(doc)
	lines := make(map[int]bool)
	for _, part := range facts.parts {
		for _, field := range [][]levelCriterion{part.subjects, part.degrees, part.grade} {
			for _, item := range field {
				lines[item.line] = true
			}
		}
	}
	for _, item := range facts.final {
		lines[item.line] = true
	}
	return lines
}

// checkReportProtection 用途 独立核对实际客体及程度推导、分项正文、矩阵选中格和最终等级。
// 参数 out 为当前规则结果，doc 为同一份定级报告。
// 返回值 可用于与备案表交叉核对的正文等级。
func checkReportProtection(out *evaluation, doc Document) map[string][]value {
	facts := readReportProtection(doc)
	facts.dataFloor = reportBusinessDataFloor(doc, facts)
	names := [2]string{"业务信息", "系统服务"}
	var tallies [3]gradeFrequency
	for i := range tallies {
		tallies[i] = reportGradeFrequency(doc, facts, i)
	}
	for index, part := range facts.parts {
		begin := len(out.Failed)
		floor := 0
		if index == 0 {
			floor = facts.dataFloor.level
			checkBusinessDataFloor(out, doc, facts)
		}
		checkProtectionPart(out, doc, part, index+1, names[index], floor)
		recordGradeFrequency(out, doc, tallies[index], reportGradeFields[index].name, begin)
	}
	recordGradeFrequency(out, doc, tallies[2], reportGradeFields[2].name, len(out.Failed))
	business, businessRef := primaryReportGrade(doc, facts.grades["business_level"], tallies[0])
	system, systemRef := primaryReportGrade(doc, facts.grades["system_level"], tallies[1])
	final, finalRef := primaryReportGrade(doc, facts.grades["level"], tallies[2])
	if len(facts.grades["business_level"]) != 0 && business == "" || len(facts.grades["system_level"]) != 0 && system == "" {
		return facts.grades
	}
	if message := finalGradeDefect(business, system, final); message != "" {
		out.Failed = append(out.Failed, strings.TrimSuffix(message, "。"))
		for _, ref := range []Evidence{businessRef, systemRef, finalRef} {
			if ref.Quote != "" {
				out.addEvidence(ref)
			}
		}
	}
	for i, grade := range []string{business, system, final} {
		if grade != "" && tallies[i].conflict {
			key := reportGradeFields[i].key
			facts.grades[key] = []value{{grade, []Evidence{businessRef, systemRef, finalRef}[i]}}
		}
	}
	return facts.grades
}

// checkProtectionPart 用途 对单个明确的客体和程度查矩阵并核对正文及底纹。
// 参数 out、doc、part、table、name、floor 为结论、原件、正文事实、矩阵表号、分项名称和已核定下限。
// 返回值 无。
func checkProtectionPart(out *evaluation, doc Document, part protectionNarrative, table int, name string, floor int) {
	subject, degree, subjectOK, degreeOK := protectionPartCriteria(doc, part)
	grade, gradeOK := unambiguousCriterion(part.grade)
	if !subjectOK || !degreeOK {
		out.Manual = append(out.Manual, "定级报告"+name+"的实际侵害客体或对应侵害程度需核验")
		checkMatrixSelection(out, doc, table, -1, -1, "")
		return
	}
	for _, item := range part.degrees {
		declaredSubjects := matchProtectionSubjects(doc.Lines[item.line].Text, item.line)
		if len(declaredSubjects) > 0 && (len(declaredSubjects) != 1 || declaredSubjects[0].index != subject.index) {
			out.Manual = append(out.Manual, "定级报告"+name+"的侵害程度与前述客体对应关系需核验")
			checkMatrixSelection(out, doc, table, -1, -1, "")
			return
		}
	}
	expected := protectionMatrix[subject.index][degree.index]
	basis := fmt.Sprintf("%s：%s＋%s按模板应为%s", name, protectionSubjects[subject.index],
		protectionDegrees[degree.index], levelLabel(expected))
	out.addEvidence(reportGradeValue(doc, subject).source, reportGradeValue(doc, degree).source)
	if gradeOK {
		out.addEvidence(reportGradeValue(doc, grade).source)
		switch {
		case grade.index == floor && floor > expected:
			out.Notes = append(out.Notes, basis+"，按已核定的数据分级下限调整后为"+levelLabel(floor))
		case table == 1 && grade.index > expected && grade.index >= 3:
			out.Manual = append(out.Manual, basis+"，正文写为"+levelLabel(grade.index)+"，请核验数据分级下限或其他提高等级的依据")
		case grade.index != expected:
			out.Failed = append(out.Failed, "【前后不一致】"+basis+"，正文写为"+levelLabel(grade.index))
		}
	} else {
		out.Manual = append(out.Manual, basis+"，报告的分项正文等级需核验")
	}
	checkMatrixSelection(out, doc, table, subject.index, degree.index, basis)
}

// protectionPartCriteria 用途 提取单一客体和侵害程度，也认可同一句明确论证中的客体。
// 参数 doc、part 为报告原件及当前分项的实际正文。
// 返回值 客体、程度及两项是否分别能唯一确认。
func protectionPartCriteria(doc Document, part protectionNarrative) (subject, degree levelCriterion, subjectOK, degreeOK bool) {
	subject, subjectOK = unambiguousCriterion(part.subjects)
	degree, degreeOK = unambiguousCriterion(part.degrees)
	if len(part.subjects) == 0 && degreeOK {
		subject, subjectOK = unambiguousCriterion(matchProtectionSubjects(doc.Lines[degree.line].Text, degree.line))
	}
	return subject, degree, subjectOK, degreeOK
}

// checkMatrixSelection 用途 按两个分项的原表坐标独立核对固定文字和实际底纹。
// 参数 out、doc、table、subject、degree、basis 为核验结果、原件、表号及已证实的正文客体、程度和依据。
// 返回值 无。
func checkMatrixSelection(out *evaluation, doc Document, table, subject, degree int, basis string) {
	label := []string{"R09 表一", "R13 表二"}[table-1]
	checkMatrixFixedText(out, doc, table, label)
	selection := readMatrixSelection(doc, table)
	if selection.ambiguous {
		out.Manual = append(out.Manual, label+"有多张同名矩阵，底纹需按实际对象核验")
		return
	}
	rows, columns, grades := selection.rows, selection.columns, selection.grades
	for _, index := range slices.Concat(rows, columns, grades) {
		out.addEvidence(reportGradeValue(doc, levelCriterion{line: index}).source)
	}
	if len(grades) == 0 && len(rows)+len(columns) == 0 {
		out.Manual = append(out.Manual, label+"未读取到明确的单元格底纹标记")
		return
	}
	if subject >= 0 && degree >= 0 {
		checkMatrixSelectedCoordinates(out, doc, selection, subject, degree, label, basis)
	}
	if len(grades) != 1 {
		out.Manual = append(out.Manual, fmt.Sprintf("%s已读到底纹，标记客体%d处、侵害程度%d处、交叉等级%d处，请核对所选项",
			label, len(rows), len(columns), len(grades)))
		return
	}
	selected := doc.Lines[grades[0]].Matrix
	x, y := selected.X, selected.Y
	if x > 3 || y > 3 {
		out.Manual = append(out.Manual, label+"已读到底纹，但等级单元格坐标无法核验")
		return
	}
	if subject < 0 || degree < 0 || (x == degree+1 && y == subject+1) {
		out.Notes = append(out.Notes, matrixMarkedCoordinate(label, selected))
	}
	if len(rows) != 1 || len(columns) != 1 || doc.Lines[rows[0]].Matrix.Y != y || doc.Lines[columns[0]].Matrix.X != x {
		out.Manual = append(out.Manual, label+"客体或侵害程度的底纹标记缺失、重复或与交叉等级格不对应")
	}
}

// checkMatrixFixedText 用途 在底纹可读性之外独立核对真实单元格内的模板固定文字。
// 参数 out、doc、table、label 为结果、报告原件、矩阵表号及展示名称。
// 返回值 无。
func checkMatrixFixedText(out *evaluation, doc Document, table int, label string) {
	for i, line := range doc.Lines {
		cell := line.Matrix
		if cell == nil || cell.Table != table {
			continue
		}
		expected := matrixFixedText(cell)
		if expected == "" || strings.Join(strings.Fields(cell.ActualText), "") == expected {
			continue
		}
		actual := strings.TrimSpace(cell.ActualText)
		if actual == "" {
			actual = "空白"
		}
		out.Failed = append(out.Failed, fmt.Sprintf("定级报告%s固定文字不符合模板（X=%d，Y=%d，实际“%s”，应为“%s”）",
			label, cell.X, cell.Y, actual, expected))
		if ref := reportGradeValue(doc, levelCriterion{line: i}).source; ref.Quote != "" {
			out.addEvidence(ref)
		} else {
			for index, nearby := range doc.Lines {
				if nearby.Matrix != nil && nearby.Matrix.Table == table &&
					matrixPhysicalTable(nearby) == matrixPhysicalTable(line) &&
					nearby.Matrix.X == 0 && nearby.Matrix.Y == cell.Y {
					out.addEvidence(reportGradeValue(doc, levelCriterion{line: index}).source)
				}
			}
		}
	}
}

// matrixFixedText 用途 返回当前矩阵单元格在模板中的固定文字。
// 参数 cell 为已确认表号和坐标的实际矩阵单元格。
// 返回值 模板固定文字，无可靠对应时为空。
func matrixFixedText(cell *matrixCell) string {
	x, y := cell.X, cell.Y
	switch {
	case x < 0 || x > 3 || y < -1 || y > 3:
		return ""
	case y == -1 && x == 0:
		if cell.Table == 1 {
			return "业务信息安全被破坏时所侵害的客体"
		}
		return "系统服务安全被破坏时所侵害的客体"
	case y == -1 && x == 1:
		return "对相应客体的侵害程度"
	case y == -1 || x == 0 && y == 0:
		return ""
	case x == 0:
		return protectionSubjects[y-1]
	case y == 0:
		return protectionDegrees[x-1]
	default:
		return levelLabel(protectionMatrix[y-1][x-1])
	}
}

// checkMatrixSelectedCoordinates 用途 用已明确的唯一客体程度定位实际错标格，并把一组错标合并。
// 参数 out、doc、selection、subject、degree、label、basis 为结果、原件、着色坐标和正文依据。
// 返回值 无。
func checkMatrixSelectedCoordinates(out *evaluation, doc Document, selection matrixSelection,
	subject, degree int, label, basis string,
) {
	var wrongGrades, wrongAxes []string
	for _, index := range selection.grades {
		cell := doc.Lines[index].Matrix
		if cell.X >= 1 && cell.X <= 3 && cell.Y >= 1 && cell.Y <= 3 &&
			(cell.X != degree+1 || cell.Y != subject+1) {
			wrongGrades = append(wrongGrades, matrixMarkedCoordinate(label, cell))
		}
	}
	// 有错标的交叉格时，随其着色的轴名属于同一处差异。
	if len(wrongGrades) == 0 {
		for _, index := range slices.Concat(selection.rows, selection.columns) {
			cell := doc.Lines[index].Matrix
			if cell.X == 0 && cell.Y != subject+1 || cell.Y == 0 && cell.X != degree+1 {
				wrongAxes = append(wrongAxes, matrixMarkedCoordinate(label, cell))
			}
		}
	}
	if wrong := append(wrongGrades, wrongAxes...); len(wrong) != 0 {
		out.Failed = append(out.Failed, "【前后不一致】定级报告"+strings.Join(wrong, "、")+"，与正文论证不一致，"+basis)
	}
}

// matrixMarkedCoordinate 用途 如实列出实际着色格的坐标和颜色。
// 参数 label、cell 为报告的矩阵名称与实读着色格。
// 返回值 可用原件复核的底纹说明。
func matrixMarkedCoordinate(label string, cell *matrixCell) string {
	x, y := cell.X, cell.Y
	name := cell.ActualText
	if x >= 1 && x <= 3 && y >= 1 && y <= 3 {
		name = protectionSubjects[y-1] + "＋" + protectionDegrees[x-1]
		name += "，" + levelLabel(protectionMatrix[y-1][x-1])
	}
	return fmt.Sprintf("%s底纹标为%s（X=%d，Y=%d，底色 #%s）", label, name, x, y, cell.DirectFill)
}

type matrixSelection struct {
	rows, columns, grades []int
	ambiguous             bool
}

// readMatrixSelection 用途 查找同一报告矩阵中实际着色的行、列及交叉格。
// 参数 doc 为原始定级报告，table 为 1 或 2 所指的分项矩阵。
// 返回值 各已着色单元格的段落位置。
func readMatrixSelection(doc Document, table int) (selection matrixSelection) {
	physicalTable := 0
	for index, line := range doc.Lines {
		cell := line.Matrix
		if cell == nil || cell.Table != table {
			continue
		}
		tableAtLine := matrixPhysicalTable(line)
		if physicalTable != 0 && tableAtLine != 0 && physicalTable != tableAtLine {
			return matrixSelection{ambiguous: true}
		}
		physicalTable = max(physicalTable, tableAtLine)
		if cell.Y < 0 || cell.DirectFill == "" ||
			strings.EqualFold(cell.DirectFill, "FFFFFF") {
			continue
		}
		switch {
		case cell.X == 0 && cell.Y > 0:
			selection.rows = append(selection.rows, index)
		case cell.Y == 0 && cell.X > 0:
			selection.columns = append(selection.columns, index)
		case cell.X > 0 && cell.Y > 0:
			selection.grades = append(selection.grades, index)
		}
	}
	return selection
}

// reportGradeValue 用途 将报告内部数字值和实际原文位置转换为审核证据。
// 参数 doc、item 为定级报告与确定的字段、坐标或段落。
// 返回值 可参与等级比较并定位原件的值。
func reportGradeValue(doc Document, item levelCriterion) value {
	line := doc.Lines[item.line]
	return value{levelLabel(item.index), doc.evidenceAt(line.Location, evidenceQuote(line.Text))}
}

// levelLabel 用途 生成模板中的保护等级名称。
// 参数 level 为 1 至 5 的保护等级。
// 返回值 对应名称，索引越界时返回空。
func levelLabel(level int) string {
	if level < 1 || level > 5 {
		return ""
	}
	return "第" + []string{"一", "二", "三", "四", "五"}[level-1] + "级"
}
