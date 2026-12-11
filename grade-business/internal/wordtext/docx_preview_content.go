package wordtext

import (
	"bytes"
	"encoding/xml"
	"io"
	"slices"
)

type wordPreviewElement struct {
	name       xml.Name
	unwrapped  bool
	namespaces []xml.Attr
}

// unwrapWordPreview 用途 展开 docx-preview 无法读取的块级修订和表格内容控件。
// 参数 part 为原 Word 正文 XML。
// 返回值 保留版式属性、可见段落和局部命名空间的预览 XML，或结构错误。
func unwrapWordPreview(part []byte) ([]byte, error) {
	decoder := xml.NewDecoder(bytes.NewReader(part))
	var output bytes.Buffer
	var stack []wordPreviewElement
	for {
		start := int(decoder.InputOffset())
		token, err := decoder.Token()
		if err == io.EOF && len(stack) == 0 {
			return output.Bytes(), nil
		}
		if err != nil || len(stack) >= 128 {
			return nil, ErrInvalid
		}
		data := part[start:decoder.InputOffset()]
		switch node := token.(type) {
		case xml.StartElement:
			parent := len(stack)
			for parent > 0 && stack[parent-1].unwrapped {
				parent--
			}
			wrapped := parent < len(stack)
			if isWordName(node.Name) && wrapped && (node.Name.Local == "sdtPr" || node.Name.Local == "customXmlPr") {
				if decoder.Skip() != nil {
					return nil, ErrInvalid
				}
				continue
			}
			item := wordPreviewElement{name: node.Name, namespaces: node.Attr}
			if isWordName(node.Name) && parent > 0 {
				item.unwrapped = isWordPreviewWrapper(node.Name.Local, stack[parent-1].name, wrapped)
			}
			if !item.unwrapped {
				writeWordPreviewElement(&output, data, stack[parent:], node.Attr)
			}
			stack = append(stack, item)
		case xml.EndElement:
			last := len(stack) - 1
			if !stack[last].unwrapped {
				output.Write(data)
			}
			stack = stack[:last]
		default:
			output.Write(data)
		}
	}
}

// isWordPreviewWrapper 用途 识别 Word 预览渲染器需要展开的块级包装。
// 参数 name、parent、wrapped 为元素名、最近保留的父元素和是否已位于透明包装内。
// 返回值 当前 XML 包装应从预览副本去除时为真。
func isWordPreviewWrapper(name string, parent xml.Name, wrapped bool) bool {
	if !isWordName(parent) || parent.Local != "body" && parent.Local != "tbl" &&
		parent.Local != "tr" && parent.Local != "tc" {
		return false
	}
	switch name {
	case "ins", "moveTo", "sdt", "customXml":
		return true
	case "sdtContent":
		return wrapped
	default:
		return false
	}
}

// writeWordPreviewElement 用途 将已去除包装的局部命名空间转移到可见子元素。
// 参数 output、data、wrappers、attributes 为输出目标、原字节、去除的包装及子元素已有属性。
// 返回值 无，子元素已有的同名声明优先。
func writeWordPreviewElement(output *bytes.Buffer, data []byte, wrappers []wordPreviewElement, attributes []xml.Attr) {
	if len(wrappers) == 0 {
		output.Write(data)
		return
	}
	namespaces := make(map[string]string)
	for _, wrapper := range wrappers {
		for _, attr := range wrapper.namespaces {
			if attr.Name.Space == "xmlns" || attr.Name.Space == "" && attr.Name.Local == "xmlns" {
				namespaces[attr.Name.Local] = attr.Value
			}
		}
	}
	for _, attr := range attributes {
		if attr.Name.Space == "xmlns" || attr.Name.Space == "" && attr.Name.Local == "xmlns" {
			delete(namespaces, attr.Name.Local)
		}
	}
	keys := make([]string, 0, len(namespaces))
	for key := range namespaces {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	end := len(data) - 1
	if data[end-1] == '/' {
		end--
	}
	output.Write(data[:end])
	for _, key := range keys {
		output.WriteString(" xmlns")
		if key != "xmlns" {
			output.WriteByte(':')
			output.WriteString(key)
		}
		output.WriteString(`="`)
		_ = xml.EscapeText(output, []byte(namespaces[key]))
		output.WriteByte('"')
	}
	output.Write(data[end:])
}
