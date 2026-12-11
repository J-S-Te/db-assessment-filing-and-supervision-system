package filingaudit

import (
	"regexp"
	"strings"

	"grade-business/internal/wordtext"
)

var wordCertificateLabel = regexp.MustCompile(
	`^(?:[0-9０-９]{1,2}[.．、\s　]*)?(云(?:计算)?|大数据)平台(?:的)?备案证明(?:[：:（(\s　]+|$)`)

type wordCertificateSlot struct {
	technology string
	location   string
}

// attachCertificatePictures 用途 将经核验的内嵌图像关联到所在的备案证明栏目。
// 参数 lines、pictures 为原件段落及图片所在的零基段号，structured 表示原件是否具有 Word 表格位置。
// 返回值 无，只登记证明字段与原件定位，不读取或发送图像数据。
func attachCertificatePictures(lines []Line, pictures []int, structured bool) {
	if len(pictures) == 0 {
		return
	}
	slots := make(map[int]wordCertificateSlot)
	tables := make(map[int]int)
	for _, line := range lines {
		if line.FormRow != nil && line.Structure != nil {
			tables[line.Structure.Table] = line.FormRow.Table
		}
	}
	for i, line := range lines {
		match := wordCertificateLabel.FindStringSubmatch(strings.TrimSpace(line.Text))
		if match == nil {
			continue
		}
		technology := "cloud"
		if match[1] == "大数据" {
			technology = "bigdata"
		}
		if structured {
			if line.Structure == nil {
				continue
			}
			switch tables[line.Structure.Table] {
			case 4:
				addStructuredCertificateSlot(lines, slots, i, technology, true)
			case 0:
				addStructuredCertificateSlot(lines, slots, i, technology, false)
			}
		} else {
			addLegacyCertificateSlot(lines, slots, i, technology)
		}
	}
	for _, index := range pictures {
		if slot := slots[index]; slot.technology != "" && index >= 0 && index < len(lines) {
			lines[index].CertificateTechnology = slot.technology
			lines[index].CertificateSlot = slot.location
		}
	}
}

// addStructuredCertificateSlot 用途 关联表四证明题干所在实际行中的所有附图。
// 参数 lines、slots 为原件段落和证明栏映射，heading、technology、wholeRow 为题干位置、技术类别和是否已确认表四。
// 返回值 无，缺少题签的旧表仅保留题干及右邻格的保守定位。
func addStructuredCertificateSlot(lines []Line, slots map[int]wordCertificateSlot,
	heading int, technology string, wholeRow bool,
) {
	label := lines[heading].Structure
	if label == nil || label.Table == 0 || label.Row == 0 || label.Column == 0 {
		return
	}
	start := heading
	if wholeRow {
		for start > 0 && sameWordTableRow(label, lines[start-1].Structure) {
			start--
		}
	}
	nextColumn := label.Column + max(label.ColumnSpan, 1)
	for i := start; i < len(lines); i++ {
		cell := lines[i].Structure
		if !sameWordTableRow(label, cell) || !wholeRow && cell.Column > nextColumn {
			break
		}
		setWordCertificateSlot(slots, i, wordCertificateSlot{technology, lines[heading].Location})
	}
}

// sameWordTableRow 用途 比较两个 Word 段落是否属于同一个实际表格行。
// 参数 first、second 为两个原件段落的物理结构。
// 返回值 两处均有真实行列坐标且物理表号和行号相同时为真。
func sameWordTableRow(first, second *wordLocation) bool {
	return first != nil && second != nil && first.Table > 0 && first.Row > 0 &&
		first.Column > 0 && second.Column > 0 && first.Table == second.Table && first.Row == second.Row
}

// addLegacyCertificateSlot 用途 从旧 Word 证明标题相邻的附件表项定位原件附图。
// 参数 lines、slots 为原件段落和证明栏映射，start、technology 为标题位置及其技术类别。
// 返回值 无，遇到其他栏目或未知文字即结束当前栏的匹配。
func addLegacyCertificateSlot(lines []Line, slots map[int]wordCertificateSlot, start int, technology string) {
	slot := wordCertificateSlot{technology, lines[start].Location}
	for i := start; i < min(len(lines), start+7); i++ {
		text := strings.TrimSpace(lines[i].Text)
		if i != start && text != "" && !strings.HasPrefix(text, "附件") {
			break
		}
		setWordCertificateSlot(slots, i, slot)
	}
}

