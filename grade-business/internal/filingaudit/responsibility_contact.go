package filingaudit

import (
	"regexp"
	"slices"
	"strings"
	"unicode"
)

const filingResponsibilityContactRule = "核对同一定级对象：备案表表一第 08 栏网络安全责任部门联系人姓名，" +
	"必须与定级报告「安全责任」（R05）中直接负责的主管人员姓名相同。" +
	"忽略排版空白，双方姓名明确不同时判缺陷；缺少一方姓名或对象归属无法确认时待核实。" +
	"该比对只看姓名，单位负责人、数据安全管理部门联系人、职务、身份证号码及专家签字均不作为替代。"

var filingContactHeading = regexp.MustCompile(
	`^(?:[Cc]?[0０]?[8８]\s*)?网络安全责任部门联系人(?:[：:\s　]+|$)`)
var contactNameHeading = regexp.MustCompile(`^姓[\s　]*名(?:[：:\s　]+|$)`)
var contactFollowingField = regexp.MustCompile(`职务[／/]职称|办公电话|电子邮件|移动电话|数据安全管理部门`)
var reportSupervisorHeading = regexp.MustCompile(`^直接负责的?主管人员(?:姓名)?\s*(?:[：:]|为|是|\s+|$)\s*`)

const supervisorAppointment = `\s*([^，,。；;（）()：:]{1,80}?)\s*` +
	`(?:[（(]\s*身份证(?:号码|号)?[^）)]{0,80}[）)]\s*)?(?:为|是|担任)\s*直接负责的?主管人员`

var reportSupervisorClause = regexp.MustCompile(`(?:负责人|责任人)\s*[：:]?` + supervisorAppointment)
var reportSupervisorByClause = regexp.MustCompile(`(?:^|[，,])\s*由` + supervisorAppointment)
var responsibilityPersonName = regexp.MustCompile(
	`^(?:\p{Han}(?:[\p{Han}·・]{0,40}\p{Han})?|\p{Latin}[\p{Latin}\p{M}\-’'.·]{0,79})$`)

// evaluateResponsibilityContact 用途 对照同一定级对象两份材料中的实填姓名。
// 参数 out 为审核结论，docs 为本批备案原件。
// 返回值 无。
func evaluateResponsibilityContact(out *evaluation, docs []Document) {
	var formValues, reportValues []value
	for _, doc := range docs {
		switch doc.Kind {
		case form:
			formValues = append(formValues, responsibilityContacts(doc)...)
		case report:
			reportValues = append(reportValues, responsibilityContacts(doc)...)
		}
	}
	formNames := out.read(formValues, responsibilityNameKey)
	reportNames := out.read(reportValues, responsibilityNameKey)
	formDoc, reportDoc := uniqueFilingReportPair(docs)
	switch {
	case len(formNames) == 0 && len(reportNames) == 0:
		out.Manual = append(out.Manual, "缺少备案表第08栏及定级报告安全责任的可核对姓名")
	case len(formNames) == 0:
		out.Manual = append(out.Manual, "备案表第08栏网络安全责任部门联系人姓名无法确认")
	case len(reportNames) == 0:
		out.Manual = append(out.Manual, "定级报告安全责任中直接负责的主管人员姓名无法确认")
	case formDoc == nil || reportDoc == nil || len(formNames) != 1 || len(reportNames) != 1 ||
		!compatibleReportedLevelObjects(*formDoc, *reportDoc):
		out.Manual = append(out.Manual, "请按同一定级对象核对备案表联系人和定级报告安全责任中的姓名")
	case formNames[0] != reportNames[0]:
		message := "备案表网络安全责任部门联系人“" + formValues[0].text +
			"”与定级报告安全责任中直接负责的主管人员“" + reportValues[0].text + "”姓名不一致"
		out.Failed = append(out.Failed, message)
		out.findings = append(out.findings, reviewFinding{Kind: "cross_defect", Field: "responsibility_contact_name", Code: "R05",
			Text: message, Source: "local_rules", Evidence: []Evidence{formValues[0].source, reportValues[0].source}})
	default:
		out.Notes = append(out.Notes, "已核对备案表第08栏联系人与定级报告 R05 主管人员姓名一致")
	}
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
// 返回值 可核对所填姓名及其角色的原件引文。
func responsibilityContactEvidence(doc Document) []Evidence {
	_, refs := valuesFor(responsibilityContacts(doc), responsibilityNameKey)
	return refs
}

// responsibilityContacts 用途 查找指定原件中的当前审核角色及其姓名。
// 参数 doc 为备案表或定级报告。
// 返回值 姓名原文及对应原件定位。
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

// filingContactNames 用途 从第08栏标题定位网络安全责任部门联系人姓名。
// 参数 doc 为备案表原件及按顺序读取的段落或表格行。
// 返回值 第08栏的实填姓名及定位。
func filingContactNames(doc Document) []value {
	var contacts []value
	for index, line := range doc.Lines {
		text := headingPrefix.ReplaceAllString(fieldText(line.Text), "")
		heading := filingContactHeading.FindString(text)
		if heading == "" {
			continue
		}
		name, row := filingContactNameAt(doc.Lines, index, text[len(heading):])
		if responsibilityNameKey(name) == "" {
			continue
		}
		quote := text
		for _, continuation := range doc.Lines[index+1 : row+1] {
			quote += " " + fieldText(continuation.Text)
		}
		contacts = append(contacts, contactValue(doc, doc.Lines[row], name, quote))
	}
	return contacts
}

// filingContactNameAt 用途 读取第08栏同行姓名或紧随标签的姓名单元格。
// 参数 lines 为备案表原文，index 为栏标题位置，inline 为标题后的同行文字。
// 返回值 姓名和其来源行号，无法确定时姓名为空。
func filingContactNameAt(lines []Line, index int, inline string) (string, int) {
	text := strings.TrimSpace(inline)
	if text == "" {
		index++
		if index >= len(lines) {
			return "", index
		}
		text = fieldText(lines[index].Text)
		if !contactNameHeading.MatchString(text) {
			return "", index
		}
	}
	if label := contactNameHeading.FindString(text); label != "" {
		text = strings.TrimSpace(text[len(label):])
		if text == "" && index+1 < len(lines) {
			index++
			text = fieldText(lines[index].Text)
		}
	}
	if next := contactFollowingField.FindStringIndex(text); next != nil {
		text = text[:next[0]]
	}
	return strings.TrimSpace(text), index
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
		if match := pattern.FindStringSubmatch(text); match != nil &&
			!strings.Contains(match[0], "不是直接负责") && !strings.Contains(match[0], "不为直接负责") &&
			!strings.Contains(match[0], "不担任直接负责") {
			return strings.TrimSpace(match[1]), index, match[0]
		}
	}
	return "", index, ""
}

// contactValue 用途 保留实填姓名、来源位置及已脱敏的原件引文。
// 参数 doc、line 为来源与行，name、quote 为实际姓名和原件文字。
// 返回值 可用于同对象比对的原件字段。
func contactValue(doc Document, line Line, name, quote string) value {
	return value{text: name, source: Evidence{AttachmentID: doc.AttachmentID,
		FileName: doc.FileName, Location: line.Location, Quote: evidenceQuote(quote)}}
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
