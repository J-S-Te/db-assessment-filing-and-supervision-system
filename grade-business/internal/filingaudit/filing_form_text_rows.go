package filingaudit

import (
	"path"
	"slices"
	"strings"
)

// legacyFormValue 区分旧版文字层中一个栏目的取值范围。
type legacyFormValue int

const (
	legacyValueSingle legacyFormValue = iota + 1 // 栏名后的第一个非空段
	legacyValueBlock                             // 到下一栏名前的全部非空段
	legacyValueDigits                            // 逐段一格的分格数字
)

// legacyFormRowFields 登记旧版备案表一、表二、表六中需要生成逻辑行的印刷栏名。
// 外层键为表号，内层键为去掉栏号、排版空白和标点后的栏名。
var legacyFormRowFields = map[int]map[string]legacyFormValue{
	1: legacyFormFields(map[legacyFormValue][]string{
		legacyValueSingle: {"单位名称", "定级单位名称", "运营使用单位名称", "备案单位名称",
			"单位统一社会信用代码", "统一社会信用代码", "社会信用代码",
			"行政区划代码", "行政区划码",
			"本次备案的定级对象数量", "本次备案定级对象数量", "本次定级对象数量",
			"定级对象总数", "定级对象总数含本次备案",
			"第一级定级对象数", "第二级定级对象数", "第三级定级对象数",
			"第四级定级对象数", "第五级定级对象数"},
		legacyValueBlock: {"隶属关系", "单位隶属关系"},
	}),
	2: legacyFormFields(map[legacyFormValue][]string{
		legacyValueSingle: {"定级对象", "系统名称", "定级对象名称", "网络名称"},
		legacyValueDigits: {"定级对象编号", "对象编号"},
		legacyValueBlock:  {"定级对象类型", "服务范围", "地理服务范围", "服务对象", "网络性质", "网络互联情况"},
	}),
	6: legacyFormFields(map[legacyFormValue][]string{
		legacyValueSingle: {"数据名称", "数据安全责任部门", "数据安全负责人"},
		legacyValueBlock: {"个人信息涉及情况", "数据总量", "数据月增长量", "月增长量", "数据来源",
			"单位间数据流转情况", "单位间数据流转", "与其他数据处理者的交互情况",
			"与其他数据处理者交互情况", "数据存储位置名称", "数据存储位置"},
	}),
}

// legacyFormFields 用途 按取值范围登记一个表的栏名。
// 参数 groups 为各取值范围对应的栏名，栏名已去掉栏号、排版空白和标点。
// 返回值 以栏名为键、取值范围为值的登记表。
func legacyFormFields(groups map[legacyFormValue][]string) map[string]legacyFormValue {
	fields := make(map[string]legacyFormValue)
	for mode, names := range groups {
		for _, name := range names {
			fields[name] = mode
		}
	}
	return fields
}

// legacyFormStopFields 登记只用于结束上一栏取值范围、自身不生成逻辑行的栏名。
// 这些栏目仍由各自的文字层规则读取，生成行只会多出无法核对的待核项。
var legacyFormStopFields = map[int][]string{
	1: {"单位地址", "邮政编码", "邮编", "单位负责人", "姓名", "职务职称", "办公电话", "电子邮件",
		"移动电话", "网络安全责任部门", "网络安全责任部门联系人", "数据安全管理部门",
		"数据安全管理部门联系人", "单位类型", "行业类别"},
	2: {"承载业务情况", "业务类型", "业务描述", "网络服务情况", "网络平台", "部署范围", "是否是分系统",
		"是否为分系统", "是否分系统", "何时投入运行使用", "投入运行时间", "投入运行日期", "上线时间",
		"上级系统名称", "上级系统所属单位名称"},
	6: {"拟定数据级别", "数据类别", "机房归属"},
}

// legacyFormField 用途 判断一个段落是否为当前表的已登记栏名。
// 参数 fields、stops 为当前表生成行的栏名和仅作边界的栏名，text 为段落原文。
// 返回值 栏目的取值范围及是否为已登记栏名；只作边界时取值范围为 0。
func legacyFormField(fields map[string]legacyFormValue, stops []string, text string) (legacyFormValue, bool) {
	name := strings.TrimSuffix(comparable(fieldText(text)), "可多选")
	if name == "" {
		return 0, false
	}
	if digits := name[:min(2, len(name))]; len(name) > 2 && strings.Trim(digits, "0123456789") == "" {
		if mode, ok := fields[name[2:]]; ok {
			return mode, true
		}
		if slices.Contains(stops, name[2:]) {
			return 0, true
		}
	}
	if mode, ok := fields[name]; ok {
		return mode, true
	}
	return 0, slices.Contains(stops, name)
}

// legacyFormCell 用途 确认一个单元格来自旧版文字层补出的逻辑行。
// 参数 doc 为备案表，cell 为待确认的单元格。
// 返回值 该格是某个逻辑行的标签格或值格时为真。
func legacyFormCell(doc Document, cell filingFormCell) bool {
	return slices.ContainsFunc(doc.Lines, func(line Line) bool {
		return line.FormRow != nil && line.FormRow.Legacy && slices.Contains(line.FormRow.Cells, cell)
	})
}

// legacyTextFilingForm 用途 确认原件是已按栏名补出逻辑行的旧版 DOC 备案表。
// 参数 doc 为一份备案原件。
// 返回值 文件为旧版 DOC 且存在补出的逻辑行时为真。
func legacyTextFilingForm(doc Document) bool {
	return strings.EqualFold(path.Ext(doc.FileName), ".doc") &&
		slices.ContainsFunc(doc.Lines, func(line Line) bool {
			return line.FormRow != nil && line.FormRow.Legacy
		})
}

// legacyFormAdjacentCells 用途 确认两个单元格是同一逻辑行里紧邻的标签格和值格。
// 参数 doc 为备案表，label、next 为栏名格及其右侧的候选值格。
// 返回值 两者属于同一逻辑行且值格紧随栏名格时为真。
func legacyFormAdjacentCells(doc Document, label, next filingFormCell) bool {
	for _, line := range doc.Lines {
		row := line.FormRow
		if row == nil || !row.Legacy {
			continue
		}
		for index, cell := range row.Cells {
			if cell == next {
				return false
			}
			if cell == label {
				return index+1 < len(row.Cells) && row.Cells[index+1] == next
			}
		}
	}
	return false
}
