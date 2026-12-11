package wordtext

import (
	"slices"
	"strings"
)

// repeatedTableHeaders 用途 标记同一表格续页中重复出现的整行表头，保留原始行号。
// 参数 rows、marked 为原件各行的物理单元格和 Word 表头属性。
// 返回值 与行号对齐的重复标志，无重复表头时为空。
func repeatedTableHeaders(rows [][]TableCell, marked []bool) []bool {
	var headers [][]string
	var repeated []bool
	for i, row := range rows {
		text := make([]string, len(row))
		for j, cell := range row {
			text[j] = strings.Join(strings.Fields(cell.Text), "")
		}
		if len(headers) == i && (marked[i] || i == 0 && knownListHeader(text)) {
			headers = append(headers, text)
			continue
		}
		if slices.ContainsFunc(headers, func(header []string) bool { return slices.Equal(header, text) }) {
			if repeated == nil {
				repeated = make([]bool, len(rows))
			}
			repeated[i] = true
		}
	}
	return repeated
}

// knownListHeader 用途 识别未设置 Word 表头属性的常见备案清单表头。
// 参数 cells 为首行单元格的归一化文字。
// 返回值 同时存在清单名称列和描述、规模或数量列时为真。
func knownListHeader(cells []string) bool {
	name, detail := false, false
	for _, cell := range cells {
		switch cell {
		case "子系统名称", "设备名称", "数据名称", "数据类别", "资产名称":
			name = true
		case "业务功能描述", "功能描述", "业务功能", "数据规模", "数据量", "设备数量", "数量", "型号":
			detail = true
		}
	}
	return name && detail
}
