package filingaudit

import (
	"regexp"
	"slices"
	"strings"
	"unicode"
)

const reportSupervisorCheckpoint = "report_direct_supervisor"

const filingResponsibilityContactRule = "核对同一定级对象：定级报告「安全责任」（R05）中直接负责的主管人员姓名，" +
	"应与备案表表一第 06 栏单位负责人、第 08 栏网络安全责任部门联系人、第 10 栏数据安全管理部门联系人的姓名之一相同。" +
	"忽略排版空白，与三栏已填姓名均明确不同时判缺陷；报告姓名或备案表某栏已填姓名无法读取、对象归属无法确认时待核实。" +
	"该比对只看姓名，职务、部门、身份证号码及专家签字均不作为替代。"

var filingUnitHeadHeading = regexp.MustCompile(`^(?:[Cc]?0?[0０]?[6６]\s*)?单位负责人(?:姓名)?(?:[：:\s　]+|$)`)
var filingContactHeading = regexp.MustCompile(
	`^(?:[Cc]?[0０]?[8８]\s*)?网络安全责任部门联系人(?:[：:\s　]+|$)`)
var filingDataContactHeading = regexp.MustCompile(
	`^(?:[Cc]?[1１][0０]\s*)?数据安全管理部门联系人(?:[：:\s　]+|$)`)
var contactNameHeading = regexp.MustCompile(`^姓[\s　]*名(?:[：:\s　]+|$)`)
var contactFollowingField = regexp.MustCompile(`职务[／/]职称|办公电话|电子邮件|移动电话|数据安全管理部门`)
var reportSupervisorHeading = regexp.MustCompile(`^直接负责的?主管人员(?:姓名)?\s*(?:[：:]|为|是|\s+|$)\s*`)

const supervisorAppointment = `\s*([^，,。；;（）()：:]{1,80}?)\s*` +
	`(?:[（(]\s*身份证(?:号码|号)?[^）)]{0,80}[）)]\s*)?(?:为|是|担任)\s*直接负责的?主管人员`

var reportSupervisorClause = regexp.MustCompile(`(?:负责人|责任人)\s*[：:]?` + supervisorAppointment)
var reportSupervisorByClause = regexp.MustCompile(`(?:^|[，,])\s*由` + supervisorAppointment)

// reportSupervisorNamedClause 匹配不带“由”或“负责人：”的任命句，如“统计数据中心张某（身份证号码：…）为直接负责的主管人员”。
// 其主语常以部门名开头，姓名边界需要另行确认。
var reportSupervisorNamedClause = regexp.MustCompile(`(?:^|[，,。；;])\s*` + supervisorAppointment)
var responsibilityPersonName = regexp.MustCompile(
	`^(?:\p{Han}(?:[\p{Han}·・]{0,40}\p{Han})?|\p{Latin}[\p{Latin}\p{M}\-’'.·]{0,79})$`)

// personnelCandidate 用途 登记备案表表一中可作为报告主管人员对应人的一个栏目。
type personnelCandidate struct {
	ordinal string         // 表一栏号
	role    string         // 栏目名称
	heading *regexp.Regexp // 栏目标题
	keyword string         // 该栏目及其上级部门在原件中出现的关键词
}

// personnelReading 用途 保存备案表一个候选栏目的实读结果。
type personnelReading struct {
	candidate personnelCandidate
	values    []value // 读到的有效姓名
	blank     bool    // 姓名栏存在但未填写
	absent    bool    // 原件中没有这一栏
}

// reportSupervisorCandidates 按表一栏号列出报告直接负责的主管人员可对应的备案表栏目。
var reportSupervisorCandidates = []personnelCandidate{
	{ordinal: "06", role: "单位负责人", heading: filingUnitHeadHeading, keyword: "单位负责人"},
	{ordinal: "08", role: "网络安全责任部门联系人", heading: filingContactHeading, keyword: "网络安全责任部门"},
	{ordinal: "10", role: "数据安全管理部门联系人", heading: filingDataContactHeading, keyword: "数据安全管理部门"},
}

// label 返回该栏目在备案表中的名称。
func (reading personnelReading) label() string {
	return "表一 " + reading.candidate.ordinal + " " + reading.candidate.role
}

