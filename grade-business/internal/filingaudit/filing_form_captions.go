package filingaudit

import (
	"regexp"
	"slices"
	"strings"
)

var filingTableTitles = [...]string{
	"", "单位基本情况", "定级对象情况", "定级对象定级情况",
	"新技术新应用场景", "定级对象提交材料情况", "数据摸底调查表",
}
var filingTableLabels = [...]string{"", "表一", "表二", "表三", "表四", "表五", "表六"}

const filingCaptionFraction = `[（(]\s*([0-9０-９]*)\s*[/／]\s*([0-9０-９]*)\s*[）)]`

var filingCaptionPage = regexp.MustCompile(`^表[一二三四五六]\s*` + filingCaptionFraction)
var splitFilingLabel = regexp.MustCompile(`^表[一二三四五六](?:\s*` + filingCaptionFraction + `)?$`)
var splitFilingPage = regexp.MustCompile(`^` + filingCaptionFraction + `$`)

type filingFormCaption struct {
	number, at, end int
	text            string
}

// filingTableNumber 用途 从单段正式标题识别备案表表号。
// 参数 caption 为去除排版间隔的已读标题。
// 返回值 表一至表六的数字序号，无法识别时为零。
func filingTableNumber(caption string) int {
	for n := 1; n < len(filingTableLabels); n++ {
		if strings.HasPrefix(caption, filingTableLabels[n]) && strings.Contains(caption, filingTableTitles[n]) {
			return n
		}
	}
	return 0
}

// filingFormCaptions 用途 识别正文的正式题签及 Word 拆开的表号、页码与标题。
// 参数 lines 为同一备案表原件的顺序段落。
// 返回值 按原件顺序记录的题签和首尾段号，说明段和表内文字不作为题签。
func filingFormCaptions(lines []Line) []filingFormCaption {
	var captions []filingFormCaption
	for i, line := range lines {
		if line.Structure != nil && line.Structure.Table != 0 {
			continue
		}
		text := fieldText(line.Text)
		if n := filingTableNumber(comparable(text)); n != 0 {
			captions = append(captions, filingFormCaption{number: n, at: i, end: i, text: text})
		} else if caption, ok := splitFilingCaption(lines, i, comparable(text)); ok {
			captions = append(captions, caption)
		}
	}
	return captions
}

// splitFilingCaption 用途 复原相邻正文中的表号、可选页码和官方表名。
// 参数 lines 为原件段落，end 为标题位置，title 为归一化后的片段。
// 返回值 表号与标题确实配对的题签，不跨表格或其他正文向前借用表号。
func splitFilingCaption(lines []Line, end int, title string) (filingFormCaption, bool) {
	n := slices.Index(filingTableTitles[1:], title) + 1
	if n == 0 {
		return filingFormCaption{}, false
	}
	page := ""
	for i := end - 1; i >= max(0, end-4); i-- {
		if cell := lines[i].Structure; cell != nil && cell.Table != 0 {
			break
		}
		part := fieldText(lines[i].Text)
		switch {
		case part == "":
			continue
		case page == "" && splitFilingPage.MatchString(part):
			page = part
		case splitFilingLabel.MatchString(part):
			if strings.HasPrefix(part, filingTableLabels[n]) && (page == "" || part == filingTableLabels[n]) {
				return filingFormCaption{number: n, at: i, end: end, text: part + page + fieldText(lines[end].Text)}, true
			}
			return filingFormCaption{}, false
		default:
			return filingFormCaption{}, false
		}
	}
	return filingFormCaption{}, false
}

// filingCaptionNumbers 用途 提供表内规则使用的题签起点和表号。
// 参数 lines 为按原件顺序排列的备案表段落。
// 返回值 题签起始下标到表号的映射。
func filingCaptionNumbers(lines []Line) map[int]int {
	numbers := make(map[int]int)
	for _, caption := range filingFormCaptions(lines) {
		numbers[caption.at] = caption.number
	}
	return numbers
}

// pageEvidence 用途 返回题签中真实写有页码分量的段落作为证据。
// 参数 doc 为题签归属的备案表原件。
// 返回值 不拼接段落的单处引用。
func (caption filingFormCaption) pageEvidence(doc Document) Evidence {
	for _, line := range doc.Lines[caption.at : caption.end+1] {
		if filingCaptionPage.MatchString(fieldText(line.Text)) || splitFilingPage.MatchString(fieldText(line.Text)) {
			return filingLineEvidence(doc, line, line.Text)
		}
	}
	return Evidence{}
}
