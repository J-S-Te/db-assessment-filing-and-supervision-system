package filingaudit

import (
	"regexp"
	"slices"
	"strings"
)

const filingEmptyTemplateMessage = "尚未提供待审核的备案表"

var filingUnwrittenValue = regexp.MustCompile(
	`(?i)^\s*[　：:()（）【】]*\s*(?:[_＿—\-\s]+|X{2,}|请填写|请注明|待填写)?\s*[　：:()（）【】]*\s*$`)
var filingTemplateHeading = regexp.MustCompile(
	`^(?:填\s*表\s*说\s*明|填写说明|网络安全等级保护备案表(?:[（(]2025版[）)])?|表[一二三四五六][\s　]*(?:[（(][^）)]*[）)][\s　]*)?(?:单位基本情况|定级对象情况|定级对象定级情况|新技术新应用场景|定级对象提交材料情况|数据摸底调查表))$`)
var filingUnmarkedOption = regexp.MustCompile(
	`^\s*[□☐]\s*(?:[0-9０-９]{1,3}[\s.．、]*)?(?:有|无|是|否|本地|本地市|本省|跨省|跨地市|全国|(?:本)?单位内部人员|社会公众(?:人员)?|两者均包括)(?:\s*[（(][\s_＿]+(?:个(?:省|地市)?)?[）)])?\s*$`)
var firstFilingFieldNumber = regexp.MustCompile(`^[0-9０-９]{2}$`)

// filingFormIsEmptyTemplate 用途 只在已识别的 Word 表格全部可确认未填时识别空模板。
// 参数 doc 为保留原文和结构坐标的材料。
// 返回值 没有填报或未知内容、且确有可辨识备案表结构时为真。
func filingFormIsEmptyTemplate(doc Document) bool {
	if doc.Kind != form || doc.UnreadableReason != "" || len(doc.Images)+len(doc.VisualGaps) != 0 {
		return false
	}
	covered := make([]bool, len(doc.Lines))
	var hasTable bool
	for _, line := range doc.Lines {
		if len(line.WordImages)+len(line.CertificateImages)+len(line.TopologyImages) != 0 {
			return false
		}
		if line.FormRow != nil {
			if !markUnfilledTemplateRow(line.FormRow.Cells, covered) {
				return false
			}
			hasTable = true
		}
	}
	for i, line := range doc.Lines {
		if !covered[i] && !filingTemplateHeading.MatchString(fieldText(line.Text)) &&
			!filingUnwrittenValue.MatchString(fieldText(line.Text)) {
			return false
		}
	}
	return hasTable
}

// markUnfilledTemplateRow 用途 确认每格都是可识别栏名或空白模板并记录其段落范围。
// 参数 cells 为当前原件行的表格单元格，covered 记录确认过的原件段落。
// 返回值 整行都读取成功且没有可视为实填或布局未知的内容时为真。
func markUnfilledTemplateRow(cells []filingFormCell, covered []bool) bool {
	if len(cells) < 2 {
		return false
	}
	labelIndex := 0
	if firstFilingFieldNumber.MatchString(fieldText(cells[0].Text)) {
		labelIndex = 1
	}
	if labelIndex == len(cells)-1 || !filingTemplateLabel(cells[labelIndex].Text) {
		return false
	}
	for i, cell := range cells {
		if cell.Line < 0 || cell.End > len(covered) || cell.Line >= cell.End {
			return false
		}
		if i > labelIndex && !filingTemplateOptionOrBlank(cell.Text) {
			return false
		}
		for index := cell.Line; index < cell.End; index++ {
			covered[index] = true
		}
	}
	return true
}

// filingTemplateLabel 用途 匹配现有的备案字段标签，避免把实际文字当模板。
// 参数 text 为已定位的单元格文字。
// 返回值 单元格只有现有已知标签时为真。
func filingTemplateLabel(text string) bool {
	text = headingPrefix.ReplaceAllString(fieldText(text), "")
	if key := auditFieldLabels[text]; key != "" {
		return true
	}
	name := comparable(text)
	return slices.ContainsFunc(filingDetailLabels, func(spec filingDetailField) bool {
		return slices.Contains(spec.labels, name)
	})
}

// filingTemplateOptionOrBlank 用途 确认已定位值格只包含空白占位或已知未选模板项。
// 参数 text 为已定位的值格原文。
// 返回值 缺少未知文字、实际选项或填写内容时为真。
func filingTemplateOptionOrBlank(text string) bool {
	text = fieldText(text)
	if filingUnwrittenValue.MatchString(text) {
		return true
	}
	if !strings.HasPrefix(text, "□") && !strings.HasPrefix(text, "☐") {
		return false
	}
	options := strings.FieldsFunc(text, func(char rune) bool { return char == '□' || char == '☐' })
	return len(options) > 0 && !slices.ContainsFunc(options, func(option string) bool {
		return !filingUnmarkedOption.MatchString("□" + option)
	})
}
