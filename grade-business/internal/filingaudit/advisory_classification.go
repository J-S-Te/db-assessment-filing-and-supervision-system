package filingaudit

import (
	"regexp"
	"strings"
)

var advisoryCue = regexp.MustCompile(`建议|宜|可补充|可完善|可优化|可进一步|不够详尽|不够具体|不够完整|描述较简单|描述不够|表述不清|表述不够|格式|模板|措辞|略显空泛`)

var hardDefectCue = regexp.MustCompile(`不一致|矛盾|错误|缺少|缺失|未填写|未填|未勾选|未采用|不符合|未盖章|未签字|等级为|编号为|日期为|数量为|实际为|应为`)

// hasBlankEvidence 用途 判断模型引文是否指向实际空栏或未勾选项。
func hasBlankEvidence(refs []aiCitation) bool {
	for _, ref := range refs {
		text := NormalizeEntityText(ref.Quote)
		if strings.Contains(text, "未填") || strings.Contains(text, "未勾选") ||
			strings.Contains(text, "未填写") || strings.Contains(text, "空白") {
			return true
		}
	}
	return false
}

// IsAdvisoryText 用途 判断一条意见是否只是完善建议而非原则性合规缺陷。
// 参数 text 为模型意见；同时含硬事实冲突词时不降级。
func IsAdvisoryText(text string) bool {
	text = comparable(text)
	return advisoryCue.MatchString(text) && !hardDefectCue.MatchString(text)
}
