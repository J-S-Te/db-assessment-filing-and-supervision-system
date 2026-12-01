package cases

import (
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"grade-business/internal/filingaudit"
)

const (
	directAuditForm   = "filing_form"
	directAuditReport = "classification_report"
)

type directAuditHeading struct {
	kind      string
	index     int
	body      bool
	tentative bool
}

var directAuditSectionNumber = regexp.MustCompile(`^(?:[一二三四五六七八九十0-9]+[、.．]|[（(][一二三四五六七八九十0-9]+[）)])`)
var directAuditContentsPage = regexp.MustCompile(`(?:\.{2,}|．{2,}|·{2,}|…+|⋯+|[\t 　]+)[0-9０-９]+\s*$`)
var directAuditReferencePrefix = regexp.MustCompile(
	`^(?:请(?:参|见|使用|填写|填报|提交|阅读)|关于|参[照见阅考看]|见[附下后]|详见|另[附见]|所附|随附|填[写报]|依据|根据|提交|可查阅|适用模板|模板名称)`,
)
var directAuditUnitName = regexp.MustCompile(`^.{2,}(?:公司|集团|政府|委员会|中心|学院|大学|学校|医院|银行|研究院|事务所|办公室|协会|局|厅|部|处)$`)
var directAuditObjectName = regexp.MustCompile(`^.{2,}(?:系统|平台|网站|网络|应用|程序|数据库|设施|资源)$`)
var directAuditReportFact = regexp.MustCompile(
	`^.+(?:负责|承担|部署(?:在|于)|运行于|用于|涵盖|包含|包括|提供|承载|定为|确定为).+|^由.+(?:建设|运营|运维|负责|管理)`,
)
var directAuditFormNumber = regexp.MustCompile(`^[A-Z0-9-]{5,}$`)
var directAuditFormDate = regexp.MustCompile(`^[0-9]{4}(?:年|[-./])[0-9]{1,2}(?:月|[-./])`)
var directAuditCreditCode = regexp.MustCompile(`^[A-Z0-9]{18}$`)

// routeDirectAuditDocument 按正文判定直传材料，并为未能确定的归属保留核验说明。
// 参数 doc 为单次读取的直传原件，remaining 为剩余可处理的逻辑材料件数。
// 返回值 可读且不重叠的材料范围，或原件的待核记录。
func routeDirectAuditDocument(doc filingaudit.Document, remaining int) []filingaudit.Document {
	headings, unresolvedContents := directAuditHeadings(doc.Lines)
	confirmed := confirmedDirectAuditHeadings(headings)
	switch len(confirmed) {
	case 2:
		return splitDirectAuditDocument(doc, confirmed, headings, remaining)
	case 1:
		return []filingaudit.Document{isolateDirectAuditDocument(doc, confirmed[0], headings, true)}
	}
	if len(headings) == 0 {
		if kind := supplementalHeadingKind(doc.Lines); kind != "" {
			doc.Kind = kind
			return []filingaudit.Document{doc}
		}
	}
	if len(confirmed) == 0 && unresolvedContents {
		doc.UnreadableReason = "直传文档只识别到目录或待核标题，未读到能确认主材料类别的正文依据"
		return []filingaudit.Document{doc}
	}
	if len(headings) != 0 {
		compatible := !headings[0].tentative && headings[0].index < 30 && !slices.ContainsFunc(headings, func(heading directAuditHeading) bool {
			return heading.kind != headings[0].kind
		})
		if compatible {
			doc.Kind = headings[0].kind
		} else {
			doc.UnreadableReason = "直传文档的主材料标题或次序不足以确认独立正文范围"
		}
		return []filingaudit.Document{doc}
	}
	// 主件标题和目录归属优先，剩余直传附件沿用独立辅助材料的识别规则。
	switch kind := auditMaterialKind("", doc.FileName); kind {
	case filingaudit.ExpertOpinion, filingaudit.AuthorizationLetter:
		doc.Kind = kind
		return []filingaudit.Document{doc}
	case directAuditForm, directAuditReport:
		doc.Kind = kind
	}
	if doc.UnreadableReason == "" {
		doc.UnreadableReason = "直传文档未读到可确认的备案表或定级报告正式标题，材料类别待核"
	}
	return []filingaudit.Document{doc}
}