// names 返回该栏目去重后的可比对姓名。
func (reading personnelReading) names() []string {
	keys, _ := valuesFor(reading.values, responsibilityNameKey)
	return keys
}

// personnelQuoted 用途 按栏号顺序列出栏目及其实读姓名。
// 参数 readings 为已读到姓名的候选栏目。
// 返回值 形如“表一 08 网络安全责任部门联系人“李某””的连接结果。
func personnelQuoted(readings []personnelReading) string {
	quoted := make([]string, 0, len(readings))
	for _, reading := range readings {
		quoted = append(quoted, reading.label()+"“"+reading.values[0].text+"”")
	}
	return strings.Join(quoted, "、")
}

// personnelMatch 用途 保存报告主管人员姓名在备案表中比对通过的栏目和具体姓名。
type personnelMatch struct {
	reading personnelReading
	contact value
}

// match 用途 在本栏目已读姓名中查找与报告一致的那一个。
// 参数 name 为报告主管人员的归一姓名。
// 返回值 一致的姓名，没有时第二项为假。
func (reading personnelReading) match(name string) (value, bool) {
	position := slices.IndexFunc(reading.values, func(contact value) bool {
		return responsibilityNameKey(contact.text) == name
	})
	if position < 0 {
		return value{}, false
	}
	return reading.values[position], true
}

// personnelMatchedNote 用途 生成报告主管人员与备案表某一栏目姓名一致的说明。
// 参数 match 为比对通过的栏目和姓名。
// 返回值 指明对应栏目的已核对事实。
func personnelMatchedNote(match personnelMatch) string {
	return "定级报告 R05 直接负责的主管人员“" + match.contact.text + "”与备案表" + match.reading.label() + "姓名一致"
}

// personnelValues 用途 汇总各候选栏目读到的姓名。
// 参数 readings 为候选栏目的读数。
// 返回值 按栏号顺序排列的全部有效姓名。
func personnelValues(readings []personnelReading) []value {
	var values []value
	for _, reading := range readings {
		values = append(values, reading.values...)
	}
	return values
}

// personnelPairEvidence 用途 确认主管人员姓名比对同时具备备案表和定级报告两侧的原文依据。
// 参数 refs 为该字段回执的证据，备案表一侧可含多个候选栏目。
// 返回值 每条依据都能与首条归入同一原件或另一份可区分原件，且两侧都不为空时为真。
func personnelPairEvidence(refs []Evidence) bool {
	if len(refs) < 2 {
		return false
	}
	for _, ref := range refs[1:] {
		if ref.materialKey() != refs[0].materialKey() && !separateMaterialSources(refs[0], ref) {
			return false
		}
	}
	return slices.ContainsFunc(refs, func(ref Evidence) bool {
		return ref.materialKey() != refs[0].materialKey()
	})
}

// personnelCitedAnotherCandidate 用途 在模型引用了报告姓名和其他候选栏目、而本地比对经另一栏目通过时放行。
// 参数 verified 为按模型所引原件得到的本地比对，docs 为这些原件，cited 为模型引文。
// 返回值 本地比对已通过，且引文覆盖报告姓名和任一未比对通过的候选栏目姓名时为真。
func personnelCitedAnotherCandidate(verified *evaluation, docs []Document, cited []Evidence) bool {
	if len(verified.Notes) != 1 || len(verified.Evidence) != 2 {
		return false
	}
	var values []value
	for _, doc := range docs {
		if doc.Kind == form {
			values = append(values, personnelValues(filingPersonnelReadings(doc))...)
		}
	}
	covers := func(ref Evidence) bool {
		return slices.ContainsFunc(cited, func(candidate Evidence) bool {
			return sameFilingEvidenceDocument(ref, candidate) && candidate.Quote != "" &&
				(strings.Contains(ref.Quote, candidate.Quote) || strings.Contains(candidate.Quote, ref.Quote))
		})
	}
	return covers(verified.Evidence[1]) && slices.ContainsFunc(values, func(contact value) bool {
		return contact.source != verified.Evidence[0] && covers(contact.source)
	})
}

