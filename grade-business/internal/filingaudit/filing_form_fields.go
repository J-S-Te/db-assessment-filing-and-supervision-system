package filingaudit

import (
	"regexp"
	"strings"
)

const filingDistrictCodeDigits = "四位或六位数字"
const filingDistrictCodeRule = "备案表表一行政区划代码只检查实填值是否为" + filingDistrictCodeDigits +
	"，保留前导零（例如 0576、331004）。行政区划代码无需查表、匹配名录、核对归属或位次层级。"
const filingAffiliationRule = "备案表表一隶属关系只核对中央、省、地、县、其他五个框中是否恰好勾选一项，" +
	"任一选项均可。明确漏选或多选判缺陷，勾选标记无法辨认时待核实。"
const filingDatesRule = "备案表表三同一定级对象的定级时间和填表日期必须是同一公历日期。" +
	"忽略空格和日期书写格式差异，分别引用两栏实填原文，缺一栏或读不清时待核实。"
const filingCoverDatesRule = "备案表封面的备案日期和受理日期都可以留空。留空符合要求，无需核实或补填。两栏不参与定级、填表或投运日期比对。"
const affiliationOptionCount = 5

var filingFormFieldLabel = regexp.MustCompile(
	`^(?:[Cc]?0?[45]\s*)?(行政区划代码|行政区划码|定级时间|定级日期|填表日期|填表时间)(?:[：:\s　]+|$)`)
var filingDistrictCode = regexp.MustCompile(`^(?:[0-9０-９]{4}|[0-9０-９]{6})$`)
var filingCodeNextHeading = regexp.MustCompile(`^(?:[Cc]?0?6\s*)?单位负责人(?:[：:\s　]+|$)`)
var filingDateSection = regexp.MustCompile(`^表三\s*(?:[（(][^）)]*[）)]\s*)?定级对象定级情况`)

var otherFilingDateSection = regexp.MustCompile(
	`^表[一二四五六]\s*(?:[（(][^）)]*[）)]\s*)?(?:单位基本情况|定级对象情况|新技术新应用场景|定级对象提交材料情况|数据摸底调查表)`)

var filingAffiliationLabel = regexp.MustCompile(`^(?:11\s*)?(?:单位)?隶属关系(?:[：:\s　]+|$)`)
var filingAffiliationOption = regexp.MustCompile(`([☑☒✓✔√□☐(（]?)\s*0?(1\s*中央|2\s*省|3\s*地|4\s*县|9\s*其他)`)

// filingAffiliationAt 用途 读取表一隶属关系栏及其跨段选项。
// 参数 lines、i 为原件及标签行，heading、inline 为原文标题行及可能同行的选项。
// 返回值 供计数的选项文字、含标签的引文，以及逐段保留位置的选项原文。
func filingAffiliationAt(lines []Line, i int, heading, inline string) (string, string, []Line) {
	before, suffix, boundary := strings.Cut(inline, "单位类型")
	options, quote := strings.TrimSpace(before), heading
	var parts []Line
	if options != "" {
		parts = append(parts, Line{Location: lines[i].Location, Text: options})
	}
	if boundary {
		return options, strings.TrimSuffix(heading, "单位类型"+suffix), parts
	}
	for _, line := range lines[i+1 : min(len(lines), i+1+affiliationOptionCount)] {
		text := fieldText(line.Text)
		text, _, nextField := strings.Cut(text, "单位类型")
		if match := filingAffiliationOption.FindStringIndex(text); match == nil || match[0] != 0 {
			break
		}
		options += " " + text
		quote += " " + text
		parts = append(parts, Line{Location: line.Location, Text: strings.TrimSpace(text)})
		if nextField {
			break
		}
	}
	return strings.TrimSpace(options), quote, parts
}

// districtCodeCheck 用途 核对备案表代码的位数和字符，保留其原始书写。
// 参数 out 为本规则结论，values 为备案表行政区划代码字段。
// 返回值 无。
func districtCodeCheck(out *evaluation, values []value) {
	if len(values) == 0 {
		out.Manual = append(out.Manual, "未提取到表一 05 行政区划代码")
	}
	for _, item := range values {
		out.addEvidence(item.source)
		if !filingDistrictCode.MatchString(strings.Join(strings.Fields(item.text), "")) {
			out.Failed = append(out.Failed, "备案表行政区划代码必须是"+filingDistrictCodeDigits)
			return
		}
	}
	if len(values) != 0 {
		out.Notes = append(out.Notes, "备案表行政区划代码为"+filingDistrictCodeDigits)
	}
}

// affiliationCheck 用途 根据表一可读取的五个方框确认实际勾选数量。
// 参数 out 为本规则结论，values 为各备案表的隶属关系原件。
// 返回值 无。
func affiliationCheck(out *evaluation, values []value) {
	group := out.read(values, strings.TrimSpace)
	if len(group) == 0 {
		out.Manual = append(out.Manual, "无法确认备案表隶属关系的勾选状态")
	}
	for _, options := range group {
		known, checked := affiliationBoxCount(options)
		switch {
		case checked > 1:
			out.Failed = append(out.Failed, "备案表隶属关系勾选多项，应只勾选一项")
		case known < affiliationOptionCount:
			out.Manual = append(out.Manual, "无法确认备案表隶属关系的勾选状态")
		case checked == 0:
			out.Failed = append(out.Failed, "备案表隶属关系未勾选，应勾选一项")
		default:
			out.Notes = append(out.Notes, "备案表隶属关系只勾选一项，符合单选要求")
		}
	}
}