// isolateDirectAuditDocument 划出单份可确认正文，并记录未确认标题的位置。
// 参数 doc、anchor、headings 为原件、已确认标题及按原件顺序的候选标题，first 表示首份已确认正文。
// 返回值 只含已确认正文的材料，以及有疑义位置的说明。
func isolateDirectAuditDocument(doc filingaudit.Document, anchor directAuditHeading,
	headings []directAuditHeading, first bool,
) filingaudit.Document {
	doc.Kind = anchor.kind
	start, end := 0, len(doc.Lines)
	var before, after string
	var uncertain bool
	for _, heading := range headings {
		if heading.kind == anchor.kind {
			continue
		}
		if heading.index > anchor.index {
			end = directAuditDocumentStart(doc.Lines, heading, anchor.index+1)
			if !heading.body {
				after, uncertain = doc.Lines[heading.index].Location, true
			}
			break
		}
		start = directAuditDocumentStart(doc.Lines, anchor, heading.index+1)
		if first && !heading.body {
			before, uncertain = doc.Lines[heading.index].Location, true
		}
	}
	if start > 0 || end < len(doc.Lines) {
		doc.Lines = doc.Lines[start:end:end]
		// 取证必须使用划分后的锚点，附件级证据无法对应裁剪后的正文。
		doc.Images, doc.LocalTopologyText, doc.VisualGaps = nil, nil, nil
	}
	if uncertain {
		position := strings.Trim(before+"、"+after, "、")
		if position != "" {
			position = "在原件" + position + "附近"
		}
		doc.UnreadableReason = "直传文档" + position + "出现另一类主材料标题，无法确认其独立正文范围"
	}
	return doc
}

// confirmedDirectAuditHeadings 汇集有对应正文相互印证且不同类别交替的标题。
// 参数 headings 为按原件顺序出现的候选标题。
// 返回值 每个连续类别的首个已印证标题，后续同类重复页眉不形成独立范围。
func confirmedDirectAuditHeadings(headings []directAuditHeading) []directAuditHeading {
	var confirmed []directAuditHeading
	for _, heading := range headings {
		if heading.body && (len(confirmed) == 0 || confirmed[len(confirmed)-1].kind != heading.kind) {
			confirmed = append(confirmed, heading)
		}
	}
	return confirmed
}

// splitDirectAuditDocument 划分合订材料并排除未能确认归属的独立范围。
// 参数 doc、confirmed、headings、remaining 为原件、两份已确认标题、全部候选标题和可用件数。
// 返回值 保留原件名和原始位置的两个不重叠逻辑范围。
func splitDirectAuditDocument(doc filingaudit.Document, confirmed, headings []directAuditHeading,
	remaining int,
) []filingaudit.Document {
	firstDoc := isolateDirectAuditDocument(doc, confirmed[0], headings, true)
	secondDoc := isolateDirectAuditDocument(doc, confirmed[1], headings, false)
	firstDoc.ScopeID, secondDoc.ScopeID = firstDoc.Kind, secondDoc.Kind
	if remaining < 2 {
		secondDoc.Lines = nil
		if secondDoc.UnreadableReason != "" {
			secondDoc.UnreadableReason += "。"
		}
		secondDoc.UnreadableReason += "合订原件中的此范围超过本批读取件数上限"
	}
	return []filingaudit.Document{firstDoc, secondDoc}
}

