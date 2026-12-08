package filingaudit

import (
	"bytes"
	"strings"
)

const compactJSONWhitespace = " \t\r\n"

// compactReplyJSON 用途 去掉供应商附加的外层 Markdown 围栏，保留引文里的围栏标记。
// 参数 raw 为模型正文。
// 返回值 去除包装的正文，多个对象与结构缺失仍由 JSON 解码器拒绝。
func compactReplyJSON(raw []byte) []byte {
	raw = bytes.TrimSpace(bytes.TrimPrefix(bytes.TrimSpace(raw), []byte{0xef, 0xbb, 0xbf}))
	fence := []byte("```")
	prefix, content, found := bytes.Cut(raw, fence)
	if !found || bytes.ContainsAny(prefix, "{}") {
		return raw
	}
	end := bytes.LastIndex(content, fence)
	if end < 0 || bytes.ContainsAny(content[end+len(fence):], "{}") {
		return raw
	}
	start := bytes.IndexByte(content[:end], '{')
	if start >= 0 {
		tag := bytes.TrimSpace(content[:start])
		if len(tag) == 0 || bytes.EqualFold(tag, []byte("json")) {
			return bytes.TrimSpace(content[start:end])
		}
	}
	return raw
}

// repairCompactStrings 用途 转义字符串里的原有控制字符、裸反斜杠和自由文本中的成对裸引号。
// 参数 raw 为单个 JSON 对象的候选正文。
// 返回值 保持字符串字面意义的 JSON 候选，未闭合或损坏的结构仍交由解码器判断。
func repairCompactStrings(raw []byte) []byte {
	output := make([]byte, 0, len(raw))
	var previousString []byte
	var previousToken byte
	var start int
	inString, freeText, quoted := false, false, false
	for i := 0; i < len(raw); i++ {
		char := raw[i]
		switch {
		case inString && freeText && char == '"' && (quoted || compactOpeningQuote(raw[i+1:])):
			quoted = !quoted
			output = append(output, '\\', char)
		case char == '"':
			inString = !inString
			if inString {
				start = i + 1
				freeText = previousToken == ':' && compactFreeTextField(string(previousString))
			} else {
				previousString = raw[start:i]
			}
			previousToken = char
			output = append(output, char)
		case inString && char == '\\' && i+1 < len(raw):
			next := raw[i+1]
			if !strings.ContainsRune(`"\\/bfnrtu`, rune(next)) {
				output = append(output, '\\', '\\')
				continue
			}
			output = append(output, char, next)
			i++
		case inString && char < 0x20:
			const hex = "0123456789abcdef"
			output = append(output, '\\', 'u', '0', '0', hex[char>>4], hex[char&15])
		default:
			if !inString && !strings.ContainsRune(compactJSONWhitespace, rune(char)) {
				previousToken = char
			}
			output = append(output, char)
		}
	}
	return output
}

// compactFreeTextField 用途 限定可从原句恢复裸引号的自由文本字段。
// 参数 name 为 JSON 对象的字段名。
// 返回值 字段可包含逐字引用或说明性文字时为真。
func compactFreeTextField(name string) bool {
	switch name {
	case "exact_quote", "quote", "extracted_value", "message", "text", "description":
		return true
	default:
		return false
	}
}

// compactOpeningQuote 用途 判断裸引号后是否紧接正文，可作为成对引用的起点。
// 参数 remainder 为紧随候选裸引号的剩余字节。
// 返回值 遇到 JSON 结构边界、相邻引号或正文结束时为假。
func compactOpeningQuote(remainder []byte) bool {
	remainder = bytes.TrimLeft(remainder, compactJSONWhitespace)
	return len(remainder) != 0 && !strings.ContainsRune(`"{}[],:`, rune(remainder[0]))
}