// evaluateResponsibilityContact 用途 对照同一定级对象的报告主管人员与备案表三个候选栏目的实填姓名。
// 参数 out 为审核结论，docs 为本批备案原件，verified 为已验证引文和任命角色的报告姓名。
// 返回值 无。任一候选栏目姓名与报告相同即通过；已填姓名均不同且没有读不出的栏目才判缺陷，其余待核实。
func evaluateResponsibilityContact(out *evaluation, docs []Document, verified ...value) {
	readings, reportValues, formDoc, reportDoc := responsibilityReadings(docs)
	if len(reportValues) == 0 && reportDoc != nil {
		for _, fact := range verified {
			if fact.source.materialKey() == reportDoc.materialKey() {
				reportValues = append(reportValues, fact)
			}
		}
	}
	var filled, missing, unreadable, ambiguous []personnelReading
	for _, reading := range readings {
		switch names := len(reading.names()); {
		case names > 1:
			ambiguous = append(ambiguous, reading)
			filled = append(filled, reading)
		case names == 1:
			filled = append(filled, reading)
		case reading.blank || reading.absent:
			missing = append(missing, reading)
		default:
			unreadable = append(unreadable, reading)
		}
	}
	var formRefs []Evidence
	for _, reading := range filled {
		_, refs := valuesFor(reading.values, responsibilityNameKey)
		formRefs = append(formRefs, refs...)
	}
	// 待核时仍保留栏目标题和安全责任章节的原文位置，回执不因一侧读不出姓名而消失。
	anchors := personnelAnchors(formDoc, readings)
	reportNames, reportRefs := valuesFor(reportValues, responsibilityNameKey)
	var reportAnchors []Evidence
	if len(reportNames) == 0 {
		reportAnchors = reportResponsibilityRefs(reportDoc)
	}
	var matched personnelMatch
	found := false
	if len(reportNames) == 1 {
		// 按栏号顺序取第一个一致的栏目；同栏另有不同姓名不影响已找到的一致。
		for _, reading := range filled {
			if contact, ok := reading.match(reportNames[0]); ok {
				matched, found = personnelMatch{reading: reading, contact: contact}, true
				break
			}
		}
	}
	paired := formDoc != nil && reportDoc != nil && len(reportNames) == 1 &&
		sameDateComparisonObject(*formDoc, *reportDoc)
	for _, reading := range filled {
		paired = paired && slices.ContainsFunc(reportRefs, func(ref Evidence) bool {
			return separateMaterialSources(reading.values[0].source, ref)
		})
	}
	var evidence []Evidence
	switch {
	case len(filled) == 0 && len(reportNames) == 0:
		out.Manual = append(out.Manual, "缺少备案表表一 06、08、10 栏及定级报告安全责任的可核对姓名")
		evidence = append(slices.Clone(anchors), reportAnchors...)
	case len(filled) == 0:
		out.Manual = append(out.Manual, "备案表表一 06 单位负责人、08 网络安全责任部门联系人、"+
			"10 数据安全管理部门联系人的姓名均未填写或无法读取")
		evidence = append(slices.Clone(anchors), reportRefs...)
	case len(reportNames) == 0:
		out.Manual = append(out.Manual, "定级报告安全责任中直接负责的主管人员姓名无法确认")
		evidence = append(slices.Clone(anchors), formRefs...)
		evidence = append(evidence, reportAnchors...)
	case !paired:
		out.Manual = append(out.Manual, "请按同一定级对象核对备案表联系人和定级报告安全责任中的姓名")
		evidence = append(slices.Clone(formRefs), reportRefs...)
	case found:
		evidence = []Evidence{matched.contact.source, reportRefs[0]}
		out.Notes = append(out.Notes, "已核对"+personnelMatchedNote(matched))
	default:
		evidence = append(slices.Clone(formRefs), reportRefs...)
		problems := make([]string, 0, len(unreadable)+len(ambiguous))
		for _, reading := range unreadable {
			problems = append(problems, reading.label()+"姓名无法读取")
		}
		for _, reading := range ambiguous {
			problems = append(problems, reading.label()+"姓名不唯一")
		}
		message := "定级报告安全责任中直接负责的主管人员“" + reportValues[0].text + "”与备案表" +
			personnelQuoted(filled)
		if len(problems) == 0 {
			message += "姓名均不一致"
			for _, reading := range missing {
				if reading.absent {
					problems = append(problems, "备案表未见"+reading.label()+"栏")
				} else {
					problems = append(problems, reading.label()+"未填写姓名")
				}
			}
		} else {
			message += "姓名不同"
		}
		if len(problems) != 0 {
			message += "，" + strings.Join(problems, "，")
		}
		if len(unreadable) == 0 && len(ambiguous) == 0 {
			out.Failed = append(out.Failed, message)
			out.findings = append(out.findings, reviewFinding{Kind: "cross_defect",
				Field: "responsibility_contact_name", Code: "R05", Text: message, Source: "local_rules",
				Evidence: slices.Clone(evidence)})
		} else {
			out.Manual = append(out.Manual, message)
		}
	}
	out.addEvidence(evidence...)
}

