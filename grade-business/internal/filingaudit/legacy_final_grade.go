package filingaudit

import (
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

var legacyGradeTableCaption = regexp.MustCompile(
	`^表[二三]\s*(?:[（(]\s*([0-9０-９]*)\s*[/／]\s*([0-9０-９]*)\s*[）)]\s*)?` +
		`定级对象(?:定级)?情况$`)
var legacyFinalGradeOption = regexp.MustCompile(`([☑☒✓✔√□☐])\s*(?:[0-9０-９]{2}\s*)?(第[一二三四五1-5]级)\s*`)

type legacyFinalGradeLocation struct {
	tableTwo   int
	tableThree int
	tableEnd   int
}

// legacyFinalProtectionReceipt 用途 为版式清楚的旧版备案表比较表三03与同对象报告R14。
// 参数 docs 为本轮完整主材料及辅助材料。
// 返回值 只有双方实际值及对象均可定位时才生成最终保护等级字段回执。
func legacyFinalProtectionReceipt(docs []Document) (AuditSubcheck, bool) {
	formDoc, reportDoc := uniqueFilingReportPair(docs)
	if formDoc == nil || reportDoc == nil || formDoc.UnreadableReason != "" || reportDoc.UnreadableReason != "" ||
		!strings.EqualFold(path.Ext(formDoc.FileName), ".doc") ||
		!separateMaterialSources(formDoc.evidenceAt("", ""), reportDoc.evidenceAt("", "")) ||
		hasAmbiguousObjectNumbers(docs) || !compatibleReportedLevelObjects(*formDoc, *reportDoc) {
		return AuditSubcheck{}, false
	}
	// LibreOffice 转换的 DOC 已带真实表格结构，直接复用结构化取证。
	if slices.ContainsFunc(formDoc.Lines, func(line Line) bool {
		return line.Structure != nil && line.Structure.Table != 0
	}) {
		if !semanticSameNamedUnit(*formDoc, *reportDoc) {
			return AuditSubcheck{}, false
		}
		object, _ := uniqueSemanticCoreValue(*formDoc, coreObjectNames(*formDoc), comparable)
		left, formRef := uniqueSemanticCoreValue(*formDoc, coreFinalLevels(*formDoc), levelValue)
		right, reportRef := uniqueSemanticCoreValue(*reportDoc, coreFinalLevels(*reportDoc), levelValue)
		return finalProtectionReceipt(*formDoc, object, left, right, formRef, reportRef)
	}
	scope, ok := locateLegacyFinalGrade(*formDoc)
	if !ok {
		return AuditSubcheck{}, false
	}
	object := legacyGradeFormObject(*formDoc, scope)
	formGrade, formRef := legacyGradeFormValue(*formDoc, scope, object)
	reportGrade, reportRef := legacyGradeReportValue(*reportDoc, object)
	return finalProtectionReceipt(*formDoc, object, formGrade, reportGrade, formRef, reportRef)
}

// locateLegacyFinalGrade 用途 从无 Word 单元格结构的旧 DOC 划定唯一表二、表三的段落范围。
// 参数 doc 为本批唯一备案表原件，按栏名补出的旧版逻辑行不影响段落范围。
// 返回值 两表显式标题和表三截止位置，重复、乱序或存在多对象表次时返回假。
func locateLegacyFinalGrade(doc Document) (legacyFinalGradeLocation, bool) {
	scope := legacyFinalGradeLocation{tableTwo: -1, tableThree: -1, tableEnd: len(doc.Lines)}
	for _, line := range doc.Lines {
		if line.FormRow != nil && !line.FormRow.Legacy ||
			line.Structure != nil && line.Structure.Table != 0 {
			return scope, false
		}
	}
	for _, heading := range filingFormCaptions(doc.Lines) {
		switch heading.number {
		case 2, 3:
			caption := legacyGradeTableCaption.FindStringSubmatch(heading.text)
			if len(caption) != 3 || caption[1] != "" && comparable(caption[1]) != "1" ||
				caption[2] != "" && comparable(caption[2]) != "1" {
				return scope, false
			}
			if heading.number == 2 && scope.tableTwo == -1 {
				scope.tableTwo = heading.end
			} else if heading.number == 3 && scope.tableThree == -1 {
				scope.tableThree = heading.end
			} else {
				return scope, false
			}
		case 4, 5, 6:
			if scope.tableThree >= 0 && scope.tableEnd == len(doc.Lines) {
				scope.tableEnd = heading.at
			}
		}
	}
	return scope, scope.tableTwo >= 0 && scope.tableThree > scope.tableTwo+3
}

// legacyGradeFormObject 用途 核对表二开头的显式对象名称、实填及下一编号题签。
// 参数 doc 为备案表，scope 为已确认的表二至表三边界。
// 返回值 按实际栏目取到的唯一对象名称，题签与值并非连续原文时为空。
func legacyGradeFormObject(doc Document, scope legacyFinalGradeLocation) string {
	front := doc.Lines[scope.tableTwo : scope.tableTwo+4]
	label := comparable(fieldText(front[1].Text))
	next := comparable(fieldText(front[3].Text))
	object := dateObjectName(fieldText(front[2].Text))
	if !consecutiveLegacyGradeParagraphs(front) || object == "" ||
		!slices.Contains(filingTableTwoNameLabels, strings.TrimPrefix(label, "01")) ||
		!slices.Contains(labels["object"], strings.TrimPrefix(next, "02")) {
		return ""
	}
	return object
}

// legacyGradeFormValue 用途 只读取表三唯一最终等级题签和下一字段围合的实填勾选。
// 参数 doc、scope 为原件与唯一表三，object 为表二的唯一对象名称。
// 返回值 唯一已勾选等级和原文行，空值、跨段、图像承载或多个题签时为空。
func legacyGradeFormValue(doc Document, scope legacyFinalGradeLocation, object string) (string, Evidence) {
	lines := doc.Lines[scope.tableThree+1 : scope.tableEnd]
	if object == "" || !legacyGradeTableObjectMatches(lines, object) {
		return "", Evidence{}
	}
	index := -1
	for i, line := range lines {
		if filingProtectionPartIndex(line.Text) != 2 {
			continue
		}
		if index >= 0 {
			return "", Evidence{}
		}
		index = i
	}
	if index < 0 || index+2 >= len(lines) {
		return "", Evidence{}
	}
	end := index + 2
	if fieldText(lines[end].Text) == "" {
		end++
	}
	if end >= len(lines) || comparable(fieldText(lines[end].Text)) != "定级时间" ||
		!consecutiveLegacyGradeParagraphs(lines[index:end+1]) {
		return "", Evidence{}
	}
	line := lines[index+1]
	grade, quote := legacyGradeSelection(fieldText(line.Text))
	return grade, filingLineEvidence(doc, line, quote)
}

// legacyGradeTableObjectMatches 用途 核对旧表三若自带对象题签时与表二的对象是否相同。
// 参数 lines 为当前表三真实正文，object 为表二已核名称。
// 返回值 未单列对象或所有明确对象描述均指向同一对象时为真。
func legacyGradeTableObjectMatches(lines []Line, object string) bool {
	for i, line := range lines {
		label := comparable(fieldText(line.Text))
		if !slices.Contains(filingTableTwoNameLabels, label) {
			continue
		}
		if i+1 == len(lines) || !consecutiveLegacyGradeParagraphs(lines[i:i+2]) ||
			dateObjectName(fieldText(lines[i+1].Text)) != object {
			return false
		}
	}
	return true
}

// consecutiveLegacyGradeParagraphs 用途 确认相邻题签和值没有被截取、跨页拼接或混入图片。
// 参数 lines 为需要作为一个原件读取单元的连续段落。
// 返回值 所有段落都有顺序相连的 Word 定位且只承载可读文字时为真。
func consecutiveLegacyGradeParagraphs(lines []Line) bool {
	first := originalWordAnchor(lines[0]).Paragraph
	if first == 0 {
		return false
	}
	for i, line := range lines {
		if originalWordAnchor(line).Paragraph != first+i || len(line.WordImages) != 0 || len(line.TopologyImages) != 0 {
			return false
		}
	}
	return true
}

// legacyGradeSelection 用途 对旧版表三最终等级的完整有序勾选行读取唯一实勾。
// 参数 text 为已绑定表三03题签和值栏后的实际文字。
// 返回值 等级和值的原文片段。只读到一项、级别断档或多勾时为空。
func legacyGradeSelection(text string) (string, string) {
	options := legacyFinalGradeOption.FindAllStringSubmatchIndex(text, -1)
	if len(options) != 4 && len(options) != 5 {
		return "", ""
	}
	var grade, quote string
	offset := 0
	for i, option := range options {
		if strings.TrimSpace(text[offset:option[0]]) != "" ||
			levelValue(text[option[4]:option[5]]) != strconv.Itoa(6-len(options)+i) {
			return "", ""
		}
		if strings.ContainsAny(text[option[2]:option[3]], "☑☒✓✔√") {
			if grade != "" {
				return "", ""
			}
			grade = levelValue(text[option[4]:option[5]])
			quote = strings.TrimSpace(text[option[0]:option[1]])
		}
		offset = option[1]
	}
	if strings.TrimSpace(text[offset:]) != "" {
		return "", ""
	}
	return grade, quote
}

// legacyGradeReportValue 用途 绑定 R14 同一实际结论行的对象和最终安全等级。
// 参数 doc 为本批报告，object 为表二唯一可定位的定级对象。
// 返回值 同一结论行中唯一的最终值及实填格原文。
func legacyGradeReportValue(doc Document, object string) (string, Evidence) {
	names := reportConclusionNames(doc)
	if object == "" || len(names) != 1 || dateObjectName(names[0].text) != object {
		return "", Evidence{}
	}
	grade, ref := filingCurrentReportGrade(doc)
	anchors := newWordEvidenceIndex([]Document{doc})
	named := anchors[doc.materialKey()][names[0].source.Location]
	value := anchors[doc.materialKey()][ref.Location]
	if named.Table == 0 || value.Table != named.Table || value.Row != named.Row || value.Column == named.Column {
		return "", Evidence{}
	}
	return grade, ref
}
