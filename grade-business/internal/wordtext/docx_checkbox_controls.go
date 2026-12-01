package wordtext

import (
	"encoding/xml"
	"strings"
)

const word2010Namespace = "http://schemas.microsoft.com/office/word/2010/wordml"

type docxCheckboxReader struct {
	controlDepth int
	displayDepth int
	mark         rune
	fields       []docxCheckboxField
}

type docxCheckboxField struct {
	resultCovered bool
	separated     bool
	replaced      bool
	checkbox      bool
	instructionAt int
	instruction   []byte
	current       rune
	currentSet    bool
	fallback      rune
}

// captureCheckbox 用途 根据正文复选框控件的实际状态恢复一个可比较的符号。
// 参数 node 为当前正文段落内的 XML 元素。
// 返回值 当前控件结果已用确定状态替换时为真。
func (p *paragraphReader) captureCheckbox(node xml.StartElement) bool {
	state := &p.checkboxes
	if state.displayDepth != 0 {
		return true
	}
	name, depth := node.Name, len(p.stack)
	if isWordName(name) && name.Local == "fldChar" {
		p.captureLegacyCheckboxField(node)
		return false
	}
	if state.fieldResultHidden() {
		return true
	}
	if len(state.fields) != 0 && isWordName(name) {
		p.captureLegacyCheckboxProperties(node)
	}
	switch {
	case isWordName(name) && name.Local == "sdt":
		state.controlDepth, state.mark = depth, 0
	case state.controlDepth == 0:
		return false
	case name.Space == word2010Namespace && name.Local == "checkbox" &&
		depth == state.controlDepth+2 && p.wordAncestors("sdtPr", "sdt"):
		state.mark = '□'
	case name.Space == word2010Namespace && name.Local == "checked" && depth == state.controlDepth+3 &&
		p.stack[depth-2] == (xml.Name{Space: word2010Namespace, Local: "checkbox"}) &&
		isWordName(p.stack[depth-3]) && p.stack[depth-3].Local == "sdtPr":
		state.mark = docxCheckboxMark(node, word2010Namespace)
	case isWordName(name) && name.Local == "sdtContent" && depth == state.controlDepth+1 && state.mark != 0:
		if !insideRemovedDOCXRun(p.stack) {
			p.buffer.WriteRune(state.mark)
		}
		state.displayDepth = depth
		return true
	}
	return false
}

// captureLegacyCheckboxField 用途 跟踪旧版内联字段并在字段结果位置写入保存状态。
// 参数 node 为正文中的字段起始、结果分隔或结束符。
// 返回值 无。
func (p *paragraphReader) captureLegacyCheckboxField(node xml.StartElement) {
	state := &p.checkboxes
	typeName := wordAttribute(node, "fldCharType")
	switch typeName {
	case "begin":
		state.fields = append(state.fields, docxCheckboxField{
			resultCovered: state.fieldResultHidden() || insideRemovedDOCXRun(p.stack),
		})
	case "separate", "end":
		last := len(state.fields) - 1
		if last < 0 {
			return
		}
		field := &state.fields[last]
		if !field.separated && !field.resultCovered {
			if mark := field.mark(); mark != 0 {
				p.buffer.WriteRune(mark)
				field.replaced = true
			}
		}
		field.separated = true
		if typeName == "end" {
			state.fields = state.fields[:last]
		}
	}
}

// hidesSavedValue 用途 判断当前控件或字段的缓存值是否已被实际状态替换。
// 参数 无。
// 返回值 不应继续使用缓存文字、字形和图像时为真。
func (r *docxCheckboxReader) hidesSavedValue() bool {
	return r.displayDepth != 0 || r.fieldResultHidden()
}