// responsibilityReadings 用途 汇总本批原件中的报告主管人员和备案表各候选栏目姓名。
// 参数 docs 为本批备案原件。
// 返回值 与 reportSupervisorCandidates 同序的栏目读数、报告姓名，以及批次内唯一的主材料双方。
// 报告用“部门加姓名”的任命句时，用同一备案表独立填写的部门确定姓名边界。
func responsibilityReadings(docs []Document) ([]personnelReading, []value, *Document, *Document) {
	readings := make([]personnelReading, len(reportSupervisorCandidates))
	for i, candidate := range reportSupervisorCandidates {
		readings[i].candidate = candidate
	}
	var reportValues []value
	for i := range docs {
		switch docs[i].Kind {
		case form:
			for j, reading := range filingPersonnelReadings(docs[i]) {
				readings[j].values = append(readings[j].values, reading.values...)
				readings[j].blank = readings[j].blank || reading.blank
				readings[j].absent = readings[j].absent || reading.absent
			}
		case report:
			reportValues = append(reportValues, reportSupervisorNames(docs[i])...)
		}
	}
	formDoc, pairedReport := uniqueFilingReportPair(docs)
	if len(reportValues) == 0 && formDoc != nil && pairedReport != nil {
		departments := filingSupervisorDepartments(*formDoc)
		reportValues = reportSupervisorNamedByForm(*pairedReport, personnelValues(readings), departments)
	}
	return readings, reportValues, formDoc, pairedReport
}

// personnelAnchors 用途 为没有读到姓名的候选栏目保留栏目标题的原文位置。
// 参数 doc 为备案表，readings 为候选栏目读数。
// 返回值 未读到姓名的栏目在其标题段落的证据；备案表缺失时为空。
func personnelAnchors(doc *Document, readings []personnelReading) []Evidence {
	if doc == nil {
		return nil
	}
	var refs []Evidence
	for _, reading := range readings {
		if len(reading.values) != 0 {
			continue
		}
		if index := slices.IndexFunc(doc.Lines, func(line Line) bool {
			return reading.candidate.heading.MatchString(
				headingPrefix.ReplaceAllString(fieldText(line.Text), "")) ||
				strings.Contains(comparable(fieldText(line.Text)), comparable(reading.candidate.keyword))
		}); index >= 0 {
			refs = append(refs, filingLineEvidence(*doc, doc.Lines[index], fieldText(doc.Lines[index].Text)))
		}
	}
	return refs
}

// reportResponsibilityRefs 用途 保留定级报告安全责任章节中与主管人员相关的原文位置。
// 参数 doc 为定级报告。
// 返回值 章节标题及章节内提到主管人员、负责人的段落证据；没有该章节时为空。
func reportResponsibilityRefs(doc *Document) []Evidence {
	if doc == nil {
		return nil
	}
	var refs []Evidence
	inSection := !slices.ContainsFunc(doc.Lines, func(line Line) bool {
		return isSafetyResponsibilitySection(fieldText(line.Text))
	})
	for _, line := range doc.Lines {
		text := fieldText(line.Text)
		if isSafetyResponsibilitySection(text) {
			inSection = true
			refs = append(refs, filingLineEvidence(*doc, line, text))
			continue
		}
		if inSection && headingPrefix.MatchString(text) && len([]rune(comparable(text))) <= 20 {
			inSection = false
		}
		if inSection && containsOne(text, []string{"主管人员", "负责人", "责任人"}) {
			refs = append(refs, filingLineEvidence(*doc, line, text))
		}
	}
	return refs
}

