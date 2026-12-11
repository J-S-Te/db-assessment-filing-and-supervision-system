package filingaudit

import (
	"fmt"
	"sort"
	"strings"
	"unicode"
)

// DefaultPrefilterThreshold 是字面高相似度免模型阈值。
const DefaultPrefilterThreshold = 0.85

// TextSentence 是一句带来源和物理坐标的待比对文本。
type TextSentence struct {
	DocID    string
	Text     string
	Location string
}

// SentencePair 是字面矩阵中的一对句子。
type SentencePair struct {
	Left       TextSentence
	Right      TextSentence
	Similarity float64
}

// GraySentencePair 是必须交给模型裁决的句子。
// 只有一侧时表示孤立句；两侧同时存在时表示字面差异句对。
type GraySentencePair struct {
	Left       TextSentence
	Right      TextSentence
	Similarity float64
	Reason     string
}

// TextPrefilterResult 是跨材料字面预筛的可审计结果。
type TextPrefilterResult struct {
	Matched          []SentencePair
	Gray             []GraySentencePair
	LocalPass        bool
	MatchedSentences int
	SavedTokensEst   int
}

// SplitTextSentences 按中文句号、分号、换行和问叹号分句，并保留顺序坐标。
func SplitTextSentences(docID, text string) []TextSentence {
	return SplitTextSentencesAt(docID, text, nil)
}

// SplitTextSentencesAt 允许调用方给每句传入原件的实际物理坐标。
// 参数 docID、text、locations 分别为材料 ID、正文和可选坐标；坐标不足时回退到句序号。
func SplitTextSentencesAt(docID, text string, locations []string) []TextSentence {
	var sentences []TextSentence
	var builder strings.Builder
	flush := func() {
		raw := strings.TrimSpace(builder.String())
		builder.Reset()
		if raw == "" {
			return
		}
		index := len(sentences)
		location := fmt.Sprintf("第%d句", index+1)
		if index < len(locations) && strings.TrimSpace(locations[index]) != "" {
			location = strings.TrimSpace(locations[index])
		}
		sentences = append(sentences, TextSentence{DocID: docID, Text: raw, Location: location})
	}
	for _, r := range text {
		switch r {
		case 0x3002, 0xFF1B, ';', 0x000A, 0x000D, 0xFF01, '!', 0xFF1F, '?':
			flush()
		default:
			builder.WriteRune(r)
		}
	}
	flush()
	return sentences
}

// PrefilterStopWords 是等保审核中的高频套话；按长词优先剔除，避免套话抬高相似度。
var PrefilterStopWords = []string{
	"网络安全等级保护", "信息安全技术", "基本要求", "本定级对象", "本系统", "本平台",
	"严格按照", "依据", "根据", "按照", "应当", "应", "需要", "相关", "进行",
	"定级对象", "系统", "平台", "功能", "服务", "实现", "支持", "提供", "以及", "等",
}

