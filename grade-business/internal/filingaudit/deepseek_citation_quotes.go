package filingaudit

import (
	"strings"
	"unicode"
)

// minLooseCitationRunes 限制宽松匹配的最短引文长度，避免过短引文在原文里误配。
const minLooseCitationRunes = 6

// modelCitationQuote 用途 在一条已送审的原文里定位模型引文对应的实际片段。
// 参数 citation 为模型的引文，source 为被引用的已送审出处。
// 返回值 原文中可直接定位的连续片段及是否找到。完全一致时原样返回；只有空白、
// 全半角标点或勾选符号的写法不同时返回原文对应的片段，其余情况不算找到。
func modelCitationQuote(citation aiCitation, source preparedSource) (string, bool) {
	quote := strings.TrimSpace(citation.Quote)
	if quote != "" && strings.Contains(source.Prompt.Text, quote) {
		return quote, true
	}
	quote = strings.Join(strings.Fields(quote), " ")
	if quote == "" {
		return "", false
	}
	if strings.Contains(source.Prompt.Text, quote) {
		return quote, true
	}
	return looseCitationSpan(source.Prompt.Text, quote)
}

// looseCitationSpan 用途 按字词和勾选状态在原文中找回写法略有差异的引文。
// 参数 text 为实际送给模型的单条原文，quote 为排版空白已归一的模型引文。
// 返回值 原文中对应的连续片段；引文过短或归一后仍不能连续对应时返回假。
func looseCitationSpan(text, quote string) (string, bool) {
	key, offsets := citationKey(text)
	target, _ := citationKey(quote)
	if len(target) < minLooseCitationRunes {
		return "", false
	}
	start := citationKeyIndex(key, target)
	if start < 0 {
		return "", false
	}
	end := start + len(target)
	runes := []rune(text)
	return string(runes[offsets[start] : offsets[end-1]+1]), true
}

// citationKey 用途 把原文或引文归一为只保留字词和勾选状态的比较键。
// 参数 text 为已送审原文或模型引文。
// 返回值 依次排列的键字符，以及每个键字符在原文字符串中的下标。
func citationKey(text string) ([]rune, []int) {
	var key []rune
	var offsets []int
	position := 0
	for _, char := range text {
		mapped, keep := citationKeyRune(char)
		if keep {
			key = append(key, mapped)
			offsets = append(offsets, position)
		}
		position++
	}
	return key, offsets
}

// citationKeyRune 用途 归一一个字符在引文比较中的写法。
// 参数 char 为原文或引文中的一个字符。
// 返回值 比较键字符，以及该字符是否参与比较。空白、标点和格式字符不参与，
// 已勾选与未勾选的符号各自归为一类，全角字母数字转为半角。
func citationKeyRune(char rune) (rune, bool) {
	switch {
	case unicode.IsSpace(char) || unicode.IsPunct(char) || unicode.Is(unicode.Cf, char):
		return 0, false
	case char == '☑' || char == '☒' || char == '✓' || char == '✔' || char == '√':
		return '■', true
	case char == '□' || char == '☐':
		return '□', true
	case char >= '０' && char <= '９':
		return char - '０' + '0', true
	case char >= '！' && char <= '～':
		return char - 0xFEE0, true
	}
	return unicode.ToLower(char), true
}

// citationKeyIndex 用途 在比较键中查找引文键的首次位置。
// 参数 key 为原文的比较键，target 为引文的比较键。
// 返回值 首个匹配的键下标，找不到时为负数。
func citationKeyIndex(key, target []rune) int {
	for start := 0; start+len(target) <= len(key); start++ {
		if citationKeyEqual(key[start:start+len(target)], target) {
			return start
		}
	}
	return -1
}

// citationKeyEqual 用途 比较两段等长的比较键。
// 参数 key、target 为原文和引文的键片段。
// 返回值 逐字符相同时为真。
func citationKeyEqual(key, target []rune) bool {
	for index := range target {
		if key[index] != target[index] {
			return false
		}
	}
	return true
}