// uniqueFilingReportPair 用途 安全地识别批次内唯一的一份备案表和一份定级报告。
// 参数 docs 为本批已读取文档，可含辅助材料。
// 返回值 主材料双方，出现多份同类主材料时均为空。
func uniqueFilingReportPair(docs []Document) (*Document, *Document) {
	var formDoc, reportDoc *Document
	for i := range docs {
		switch docs[i].Kind {
		case form:
			if formDoc != nil {
				return nil, nil
			}
			formDoc = &docs[i]
		case report:
			if reportDoc != nil {
				return nil, nil
			}
			reportDoc = &docs[i]
		}
	}
	return formDoc, reportDoc
}

// responsibilityContactEvidence 用途 为汇总提供可定位的实填姓名引文。
// 参数 doc 为备案表或定级报告。
// 返回值 备案表各候选栏目或报告安全责任中可核对所填姓名及其角色的原件引文。
func responsibilityContactEvidence(doc Document) []Evidence {
	var values []value
	switch doc.Kind {
	case form:
		values = personnelValues(filingPersonnelReadings(doc))
	case report:
		values = reportSupervisorNames(doc)
	}
	_, refs := valuesFor(values, responsibilityNameKey)
	return refs
}

// responsibilityContacts 用途 查找指定原件中的当前审核角色及其姓名。
// 参数 doc 为备案表或定级报告。
// 返回值 备案表第 08 栏或报告安全责任的姓名原文及对应原件定位。
func responsibilityContacts(doc Document) []value {
	switch doc.Kind {
	case form:
		return filingContactNames(doc)
	case report:
		return reportSupervisorNames(doc)
	default:
		return nil
	}
}

// filingPersonnelReadings 用途 读取备案表各候选栏目的实填姓名。
// 参数 doc 为备案表原件及按顺序读取的段落或表格行。
// 返回值 与 reportSupervisorCandidates 同序的栏目读数，原件中未出现的栏目单独标记。
func filingPersonnelReadings(doc Document) []personnelReading {
	readings := make([]personnelReading, len(reportSupervisorCandidates))
	for i, candidate := range reportSupervisorCandidates {
		readings[i].candidate = candidate
		readings[i].values, readings[i].blank = filingNamesUnderHeading(doc, candidate.heading)
		readings[i].absent = len(readings[i].values) == 0 && !readings[i].blank && !personnelColumnMentioned(doc, candidate.keyword)
	}
	return readings
}

// personnelColumnMentioned 用途 判断备案表是否出现过某个候选栏目及其上级部门。
// 参数 doc 为备案表原件，keyword 为栏目关键词。
// 返回值 原件任何一段提到该关键词时为真，此时栏目标题无法识别应按读不出处理。
func personnelColumnMentioned(doc Document, keyword string) bool {
	return slices.ContainsFunc(doc.Lines, func(line Line) bool {
		return strings.Contains(comparable(fieldText(line.Text)), comparable(keyword))
	})
}

// filingContactNames 用途 从第08栏标题定位网络安全责任部门联系人姓名。
// 参数 doc 为备案表原件及按顺序读取的段落或表格行。
// 返回值 第08栏的实填姓名及定位。
func filingContactNames(doc Document) []value {
	contacts, _ := filingNamesUnderHeading(doc, filingContactHeading)
	return contacts
}

// filingNamesUnderHeading 用途 从指定栏目标题定位其姓名，并识别姓名栏未填写。
// 参数 doc 为备案表原件，heading 为栏目标题。
// 返回值 实填姓名及定位，以及标题后的姓名栏是否留空。
func filingNamesUnderHeading(doc Document, heading *regexp.Regexp) ([]value, bool) {
	var contacts []value
	var blank bool
	for index, line := range doc.Lines {
		text := headingPrefix.ReplaceAllString(fieldText(line.Text), "")
		label := heading.FindString(text)
		if label == "" {
			continue
		}
		name, row, empty := filingContactNameAt(doc.Lines, index, text[len(label):])
		if responsibilityNameKey(name) == "" {
			blank = blank || empty && row < len(doc.Lines) && len(doc.Lines[row].WordImages) == 0
			continue
		}
		valueLine := doc.Lines[row]
		quote := text
		if valueLine.Structure != nil && valueLine.Structure.Table > 0 {
			// 发布核对锚定姓名所在格，不拼接其他格的栏目名称。
			quote = fieldText(valueLine.Text)
		} else {
			for _, continuation := range doc.Lines[index+1 : row+1] {
				quote += " " + fieldText(continuation.Text)
			}
		}
		contacts = append(contacts, contactValue(doc, valueLine, name, quote))
	}
	return contacts, blank
}

