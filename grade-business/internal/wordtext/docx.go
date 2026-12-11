package wordtext

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"errors"
	"io"
	"strconv"
	"strings"
)

const (
	mainPart            = "word/document.xml"
	wordNamespace       = "http://schemas.openxmlformats.org/wordprocessingml/2006/main"
	strictWordNamespace = "http://purl.oclc.org/ooxml/wordprocessingml/main"
	maxXML              = 2 << 20
	maxParagraphs       = 10000
)

// ErrInvalid 表示文件内容无法作为可读取的 Word 正文。
var ErrInvalid = errors.New("invalid or oversized word document")

// isWordName 识别 Word 的过渡和严格两类正文命名空间。
// 参数 name 为正文中的 XML 元素。
// 返回值 元素使用 Word 命名空间时为真。
func isWordName(name xml.Name) bool {
	return name.Space == wordNamespace || name.Space == strictWordNamespace
}

// DOCX 读取 Word 正文和表格中的段落，保留正文顺序。
// 参数 source 为归档内容，size 为归档的文件大小。
// 返回值 正文段落，或无法读取正文的错误。
func DOCX(source io.ReaderAt, size int64) ([]string, error) {
	part, err := docxPart(source, size)
	if err != nil {
		return nil, err
	}
	return readParagraphs(part, nil, nil)
}

// DOCXWithTables 用途 同时读取正文段落及顶层表格单元格的文字和直接底纹。
// 参数 source、size 为 Word 归档及实际字节数。
// 返回值 保留原顺序的段落和表格，或原件无法解析的错误。
func DOCXWithTables(source io.ReaderAt, size int64) ([]string, []Table, error) {
	part, err := docxPart(source, size)
	if err != nil {
		return nil, nil, err
	}
	var tables tableReader
	paragraphs, err := readParagraphs(part, &tables, nil)
	return paragraphs, tables.tables, err
}

// docxPart 用途 校验归档目录并读取限定大小的正文 XML。
// 参数 source、size 为 Word 归档及真实字节数。
// 返回值 正文 XML 或归档结构错误。
func docxPart(source io.ReaderAt, size int64) ([]byte, error) {
	archive, err := zip.NewReader(source, size)
	if err != nil || len(archive.File) > 2000 {
		return nil, ErrInvalid
	}
	return readMain(archive.File)
}

// readMain 限量读取 DOCX 的唯一正文 XML，不解析外部关系。
// 参数 entries 为归档中的成员目录。
// 返回值 正文 XML 内容，或缺失、重复及超限错误。
func readMain(entries []*zip.File) ([]byte, error) {
	var result []byte
	for _, entry := range entries {
		if entry.Name != mainPart {
			continue
		}
		if result != nil || entry.UncompressedSize64 > maxXML {
			return nil, ErrInvalid
		}
		reader, err := entry.Open()
		if err != nil {
			return nil, ErrInvalid
		}
		result, err = io.ReadAll(io.LimitReader(reader, maxXML+1))
		reader.Close()
		if err != nil || len(result) == 0 || len(result) > maxXML {
			return nil, ErrInvalid
		}
	}
	if len(result) == 0 {
		return nil, ErrInvalid
	}
	return result, nil
}

type paragraphReader struct {
	stack          []xml.Name
	body           int
	paragraph      int
	text           int
	buffer         strings.Builder
	paragraphs     []string
	gotBody        bool
	checkboxes     docxCheckboxReader
	tableCount     int
	tablePositions []wordTablePosition
}

type paragraphObserver func(xml.Token, *paragraphReader, int, int)

