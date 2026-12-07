package wordtext

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"io"
	"strings"
)

type legacySymbolRun struct {
	depth int
	font  bool
}

// normalizeLegacyCheckboxRuns 用途 将转换器输出的字体字形转成现有预览可读的符号。
// 参数 part 为临时 DOCX 中的正文 XML。
// 返回值 仅替换已确认勾选框的正文 XML，或无法读取的错误。
func normalizeLegacyCheckboxRuns(part []byte) ([]byte, error) {
	decoder := xml.NewDecoder(bytes.NewReader(part))
	var output bytes.Buffer
	var runs []legacySymbolRun
	depth, previous := 0, 0
	for {
		start := int(decoder.InputOffset())
		token, err := decoder.Token()
		if err == io.EOF {
			output.Write(part[previous:])
			return output.Bytes(), nil
		}
		if err != nil {
			return nil, ErrInvalid
		}
		switch node := token.(type) {
		case xml.StartElement:
			depth++
			if isWordName(node.Name) && node.Name.Local == "r" {
				runs = append(runs, legacySymbolRun{depth: depth})
				continue
			}
			if len(runs) == 0 || !isWordName(node.Name) {
				continue
			}
			run := &runs[len(runs)-1]
			if node.Name.Local == "rFonts" && depth == run.depth+2 {
				run.font = isLegacyCheckboxFont(node.Attr)
			}
			if node.Name.Local == "t" && depth == run.depth+1 && run.font {
				symbols, err := legacySymbolsFromText(decoder, node)
				if err != nil {
					return nil, err
				}
				if len(symbols) > 0 {
					end := int(decoder.InputOffset())
					if output.Len()+start-previous+len(symbols)+len(part)-end > maxXML {
						return nil, ErrInvalid
					}
					output.Write(part[previous:start])
					output.Write(symbols)
					previous = end
				}
				depth--
			}
		case xml.EndElement:
			if len(runs) > 0 && runs[len(runs)-1].depth == depth {
				runs = runs[:len(runs)-1]
			}
			depth--
		}
	}
}

// isLegacyCheckboxFont 用途 核实转换副本中的文字使用了勾选字体。
// 参数 attrs 为当前 Word 文字运行的字体属性。
// 返回值 ASCII 字体显式指定 Wingdings 2 时为真。
func isLegacyCheckboxFont(attrs []xml.Attr) bool {
	for _, attr := range attrs {
		if isWordName(attr.Name) && attr.Name.Local == "ascii" {
			return strings.EqualFold(attr.Value, "Wingdings 2")
		}
	}
	return false
}

// legacySymbolsFromText 用途 把纯勾选字形转换为 Word 符号节点。
// 参数 decoder、node 为转换文件中待核对的文字元素。
// 返回值 符号 XML，含其他字形时返回空，解析失败时返回错误。
func legacySymbolsFromText(decoder *xml.Decoder, node xml.StartElement) ([]byte, error) {
	var text string
	if err := decoder.DecodeElement(&text, &node); err != nil {
		return nil, ErrInvalid
	}
	var symbols bytes.Buffer
	for _, glyph := range text {
		code := fmt.Sprintf("%04X", glyph)
		if wingdingsCheckbox(code) == "" {
			return nil, nil
		}
		fmt.Fprintf(&symbols, `<fr:sym xmlns:fr="%s" fr:font="Wingdings 2" fr:char="%s"/>`, node.Name.Space, code)
		if symbols.Len() > maxXML {
			return nil, ErrInvalid
		}
	}
	return symbols.Bytes(), nil
}

// checkboxGlyph 用途 把 Word 常用的旧式选择符号还原成普通文本字形。
// 参数 font 为符号字体名，code 为在该字体中保存的字符码。
// 返回值 对应的空框或勾选字形，无法确认时为零。
func checkboxGlyph(font string, code uint16) rune {
	font = strings.ToLower(font)
	// 2025 版备案表和既有转换预览中的这两种字形表示空选项。
	if font == "wingdings 2" && (code == 0x0030 || code == 0xf030) {
		return '□'
	}
	if code >= 0xf020 && code <= 0xf0ff {
		code -= 0xf000
	}
	switch {
	case font == "wingdings 2" && code == 0xa3, font == "wingdings" && code == 0x6f:
		return '□'
	case font == "wingdings 2" && code == 0x52, font == "wingdings" && code == 0xfe:
		return '☑'
	case font == "wingdings 2" && code == 0x50, font == "wingdings" && code == 0xfc:
		return '✓'
	default:
		return 0
	}
}