// directAuditDocumentStart 找到标题之前可确认属于同一备案表的封面编号行。
// 参数 lines、heading、earliest 为原件行、材料标题和允许回溯到的最早位置。
// 返回值 该材料在原件中的正文起点。
func directAuditDocumentStart(lines []filingaudit.Line, heading directAuditHeading, earliest int) int {
	if heading.kind != directAuditForm {
		return heading.index
	}
	// 2025 版备案表封面的备案表编号位于标题上方。
	for i := heading.index - 1; i >= max(earliest, heading.index-12); i-- {
		text := strings.Join(strings.Fields(lines[i].Text), "")
		if strings.HasPrefix(text, "备案表编号：") || strings.HasPrefix(text, "备案表编号:") || text == "备案表编号" {
			return i
		}
		if strings.Trim(text, "０１２３４５６７８９0123456789_＿☐□") != "" {
			break
		}
	}
	return heading.index
}

// directAuditHeadings 从原件正文按顺序收集独立标题和紧随它的正文线索。
// 参数 lines 为保持物理位置的原件行。
// 返回值 可用于分类的标题及其位置，以及是否仍未确认离开目录。
func directAuditHeadings(lines []filingaudit.Line) ([]directAuditHeading, bool) {
	var headings []directAuditHeading
	var inContents bool
	var following int
	for index, line := range lines {
		text := strings.TrimSpace(line.Text)
		if text == "" {
			continue
		}
		compact := strings.Join(strings.Fields(text), "")
		if directAuditContentsTitle(compact) {
			inContents = true
			continue
		}
		if inContents && directAuditContentsPage.MatchString(text) {
			continue
		}
		kind := directAuditTitle(line)
		label, _ := directAuditBodyField(compact)
		body := directAuditBodyKind(label)
		if inContents {
			if kind != "" {
				matched, confirmed := directAuditBodyAfterContents(lines[index+1:], kind)
				if matched {
					headings = append(headings, directAuditHeading{kind: kind, index: index, body: confirmed, tentative: !confirmed})
					following = 0
				}
				inContents = !confirmed
				continue
			}
			if len(headings) == 0 || headings[len(headings)-1].tentative || headings[len(headings)-1].kind != body {
				continue
			}
			inContents = false
		}
		if kind != "" {
			headings = append(headings, directAuditHeading{kind: kind, index: index})
			following = 0
		} else if len(headings) > 0 && following < 24 {
			current := &headings[len(headings)-1]
			current.body = current.body || current.kind == body
			following++
		}
	}
	return headings, inContents
}

// directAuditContentsTitle 识别明确宣告目录开始的独立行。
// 参数 compact 为去除版面空格的原件行。
// 返回值 该行是目录标题时为真。
func directAuditContentsTitle(compact string) bool {
	switch compact {
	case "目录", "目次", "材料目录", "附件目录":
		return true
	}
	return false
}

// directAuditBodyAfterContents 检查目录之后疑似正式标题是否接有同类实质内容。
// 参数 lines、kind 为标题后的后续原文和待判断类别。
// 返回值 分别标记出现同类章节线索，以及读到足以证实标题的正文。
func directAuditBodyAfterContents(lines []filingaudit.Line, kind string) (matched, confirmed bool) {
	var pendingLabel string
	for _, line := range lines[:min(len(lines), 16)] {
		text := strings.TrimSpace(line.Text)
		if text == "" {
			continue
		}
		if directAuditContentsPage.MatchString(text) {
			return false, false
		}
		compact := strings.Join(strings.Fields(text), "")
		if directAuditContentsTitle(compact) || directAuditTitle(line) != "" {
			return matched, false
		}
		label, value := directAuditBodyField(compact)
		if body := directAuditBodyKind(label); body != "" {
			if body != kind {
				return matched, false
			}
			matched, pendingLabel = true, label
			if directAuditContentsValue(label, value) {
				return true, true
			}
			continue
		}
		if pendingLabel != "" && directAuditContentsValue(pendingLabel, compact) {
			return true, true
		}
		pendingLabel = ""
	}
	return matched, false
}

