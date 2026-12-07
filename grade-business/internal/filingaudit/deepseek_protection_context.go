package filingaudit

import "strings"

const protectionRationaleVersion = "report-protection-context-v1"

// reportProtectionRationale 用途 按已识别章节收集数据、系统服务及侵害论证的上下文。
// 参数 doc 为实际定级报告，模板和示例按原文解析过滤。
// 返回值 供等级语义审核使用的段落位置和所属分项。
func reportProtectionRationale(doc Document) map[int]int {
	context := make(map[int]int)
	part := 0
	for index, line := range actualProtectionLines(doc.Lines) {
		raw := fieldText(line.Text)
		if raw == "" {
			continue
		}
		text := strings.Join(strings.Fields(raw), "")
		indexPart, _, recognized := protectionSection(text)
		if recognized {
			title := headingPrefix.ReplaceAllString(text, "")
			part = 0
			if strings.HasPrefix(title, "业务信息") || strings.HasPrefix(title, "系统服务") {
				part = indexPart + 1
			}
		} else if headingPrefix.MatchString(raw) {
			part = 0
		}
		if part != 0 {
			context[index] = part
		}
	}
	return context
}

// protectionSummaryPositions 用途 优先保留真实等级或底纹，再按章节带入相关论证。
// 参数 doc、grades、context 为报告原件、等级位置及上下文位置。
// 返回值 保证两类证据分别保留原件次序的候选段落。
func protectionSummaryPositions(doc Document, grades map[int]bool, context map[int]int) []int {
	var core []int
	var narrative [2][]int
	for position, line := range doc.Lines {
		matrix := line.Matrix
		marked := matrix != nil && matrix.DirectFill != "" &&
			!strings.EqualFold(matrix.DirectFill, "FFFFFF")
		switch {
		case grades[position] || marked:
			core = append(core, position)
		case context[position] != 0:
			part := context[position] - 1
			narrative[part] = append(narrative[part], position)
		}
	}
	return append(core, balancedProtectionRationale(narrative)...)
}

// balancedProtectionRationale 用途 在同一有界模型请求中轮流保留两套定级论证。
// 参数 parts 为业务信息和系统服务按原件顺序的段落。
// 返回值 保持各自内部顺序、避免单个分项占满上下文的段落次序。
func balancedProtectionRationale(parts [2][]int) []int {
	result := make([]int, 0, len(parts[0])+len(parts[1]))
	for i := 0; i < max(len(parts[0]), len(parts[1])); i++ {
		for _, part := range parts {
			if i < len(part) {
				result = append(result, part[i])
			}
		}
	}
	return result
}