// readParagraphs 按正文顺序读取 Word 段落，包括表格单元格内的段落。
// 参数 source 为经限长的 DOCX 正文，tables 与 observe 为可选的表格读取器和 XML 位置观察器。
// 返回值 含空段落的有序段落文本，或无法解析的错误。
func readParagraphs(source []byte, tables *tableReader, observe paragraphObserver) ([]string, error) {
	decoder := xml.NewDecoder(bytes.NewReader(source))
	var state paragraphReader
	for {
		before := int(decoder.InputOffset())
		token, err := decoder.Token()
		if err == io.EOF && len(state.stack) == 0 && state.gotBody {
			return state.paragraphs, nil
		}
		if err != nil {
			return nil, ErrInvalid
		}
		switch node := token.(type) {
		case xml.StartElement:
			if isWordName(node.Name) && (node.Name.Local == "del" || node.Name.Local == "delText" ||
				node.Name.Local == "moveFrom" || node.Name.Local == "sdtPr" && state.paragraph == 0) {
				if decoder.Skip() != nil {
					return nil, ErrInvalid
				}
				continue
			}
			if !state.start(node) {
				return nil, ErrInvalid
			}
			state.startTablePosition(node.Name)
			if observe != nil {
				observe(node, &state, before, int(decoder.InputOffset()))
			}
			if state.paragraph > 0 && isWordName(node.Name) && node.Name.Local == "sym" &&
				!state.checkboxes.hidesSavedValue() && !insideRemovedDOCXRun(state.stack) {
				state.buffer.WriteString(wordCheckboxSymbol(node))
			}
			if tables != nil {
				tables.start(node, &state)
			}
		case xml.EndElement:
			if observe != nil {
				observe(node, &state, before, int(decoder.InputOffset()))
			}
			if !state.end() {
				return nil, ErrInvalid
			}
			if tables != nil {
				tables.end(node.Name, &state)
			}
			state.endTablePosition(len(state.stack) + 1)
		case xml.CharData:
			if state.text > 0 {
				state.buffer.Write(node)
			}
			state.checkboxes.readInstruction(node)
		case xml.Directive:
			return nil, ErrInvalid
		}
	}
}

// wordCheckboxSymbol 用途 将明确的 Word 字形按原件勾选状态转为 Unicode。
// 参数 node 为带符号字体及字符编码的 Word 元素。
// 返回值 已知的空框或勾选框，其他字形返回空。
func wordCheckboxSymbol(node xml.StartElement) string {
	code, err := strconv.ParseUint(wordAttribute(node, "char"), 16, 16)
	if err == nil {
		if mark := checkboxGlyph(wordAttribute(node, "font"), uint16(code)); mark != 0 {
			return string(mark)
		}
	}
	return ""
}

// wingdingsCheckbox 用途 识别 Wingdings 2 中与备案审核相关的勾选字形。
// 参数 code 为大写十六进制字符码。
// 返回值 对应的空框、勾选框或空值。
func wingdingsCheckbox(code string) string {
	value, err := strconv.ParseUint(code, 16, 16)
	if err == nil {
		if mark := checkboxGlyph("Wingdings 2", uint16(value)); mark != 0 {
			return string(mark)
		}
	}
	return ""
}

// start 用途 跟踪正文段落、文本及复选框元素并限制 XML 嵌套。
// 参数 node 为开始读取的正文元素及属性。
// 返回值 元素结构可接受时为真。
func (p *paragraphReader) start(node xml.StartElement) bool {
	name := node.Name
	depth := len(p.stack) + 1
	if depth > 128 || depth == 1 && (p.gotBody || !isWordName(name) || name.Local != "document") {
		return false
	}
	p.stack = append(p.stack, name)
	if p.paragraph != 0 && p.captureCheckbox(node) {
		return true
	}
	if !isWordName(name) {
		return true
	}
	switch name.Local {
	case "body":
		if depth == 2 && !p.gotBody {
			p.body, p.gotBody = depth, true
		}
	case "p":
		if p.body > 0 && p.paragraph == 0 {
			p.paragraph = depth
		}
	case "t":
		if p.paragraph > 0 && p.text == 0 {
			p.text = depth
		}
	case "tab", "br":
		if p.paragraph > 0 {
			p.buffer.WriteByte(' ')
		}
	}
	return true
}

// end 用途 结束元素读取并保留段落、复选框状态及既有段号。
// 参数 无。
// 返回值 段落数仍在限制内时为真。
func (p *paragraphReader) end() bool {
	depth := len(p.stack)
	p.stack = p.stack[:depth-1]
	p.checkboxes.end(depth)
	switch depth {
	case p.text:
		p.text = 0
	case p.paragraph:
		p.paragraphs = append(p.paragraphs, strings.TrimSpace(p.buffer.String()))
		p.buffer.Reset()
		p.paragraph = 0
	case p.body:
		p.body = 0
	}
	return len(p.paragraphs) <= maxParagraphs
}