// directAuditContentsValue 按表单字段或报告章节的实际用途校验实质值。
// 参数 label 和 value 是识别出的字段名，以及同行或紧随其后的原文值。
// 返回值 值具备对应标识、实体名称或报告事实陈述时为真。
func directAuditContentsValue(label, value string) bool {
	if value == "" || directAuditSectionNumber.MatchString(value) || directAuditReferencePrefix.MatchString(value) {
		return false
	}
	name := strings.TrimSuffix(strings.TrimSuffix(value, "（盖章）"), "(盖章)")
	switch label {
	case "备案单位", "受理备案单位", "定级责任单位":
		return directAuditUnitName.MatchString(name)
	case "备案表编号":
		return directAuditFormNumber.MatchString(value)
	case "备案日期":
		return directAuditFormDate.MatchString(value)
	case "单位统一社会信用代码":
		return directAuditCreditCode.MatchString(value)
	case "定级对象名称":
		return directAuditObjectName.MatchString(name)
	case "责任主体":
		return directAuditUnitName.MatchString(name) || directAuditReportFact.MatchString(value)
	}
	return directAuditBodyKind(label) == directAuditReport && directAuditReportFact.MatchString(value)
}

// directAuditTitle 识别独立的正式材料标题，包括报告模板使用的定级对象名称前缀。
// 参数 line 为原件的一段或一行，可附 Word 表格位置。
// 返回值 备案表或定级报告的类别，普通引文、模板名称和目录项返回空。
func directAuditTitle(line filingaudit.Line) string {
	if line.Structure != nil && line.Structure.Table != 0 {
		return ""
	}
	title := strings.TrimSpace(line.Text)
	title = supplementalTitlePrefix.ReplaceAllString(title, "")
	title = filingTemplatePrefix.ReplaceAllString(title, "")
	title = strings.Join(strings.Fields(title), "")
	title = filingTemplateEdition.ReplaceAllString(title, "")
	if utf8.RuneCountInString(title) > 80 || strings.ContainsAny(title, `/\.…。·:：；;、！!？?《》【】`) ||
		strings.HasSuffix(title, "模板") || strings.HasSuffix(title, "模版") {
		return ""
	}
	switch filingPackageCategory(title) {
	case filingPackageForm:
		return directAuditForm
	case filingPackageReport:
		return directAuditReport
	}
	for _, suffix := range []string{"网络安全等级保护定级报告", "信息系统安全等级保护定级报告"} {
		prefix, ok := strings.CutSuffix(title, suffix)
		if ok && prefix != "" && !strings.ContainsAny(prefix, "（）(),，") && !directAuditReferencePrefix.MatchString(prefix) {
			return directAuditReport
		}
	}
	return ""
}

// directAuditBodyField 读取正文行中可能的字段名和同行值。
// 参数 compact 为去除版面空格的原文行。
// 返回值 去掉章节号的字段名与同行值，未分隔时值为空。
func directAuditBodyField(compact string) (string, string) {
	label, value, _ := strings.Cut(strings.ReplaceAll(compact, "：", ":"), ":")
	return directAuditSectionNumber.ReplaceAllString(label, ""), strings.TrimLeft(value, ":")
}

// directAuditBodyKind 判断表封面、表号或报告正文结构能否印证邻近的材料标题。
// 参数 label 为经整理的字段名或章节名。
// 返回值 该正文线索可能印证的主材料类别，非正文线索返回空。
func directAuditBodyKind(label string) string {
	switch label {
	case "备案表编号", "备案单位", "受理备案单位", "备案日期", "填表说明", "单位统一社会信用代码",
		"表一单位基本情况", "表一单位基本信息", "表二定级对象情况", "表三定级对象定级信息":
		return directAuditForm
	case "定级对象描述", "责任主体", "定级对象构成", "定级对象名称", "定级责任单位",
		"安全保护等级确定", "安全保护等级建议", "承载业务", "承载数据", "定级结论", "网络结构拓扑图":
		return directAuditReport
	}
	return ""
}