// filingContactNameAt 用途 读取栏目同行姓名或紧随标签的姓名单元格。
// 参数 lines 为备案表原文，index 为栏目标题位置，inline 为标题后的同行文字。
// 返回值 姓名和其来源行号，无法确定时姓名为空；已定位姓名标签但其后没有实填时第三项为真。
func filingContactNameAt(lines []Line, index int, inline string) (string, int, bool) {
	text := strings.TrimSpace(inline)
	located := false
	if text == "" {
		index++
		if index >= len(lines) {
			return "", index, false
		}
		text = fieldText(lines[index].Text)
		if !contactNameHeading.MatchString(text) {
			return "", index, false
		}
	}
	if label := contactNameHeading.FindString(text); label != "" {
		located = true
		text = strings.TrimSpace(text[len(label):])
		if text == "" && index+1 < len(lines) {
			index++
			text = fieldText(lines[index].Text)
		}
	}
	if next := contactFollowingField.FindStringIndex(text); next != nil {
		text = text[:next[0]]
	}
	name := strings.TrimSpace(text)
	return name, index, located && name == ""
}

// reportSupervisorNames 用途 从报告安全责任章节读取直接负责的主管人员。
// 参数 doc 为定级报告原件及按顺序读取的段落或表格行。
// 返回值 能明确对应该角色的实填姓名及定位。
func reportSupervisorNames(doc Document) []value {
	lines := actualProtectionLines(doc.Lines)
	sectionFound := slices.ContainsFunc(lines, func(line Line) bool {
		return isSafetyResponsibilitySection(fieldText(line.Text))
	})
	inSection := !sectionFound
	var supervisors []value
	for index, line := range lines {
		text := fieldText(line.Text)
		switch {
		case isSafetyResponsibilitySection(text):
			inSection = true
			continue
		case sectionFound && headingPrefix.MatchString(text) &&
			!reportSupervisorHeading.MatchString(headingPrefix.ReplaceAllString(text, "")):
			inSection = false
		}
		if !inSection && (doc.Lines[index].Structure == nil || !strings.Contains(doc.Lines[index].Structure.Section, "安全责任")) {
			continue
		}
		if name, side, quote := reportSupervisorNameAt(lines, index); responsibilityNameKey(name) != "" {
			supervisors = append(supervisors, contactValue(doc, lines[side], name, quote))
		}
	}
	return supervisors
}

// isSafetyResponsibilitySection 用途 识别定级报告的安全责任章节标题。
// 参数 text 为原件中独占一行的标题候选。
// 返回值 安全责任一节的真实标题返回真。
func isSafetyResponsibilitySection(text string) bool {
	text = headingPrefix.ReplaceAllString(text, "")
	text = strings.TrimRight(text, " ：:")
	return text == "安全责任" || text == "网络安全责任"
}

// reportSupervisorNameAt 用途 识别专用字段或明确任命语句内的主管人员姓名。
// 参数 lines 为排除模板例句的报告正文，index 为候选行。
// 返回值 姓名、原件行号及包含责任角色的实际摘录。
func reportSupervisorNameAt(lines []Line, index int) (string, int, string) {
	text := headingPrefix.ReplaceAllString(fieldText(lines[index].Text), "")
	if label := reportSupervisorHeading.FindString(text); label != "" {
		name := strings.TrimSpace(text[len(label):])
		if name == "" && index+1 < len(lines) {
			index++
			name = fieldText(lines[index].Text)
			text += " " + name
		}
		if stop := strings.IndexAny(name, "（(，,"); stop >= 0 {
			name = name[:stop]
		}
		return strings.TrimSpace(name), index, text
	}
	for _, pattern := range []*regexp.Regexp{reportSupervisorClause, reportSupervisorByClause} {
		if match := pattern.FindStringSubmatch(text); match != nil && !supervisorAppointmentNegated(match[0]) {
			return strings.TrimSpace(match[1]), index, match[0]
		}
	}
	return "", index, ""
}