// affiliationBoxCount 用途 统计可辨认的方框和其中已勾选的选项。
// 参数 text 为同一备案表隶属关系栏的可见原文。
// 返回值 可确认状态的选项数和已勾选数。
func affiliationBoxCount(text string) (int, int) {
	boxes := make(map[byte]string, affiliationOptionCount)
	for _, match := range filingAffiliationOption.FindAllStringSubmatch(text, -1) {
		option, mark := match[2][0], match[1]
		if previous, repeated := boxes[option]; repeated && previous != mark {
			mark = ""
		}
		boxes[option] = mark
	}
	known, checked := 0, 0
	for _, mark := range boxes {
		switch mark {
		case "☑", "☒", "✓", "✔", "√":
			known++
			checked++
		case "□", "☐":
			known++
		}
	}
	return known, checked
}

// evaluateFilingFormDates 用途 按备案表原件顺序配对每个定级对象的两个日期栏。
// 参数 out 为本规则结论，docs 为本批材料。
// 返回值 无。
func evaluateFilingFormDates(out *evaluation, docs []Document) {
	for _, doc := range docs {
		if doc.Kind == form {
			evaluateFilingDateFields(out, doc)
		}
	}
}

// evaluateFilingDateFields 用途 在同一份备案表内按表三边界核对两栏日期。
// 参数 out 为审核结论，doc 为带原件定位的单份备案表。
// 返回值 无。
func evaluateFilingDateFields(out *evaluation, doc Document) {
	var classification *value
	withinDateScope, seenDateScope, pending := true, false, false
	actual := actualProtectionLines(doc.Lines)
	tables := filingCaptionNumbers(doc.Lines)
	for index, line := range doc.Lines {
		if actual[index].Text == "" {
			continue
		}
		heading := fieldText(line.Text)
		number := tables[index]
		tableThree := number == 3 || filingDateSection.MatchString(heading)
		if number != 0 || tableThree || otherFilingDateSection.MatchString(heading) {
			if pending {
				checkFilingDatePair(out, classification, nil)
			}
			seenDateScope = seenDateScope || tableThree
			withinDateScope, pending, classification = tableThree, tableThree, nil
			continue
		}
		if !withinDateScope {
			continue
		}
		key, field := filingDateFieldAt(doc, index, actual)
		switch key {
		case "classification_date":
			if classification != nil {
				checkFilingDatePair(out, classification, nil)
			}
			seenDateScope, pending, classification = true, true, field
		case "form_filled_date":
			checkFilingDatePair(out, classification, field)
			seenDateScope, pending, classification = true, false, nil
		}
	}
	if pending || !seenDateScope {
		checkFilingDatePair(out, classification, nil)
	}
}

// filingDateFieldAt 用途 保留表三实填日期及空白日期栏的边界。
// 参数 doc、index、actual 为备案表原件、当前行及排除示例后的同序原件。
// 返回值 日期字段标识和原件值；其他行返回空。
func filingDateFieldAt(doc Document, index int, actual []Line) (string, *value) {
	line := doc.Lines[index]
	heading := headingPrefix.ReplaceAllString(fieldText(line.Text), "")
	match := filingFormFieldLabel.FindStringSubmatch(heading)
	if match == nil {
		return "", nil
	}
	key := auditFieldLabels[match[1]]
	if key != "classification_date" && key != "form_filled_date" {
		return "", nil
	}
	_, raw, quote := fieldAt(doc.Lines, index, auditFieldLabels)
	if quote != "" && quote != fieldText(line.Text) {
		next := doc.Lines[index+1]
		if actual[index+1].Text == "" || !protectionFieldValueFollows(line.Structure, next.Structure) {
			return key, nil
		}
		line, quote = next, fieldText(next.Text)
	}
	return key, &value{raw, doc.evidenceAt(line.Location, evidenceQuote(quote))}
}

// checkFilingDatePair 用途 按日比较同一对象的定级时间和填表日期。
// 参数 out 为本规则结论，classification 和 filledDate 为同一表三记录的两栏。
// 返回值 无。
// dateFieldBlank 用途 识别日期栏只剩模板占位而没有实际数字。
// 参数 field 为已定位的日期值。
// 返回值 有原件位置但没有任何日期数字时为真。
func dateFieldBlank(field *value) bool {
	if field == nil || field.source.Location == "" {
		return false
	}
	text := strings.TrimSpace(field.text)
	return text != "" && !strings.ContainsAny(text, "0123456789０１２３４５６７８９") &&
		strings.ContainsAny(text, "年月日")
}

func checkFilingDatePair(out *evaluation, classification, filledDate *value) {
	var dates [2]string
	for i, field := range []*value{classification, filledDate} {
		if field != nil && field.source.Location != "" {
			out.read([]value{*field}, strings.TrimSpace)
			dates[i] = dateValue(field.text)
		}
	}
	start, end := dates[0], dates[1]
	switch {
	case start == "" || end == "":
		if dateFieldBlank(classification) || dateFieldBlank(filledDate) {
			out.Failed = append(out.Failed, "备案表定级时间或填表日期未填写")
		} else {
			out.Manual = append(out.Manual, "备案表定级时间或填表日期缺少可核对的完整日期")
		}
	case start != end:
		out.Failed = append(out.Failed, "备案表定级时间与填表日期不一致（"+start+" 与 "+end+"）")
	}
}
