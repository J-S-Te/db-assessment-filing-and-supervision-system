package filingaudit

import (
	"bytes"
	"strings"
)

// compactReplyJSON 用途 去掉供应商附加的 JSON 包装并恢复字符串内的常见转义。
// 参数 raw 为模型正文。
// 返回值 去除包装的正文，结构性缺失继续由 JSON 解码器拒绝。
func compactReplyJSON(raw []byte) []byte {
	raw = bytes.TrimSpace(bytes.TrimPrefix(bytes.TrimSpace(raw), []byte{0xef, 0xbb, 0xbf}))
	if bytes.HasPrefix(raw, []byte("```")) && bytes.HasSuffix(raw, []byte("```")) {
		line, content, found := bytes.Cut(raw, []byte{'\n'})
		tag := strings.TrimSpace(string(line))
		if found && (tag == "```" || strings.EqualFold(tag, "```json")) {
			raw = bytes.TrimSpace(bytes.TrimSuffix(content, []byte("```")))
		}
	}
	return raw
}

// repairCompactStrings 用途 只转义字符串里的原有控制字符和裸反斜杠。
// 参数 raw 为 JSON 片段，结构位置、引号和未完成的 Unicode 转义不做猜测。
// 返回值 保持字符串字面意义的 JSON 候选。
func repairCompactStrings(raw []byte) []byte {
	var output []byte
	inString := false
	for i := 0; i < len(raw); i++ {
		char := raw[i]
		switch {
		case char == '"':
			inString = !inString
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
			output = append(output, char)
		}
	}
	return output
}