var supervisorDepartmentPrefix = regexp.MustCompile(`^\p{Han}{1,30}(?:办公室|工作组|中心|部|处|科|室|组)$`)

// reportSupervisorQuoteMatches 用途 校验部门和姓名连写的正式任命引文。
// 参数 name 为模型提取的姓名，quote 为已定位到 R05 的连续原文，source 为原文块。
// 返回值 姓名是任命句完整主体或紧邻明确部门后缀、且职责表述未被否定时为真。
func reportSupervisorQuoteMatches(name, quote, source string) bool {
	key := responsibilityNameKey(name)
	if key == "" || supervisorAppointmentNegated(source) || causalExampleText.MatchString(source) {
		return false
	}
	for _, match := range reportSupervisorNamedClause.FindAllStringSubmatch(quote, -1) {
		subject := strings.Join(strings.Fields(match[1]), "")
		prefix, ok := strings.CutSuffix(subject, strings.Join(strings.Fields(name), ""))
		if ok && (prefix == "" || supervisorDepartmentPrefix.MatchString(prefix)) {
			return true
		}
	}
	return false
}

// supervisorAppointmentNegated 用途 排除否定句式里的主管人员任命。
// 参数 clause 为任命句的完整命中原文。
// 返回值 句中明确写有不是、不为或不担任直接负责的主管人员时为真。
func supervisorAppointmentNegated(clause string) bool {
	return strings.Contains(clause, "不是直接负责") || strings.Contains(clause, "不为直接负责") ||
		strings.Contains(clause, "不担任直接负责")
}

// reportSupervisorNamedByForm 用途 在不带“由”或“负责人：”的任命句主语里确认报告主管人员。
// 参数 doc 为定级报告，contacts 为备案表表一 06、08、10 的姓名，departments 为独立实填的部门。
// 返回值 与候选完整姓名一致的任命原文及定位；部门或姓名无法确认时不用于缺陷判定。
func reportSupervisorNamedByForm(doc Document, contacts []value, departments []string) []value {
	lines := actualProtectionLines(doc.Lines)
	sectionFound := slices.ContainsFunc(lines, func(line Line) bool {
		return isSafetyResponsibilitySection(fieldText(line.Text))
	})
	inSection := !sectionFound
	var supervisors []value
	for index, line := range lines {
		text := fieldText(line.Text)
		switch {
		case isSafetyResponsibilitySection(text):
			inSection = true
			continue
		case sectionFound && headingPrefix.MatchString(text) &&
			!reportSupervisorHeading.MatchString(headingPrefix.ReplaceAllString(text, "")):
			inSection = false
		}
		if !inSection && (doc.Lines[index].Structure == nil || !strings.Contains(doc.Lines[index].Structure.Section, "安全责任")) {
			continue
		}
		for _, match := range reportSupervisorNamedClause.FindAllStringSubmatch(text, -1) {
			if supervisorAppointmentNegated(match[0]) {
				continue
			}
			name := supervisorSubjectName(match[1], departments)
			key := responsibilityNameKey(name)
			if key == "" || !slices.ContainsFunc(contacts, func(contact value) bool {
				return responsibilityNameKey(contact.text) == key
			}) {
				return nil
			}
			supervisors = append(supervisors, contactValue(doc, line, name, strings.TrimSpace(match[0])))
		}
	}
	return supervisors
}

// supervisorSubjectName 用途 在报告任命句主语内按独立的部门全称划定姓名。
// 参数 subject 为完整主语，departments 为备案表可确认的部门全称。
// 返回值 独立切出的完整姓名候选。多个部门前缀导致姓名边界冲突时返回空串。
func supervisorSubjectName(subject string, departments []string) string {
	subject = strings.Join(strings.Fields(subject), "")
	var name string
	matched := false
	for _, department := range departments {
		rest, ok := strings.CutPrefix(subject, strings.Join(strings.Fields(department), ""))
		if !ok {
			continue
		}
		if matched && rest != name {
			return ""
		}
		name, matched = rest, true
	}
	if matched {
		return name
	}
	return subject
}