// captureLegacyCheckboxProperties 用途 记录旧版复选框的保存值及用于核对的字段指令。
// 参数 node 为字段区域内当前的 Word 元素。
// 返回值 无。
func (p *paragraphReader) captureLegacyCheckboxProperties(node xml.StartElement) {
	field := &p.checkboxes.fields[len(p.checkboxes.fields)-1]
	if field.separated {
		return
	}
	switch node.Name.Local {
	case "checkBox":
		if p.wordAncestors("ffData", "fldChar") {
			field.checkbox, field.fallback = true, '□'
		}
	case "checked", "default":
		if !field.checkbox || !p.wordAncestors("checkBox", "ffData", "fldChar") {
			return
		}
		mark := docxCheckboxMark(node, node.Name.Space)
		if node.Name.Local == "checked" {
			field.current, field.currentSet = mark, true
		} else {
			field.fallback = mark
		}
	case "instrText":
		if field.checkbox {
			field.instructionAt = len(p.stack)
		}
	}
}

// fieldResultHidden 用途 判断当前旧版字段的缓存字符是否已被可靠状态替换。
// 参数 无。
// 返回值 当前缓存字符无需再次写入时为真。
func (r *docxCheckboxReader) fieldResultHidden() bool {
	if len(r.fields) == 0 {
		return false
	}
	field := r.fields[len(r.fields)-1]
	return field.resultCovered || field.replaced
}

// readInstruction 用途 有界收集旧版复选框字段的指令文本。
// 参数 text 为 XML 正文文本令牌。
// 返回值 无。
func (r *docxCheckboxReader) readInstruction(text []byte) {
	if len(r.fields) == 0 {
		return
	}
	field := &r.fields[len(r.fields)-1]
	if field.instructionAt != 0 {
		remaining := 128 - len(field.instruction)
		field.instruction = append(field.instruction, text[:min(remaining, len(text))]...)
	}
}

// end 用途 清除已关闭控件及字段指令的解析位置。
// 参数 depth 为正关闭元素的 XML 层级。
// 返回值 无。
func (r *docxCheckboxReader) end(depth int) {
	if depth == r.displayDepth {
		r.displayDepth = 0
	}
	if depth == r.controlDepth {
		r.controlDepth, r.mark = 0, 0
	}
	if len(r.fields) > 0 && depth == r.fields[len(r.fields)-1].instructionAt {
		r.fields[len(r.fields)-1].instructionAt = 0
	}
}

// mark 用途 从经字段指令确认的旧版复选框读取优先级最高的状态。
// 参数 无。
// 返回值 明确的复选框符号，字段或状态未知时为空。
func (f *docxCheckboxField) mark() rune {
	instructions := strings.Fields(string(f.instruction))
	if !f.checkbox || len(instructions) == 0 || !strings.EqualFold(instructions[0], "FORMCHECKBOX") {
		return 0
	}
	if f.currentSet {
		return f.current
	}
	return f.fallback
}

// docxCheckboxMark 用途 按 Word 布尔属性获得复选框当前符号。
// 参数 node 为状态元素，namespace 为该属性所在的 Word 命名空间。
// 返回值 已勾选或未勾选符号，属性无效时为空。
func docxCheckboxMark(node xml.StartElement, namespace string) rune {
	for _, attr := range node.Attr {
		if attr.Name == (xml.Name{Space: namespace, Local: "val"}) {
			switch attr.Value {
			case "true", "1", "on":
				return '☑'
			case "false", "0", "off":
				return '□'
			default:
				return 0
			}
		}
	}
	return '☑'
}

// wordAncestors 用途 从近到远核对当前元素的 Word 直接父级路径。
// 参数 locals 为应符合的父级元素名称。
// 返回值 父级路径完全匹配时为真。
func (p *paragraphReader) wordAncestors(locals ...string) bool {
	index := len(p.stack) - 2
	for _, name := range locals {
		if index < 0 || !isWordName(p.stack[index]) || p.stack[index].Local != name {
			return false
		}
		index--
	}
	return true
}

// insideRemovedDOCXRun 用途 识别修订中已删除或被移走的内容。
// 参数 stack 为当前 XML 元素及其父级路径。
// 返回值 该内容有明确删除标记时为真。
func insideRemovedDOCXRun(stack []xml.Name) bool {
	for _, item := range stack {
		if isWordName(item) && (item.Local == "del" || item.Local == "moveFrom") {
			return true
		}
	}
	return false
}