func normalizePrefilterText(text string) string {
	value := strings.ToLower(text)
	for _, word := range PrefilterStopWords {
		value = strings.ReplaceAll(value, strings.ToLower(word), "")
	}
	var b strings.Builder
	for _, r := range value {
		if unicode.IsSpace(r) || unicode.IsPunct(r) {
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

// CharacterNGrams 返回规范化文本的字符级 2-Gram 集合；短文本退化为单字符集合。
func CharacterNGrams(text string) map[string]struct{} {
	value := []rune(normalizePrefilterText(text))
	grams := make(map[string]struct{})
	if len(value) == 0 {
		return grams
	}
	if len(value) == 1 {
		grams[string(value)] = struct{}{}
		return grams
	}
	for i := 0; i+1 < len(value); i++ {
		grams[string(value[i:i+2])] = struct{}{}
	}
	return grams
}

// SentenceSimilarity 返回 max(Jaccard, 0.8*Overlap)。
// Overlap 使用较短句的集合大小作分母，适配备案表简写、报告详写的长短句。
func SentenceSimilarity(left, right string) float64 {
	a, b := CharacterNGrams(left), CharacterNGrams(right)
	if len(a) == 0 && len(b) == 0 {
		return 1
	}
	if len(a) == 0 || len(b) == 0 {
		return 0
	}
	intersection := 0
	for gram := range a {
		if _, ok := b[gram]; ok {
			intersection++
		}
	}
	union := len(a) + len(b) - intersection
	jaccard := float64(intersection) / float64(union)
	overlap := float64(intersection) / float64(min(len(a), len(b)))
	return max(jaccard, 0.8*overlap)
}

// PrefilterSentences 计算 p×q 字面相似度矩阵并执行灰区路由。
// 参数 left、right 为两侧句子，threshold 为本地结清阈值；不大于 0 时使用 0.85。
// 返回值的 Gray 是唯一需要送模型的句对；LocalPass 为真时不需要 HTTP 调用。
func PrefilterSentences(left, right []TextSentence, threshold float64) TextPrefilterResult {
	if threshold <= 0 {
		threshold = DefaultPrefilterThreshold
	}
	result := TextPrefilterResult{}
	matchedRight := make([]bool, len(right))
	bestForLeft := make([]float64, len(left))
	bestIndexes := make([]int, len(left))
	for i := range bestForLeft {
		bestForLeft[i] = -1
		bestIndexes[i] = -1
	}
	for i, a := range left {
		bestIndex, best := -1, -1.0
		for j, b := range right {
			sim := SentenceSimilarity(a.Text, b.Text)
			if sim > best {
				best, bestIndex = sim, j
			}
			// 内层高分短路：命中阈值后无需继续计算当前句的其他候选。
			if sim >= threshold {
				result.Matched = append(result.Matched, SentencePair{Left: a, Right: b, Similarity: sim})
				matchedRight[j] = true
				result.MatchedSentences++
				result.SavedTokensEst += estimateSentenceTokens(a) + estimateSentenceTokens(b)
				bestForLeft[i] = sim
				bestIndex = -2
				break
			}
		}
		if bestIndex == -2 {
			continue
		}
		bestForLeft[i] = best
		bestIndexes[i] = bestIndex
	}
	for i, a := range left {
		if bestForLeft[i] >= threshold {
			continue
		}
		gray := GraySentencePair{Left: a, Similarity: bestForLeft[i], Reason: "字面差异或长度不对称，需语义裁决"}
		if bestIndexes[i] >= 0 && len(right) != 0 {
			gray.Right = right[bestIndexes[i]]
			matchedRight[bestIndexes[i]] = true
		}
		if gray.Right.Text == "" {
			gray.Reason = "左侧孤立句，未找到字面对应句"
		}
		result.Gray = append(result.Gray, gray)
	}
	for j, b := range right {
		if matchedRight[j] {
			continue
		}
		result.Gray = append(result.Gray, GraySentencePair{Right: b, Similarity: 0, Reason: "右侧孤立句，未找到字面对应句"})
	}
	result.LocalPass = len(result.Gray) == 0
	return result
}

func estimateSentenceTokens(sentence TextSentence) int {
	runes := len([]rune(normalizePrefilterText(sentence.Text)))
	if runes == 0 {
		return 0
	}
	return (runes + 1) / 2
}

// NeedsModel 用途 判断是否存在必须送语义模型的灰色句对。
// 参数 无。
// 返回值 灰区为空时为 false，调用方应跳过本次 HTTP 请求。
func (r TextPrefilterResult) NeedsModel() bool { return len(r.Gray) > 0 }

// SortGrayPairs 用途 让灰区句对输出保持稳定顺序，便于批量测试和审计回放。
func SortGrayPairs(pairs []GraySentencePair) {
	sort.SliceStable(pairs, func(i, j int) bool {
		left := pairs[i].Left.DocID + "\x00" + pairs[i].Left.Location + "\x00" + pairs[i].Right.DocID + "\x00" + pairs[i].Right.Location
		right := pairs[j].Left.DocID + "\x00" + pairs[j].Left.Location + "\x00" + pairs[j].Right.DocID + "\x00" + pairs[j].Right.Location
		return left < right
	})
}
