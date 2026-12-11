package wordtext

import (
	"encoding/xml"
	"strconv"
	"strings"
)

// ParagraphStructure 保存 Word 明确声明的段落大纲和私有字形。
type ParagraphStructure struct {
	HeadingLevel int
	CellPosition CellPosition
	Symbols      []Symbol
}

// Symbol 保留 Word 私有字形的原始字体与编码。
type Symbol struct{ Font, Code string }

// recordParagraphStructure 用途 在同一次解析中记录标题级别和仍在正文中显示的原始字形。
// 参数 structures、node、state 为按段号索引的结果、正文元素和当前解析位置。
// 返回值 无，普通文本和既有段号保持由原解析器生成。
func recordParagraphStructure(structures map[int]ParagraphStructure, node xml.StartElement, state *paragraphReader) {
	if !isWordName(node.Name) || len(state.stack) < 2 {
		return
	}
	index := len(state.paragraphs)
	item := structures[index]
	parent := state.stack[len(state.stack)-2]
	switch {
	case node.Name.Local == "sym" && !state.checkboxes.hidesSavedValue() && !insideRemovedDOCXRun(state.stack):
		if len(item.Symbols) < 32 {
			item.Symbols = append(item.Symbols, Symbol{wordAttribute(node, "font"), wordAttribute(node, "char")})
		}
	case isWordName(parent) && parent.Local == "pPr" && node.Name.Local == "outlineLvl":
		level, err := strconv.Atoi(wordAttribute(node, "val"))
		if err == nil && level >= 0 && level < 9 {
			item.HeadingLevel = level + 1
		}
	case isWordName(parent) && parent.Local == "pPr" && node.Name.Local == "pStyle":
		name := strings.ToLower(strings.ReplaceAll(wordAttribute(node, "val"), " ", ""))
		for _, prefix := range []string{"heading", "标题"} {
			if candidate, ok := strings.CutPrefix(name, prefix); ok && item.HeadingLevel == 0 {
				level, err := strconv.Atoi(candidate)
				if err == nil && level >= 1 && level <= 9 {
					item.HeadingLevel = level
				}
			}
		}
	}
	if state.paragraph == len(state.stack) && node.Name.Local == "p" {
		item.CellPosition = state.cellPosition()
	}
	if item.HeadingLevel > 0 || len(item.Symbols) > 0 || item.CellPosition.Table > 0 {
		structures[index] = item
	}
}

// captureProperties 用途 读取物理单元格的合并关系与直接底纹属性。
// 参数 node 为单元格属性中的 Word 元素。
// 返回值 无，未声明的格式不被推定为原件证据。
func (cell *TableCell) captureProperties(node xml.StartElement) {
	switch node.Name.Local {
	case "shd":
		cell.DirectFill = directCellFill(node.Attr)
		cell.ShadingPattern = wordAttribute(node, "val")
	case "gridSpan":
		span, err := strconv.Atoi(wordAttribute(node, "val"))
		if err == nil && span > 0 && span <= 10000 {
			cell.ColumnSpan = span
		}
	case "vMerge":
		cell.VerticalMerge = wordAttribute(node, "val")
		if cell.VerticalMerge == "" {
			cell.VerticalMerge = "continue"
		}
	}
}

// wordAttribute 用途 读取 Word 命名空间下有长度上限的属性。
// 参数 node、name 为当前元素和属性的本地名称。
// 返回值 原始属性值，超限或不存在返回空。
func wordAttribute(node xml.StartElement, name string) string {
	for _, attr := range node.Attr {
		if isWordName(attr.Name) && attr.Name.Local == name && len(attr.Value) <= 128 {
			return attr.Value
		}
	}
	return ""
}
