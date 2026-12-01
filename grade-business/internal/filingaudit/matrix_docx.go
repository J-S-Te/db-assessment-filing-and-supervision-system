package filingaudit

import (
	"strings"

	"grade-business/internal/wordtext"
)

type matrixCell struct {
	Table      int    `json:"table"`
	X          int    `json:"x"`
	Y          int    `json:"y"`
	ActualText string `json:"actualText"`
	DirectFill string `json:"directFill,omitempty"`
}

// attachMatrixCells 用途 为模板中的两张等级矩阵补充实际单元格坐标和底纹。
// 参数 lines、tables 为同一次 DOCX 解析的段落和顶层表格。
// 返回值 无。无法确认坐标的表格不添加结构证据。
func attachMatrixCells(lines []Line, tables []wordtext.Table) {
	var masked []string
	for _, table := range tables {
		if !matrixRows(table) {
			continue
		}
		number := protectionMatrixNumber(table)
		if number == 0 {
			continue
		}
		if masked == nil {
			masked = maskedLineTexts(lines)
		}
		for row, cells := range table.Rows {
			for column, cell := range cells {
				if row == 1 && len(cells) == 3 {
					column++
				}
				if (row == 1 && column == 0) || cell.Paragraph >= cell.End || cell.End > len(lines) {
					continue
				}
				text := []rune(strings.Join(strings.Fields(strings.Join(masked[cell.Paragraph:cell.End], " ")), " "))
				lines[cell.Paragraph].Matrix = &matrixCell{Table: number, X: column, Y: row - 1,
					ActualText: string(text[:min(len(text), 300)]), DirectFill: cell.DirectFill}
			}
		}
	}
}

// matrixRows 用途为识别等级矩阵，包括省略合并表头续格的 Word 表格。
// 参数 table 为解析后的顶层表格。
// 返回值 后三行及侵害程度列可按原顺序映射时为真。
func matrixRows(table wordtext.Table) bool {
	rows := table.Rows
	if len(rows) != 5 || len(rows[0]) != 2 || len(rows[2]) != 4 || len(rows[3]) != 4 || len(rows[4]) != 4 {
		return false
	}
	if len(rows[1]) == 4 {
		return true
	}
	if len(rows[1]) != 3 {
		return false
	}
	for column, cell := range rows[1] {
		if comparable(cell.Text) != protectionDegrees[column] {
			return false
		}
	}
	return true
}

// protectionMatrixNumber 用途 从表名或首个表头识别业务信息或系统服务矩阵。
// 参数 table 为已确认具有等级矩阵表格形状的原件表格。
// 返回值 表一返回 1，表二返回 2，无法确定时返回 0。
func protectionMatrixNumber(table wordtext.Table) int {
	caption := strings.Join(strings.Fields(table.Caption), "")
	if strings.Contains(caption, "业务信息安全保护等级矩阵表") {
		return 1
	}
	if strings.Contains(caption, "系统服务安全保护等级矩阵表") {
		return 2
	}
	header := strings.Join(strings.Fields(table.Rows[0][0].Text), "")
	switch header {
	case "业务信息安全被破坏时所侵害的客体":
		return 1
	case "系统服务安全被破坏时所侵害的客体":
		return 2
	default:
		return 0
	}
}
