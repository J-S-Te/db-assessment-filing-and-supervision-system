// Package creditcode 校验法人和其他组织统一社会信用代码。
package creditcode

import "strings"

const alphabet = "0123456789ABCDEFGHJKLMNPQRTUWXY"

// Valid 用途 按 GB 32100 校验信用代码字符、行政区划段和校验位。
// 参数 code 为调用方已归一的统一社会信用代码。
// 返回值 18 位编码和校验位符合编码规则时为真。
func Valid(code string) bool {
	if !ValidCharacters(code) {
		return false
	}
	total, weight := 0, 1
	for i := range 17 {
		if i >= 2 && i < 8 && (code[i] < '0' || code[i] > '9') {
			return false
		}
		total += strings.IndexByte(alphabet, code[i]) * weight
		weight = weight * 3 % 31
	}
	return code[17] == alphabet[(31-total%31)%31]
}

// ValidCharacters 用途 检查编码长度和编码字符表。
// 参数 code 为调用方已归一的统一社会信用代码。
// 返回值 代码恰为 18 位且均属于国标字符集时为真。
func ValidCharacters(code string) bool {
	return len(code) == 18 && strings.IndexFunc(code, func(char rune) bool {
		return !strings.ContainsRune(alphabet, char)
	}) == -1
}