// filingSupervisorDepartments 用途 读取备案表表一 07、09 独立填写的部门，供报告主语切分。
// 参数 doc 为与报告配对的备案表原件。
// 返回值 可确认的部门全称。旧版文字表仅在唯一表一中取对应栏目实填。
func filingSupervisorDepartments(doc Document) []string {
	const headings = "网络安全责任部门|数据安全管理部门"
	if tables := filingSubcheckTables(doc, 1); len(tables) == 1 && !tables[0].rows[0].Legacy {
		var departments []string
		for _, heading := range strings.Split(headings, "|") {
			input := branchFieldInput(doc, tables[0].rows, heading)
			if input.known && branchActualValue(input.text) {
				departments = append(departments, input.text)
			}
		}
		return departments
	}
	return legacySupervisorDepartments(doc.Lines, headings)
}

// legacySupervisorDepartments 用途 从唯一旧版表一的逐段正文定位部门实填。
// 参数 lines 为备案表正文，headings 为可提供部门全称的栏目。
// 返回值 与部门栏目同段或紧随标签的实填；表一范围不唯一时为空。
func legacySupervisorDepartments(lines []Line, headings string) []string {
	captions := filingFormCaptions(lines)
	var body []Line
	for i, caption := range captions {
		if caption.number != 1 {
			continue
		}
		if body != nil {
			return nil
		}
		end := len(lines)
		if i+1 < len(captions) {
			end = captions[i+1].at
		}
		body = lines[caption.end+1 : end]
	}
	var departments []string
	for _, heading := range strings.Split(headings, "|") {
		if name := legacySupervisorDepartment(body, heading); name != "" {
			departments = append(departments, name)
		}
	}
	return departments
}

// legacySupervisorDepartment 用途 在表一确认某个部门栏目只有一处可取值的位置。
// 参数 body 为表一正文，heading 为 07 或 09 的栏目名。
// 返回值 可辨读的部门全称，重复栏目、空白或缺少栏目时为空。
func legacySupervisorDepartment(body []Line, heading string) string {
	var name string
	found := false
	for i, line := range body {
		matched, inline, text := branchLabel(fieldText(line.Text), heading)
		if !matched {
			continue
		}
		if found {
			return ""
		}
		found = true
		if !inline && i+1 < len(body) {
			text = fieldText(body[i+1].Text)
		}
		_, isLabel := legacyFormField(legacyFormRowFields[1], legacyFormStopFields[1], text)
		if !isLabel && !strings.ContainsRune(text, '�') && branchActualValue(text) {
			name = text
		}
	}
	return name
}

// contactValue 用途 保留实填姓名、来源位置及已脱敏的原件引文。
// 参数 doc、line 为来源与行，name、quote 为实际姓名和原件文字。
// 返回值 可用于同对象比对的原件字段。
func contactValue(doc Document, line Line, name, quote string) value {
	return value{text: name, source: doc.evidenceAt(line.Location, evidenceQuote(quote))}
}

// responsibilityNameKey 用途 归一姓名排版并排除空白、占位和角色名。
// 参数 text 为原件中获得的姓名候选。
// 返回值 可用于确定性比较的姓名，证据不足时为空。
func responsibilityNameKey(text string) string {
	key := strings.Map(func(ch rune) rune {
		if unicode.IsSpace(ch) || unicode.Is(unicode.Cf, ch) {
			return -1
		}
		return unicode.ToLower(ch)
	}, text)
	if !filled(key) || !responsibilityPersonName.MatchString(key) ||
		strings.ContainsAny(key, "某×") || strings.Contains(key, "负责人") {
		return ""
	}
	switch key {
	case "姓名", "联系人", "责任人", "主管人员", "未填写", "未填", "未提供", "待确认", "待定", "不详", "无", "略", "xx":
		return ""
	case "技术总监", "安全总监", "项目经理", "管理员", "部门主管", "主任", "副主任":
		return ""
	}
	return key
}