// setWordCertificateSlot 用途 保留段落能唯一对应的证明栏目。
// 参数 slots、index、slot 为证明栏映射、原件段号和待加入的栏目。
// 返回值 无，出现不同栏目争用同一段落时保留歧义标记。
func setWordCertificateSlot(slots map[int]wordCertificateSlot, index int, slot wordCertificateSlot) {
	if previous, exists := slots[index]; exists && previous != slot {
		slots[index] = wordCertificateSlot{}
		return
	}
	slots[index] = slot
}

type wordLocation struct {
	Section       string            `json:"section,omitempty"`
	Table         int               `json:"table,omitempty"`
	Row           int               `json:"row,omitempty"`
	Column        int               `json:"column,omitempty"`
	TableIndex    int               `json:"tableIndex,omitempty"`
	RawRow        int               `json:"rawRow,omitempty"`
	RawCol        int               `json:"rawCol,omitempty"`
	ColumnSpan    int               `json:"columnSpan,omitempty"`
	VerticalMerge string            `json:"verticalMerge,omitempty"`
	Fill          string            `json:"fill,omitempty"`
	Pattern       string            `json:"pattern,omitempty"`
	Symbols       []wordtext.Symbol `json:"symbols,omitempty"`
}

// attachWordStructure 用途 保留有助于分块的 Word 章节、表格和原始视觉标记。
// 参数 lines、tables、paragraphs 取自同一次原件解析并共享段号。
// 返回值 无，现有段落定位和可验证的原文内容不变。
func attachWordStructure(lines []Line, tables []wordtext.Table, paragraphs map[int]wordtext.ParagraphStructure) {
	var headings [9]string
	section := ""
	for i := range lines {
		paragraph := paragraphs[i]
		if paragraph.HeadingLevel > 0 {
			level := paragraph.HeadingLevel - 1
			clear(headings[level:])
			headings[level] = findingText(lines[i].Text, 80)
			section = headingPath(headings)
		}
		raw := paragraph.CellPosition
		if section != "" || len(paragraph.Symbols) > 0 || raw.Table > 0 {
			loc := &wordLocation{Section: section, TableIndex: raw.Table, RawRow: raw.Row, RawCol: raw.Column}
			for _, symbol := range paragraph.Symbols {
				loc.Symbols = append(loc.Symbols, wordtext.Symbol{
					Font: maskPersonalData(symbol.Font), Code: maskPersonalData(symbol.Code),
				})
			}
			lines[i].Structure = loc
		}
	}
	for i, table := range tables {
		for j, row := range table.Rows {
			column := 1
			for _, cell := range row {
				attachTableCell(lines, cell, i+1, j+1, column)
				if len(table.RepeatedHeaders) > 0 && table.RepeatedHeaders[j] {
					for paragraph := cell.FirstParagraph; paragraph < min(cell.End, len(lines)); paragraph++ {
						lines[paragraph].Text = ""
					}
				}
				column += max(cell.ColumnSpan, 1)
			}
		}
	}
}

// headingPath 用途 将原文标题级别整理为有长度上限的章节路径。
// 参数 headings 为不同大纲级别的已脱敏标题。
// 返回值 当前段落的章节上下文。
func headingPath(headings [9]string) string {
	var path []string
	for _, heading := range headings {
		if heading != "" {
			path = append(path, heading)
		}
	}
	return findingText(strings.Join(path, " / "), 120)
}

// attachTableCell 用途 将单元格物理位置和格式映射到同一原件的所有相关段落。
// 参数 lines、cell 为原件段落和表格单元格，table、row、column 为从一开始的位置。
// 返回值 无，保留行内已有的章节及字形记录。
func attachTableCell(lines []Line, cell wordtext.TableCell, table, row, column int) {
	for i := cell.FirstParagraph; i < min(cell.End, len(lines)); i++ {
		line := &lines[i]
		if line.Structure == nil {
			line.Structure = &wordLocation{}
		}
		loc := line.Structure
		loc.Table, loc.Row, loc.Column = table, row, column
		loc.ColumnSpan = cell.ColumnSpan
		loc.VerticalMerge = maskPersonalData(cell.VerticalMerge)
		loc.Fill, loc.Pattern = cell.DirectFill, maskPersonalData(cell.ShadingPattern)
	}
}
