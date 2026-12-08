package filingaudit

import (
	"regexp"
	"strings"
	"unicode/utf8"
)

const topologyCaptionSubject = `本系统|系统|平台|网络|结构|架构|总体|整体|物理|逻辑|部署|安全|业务|现状`

var topologyFigureNumber = regexp.MustCompile(`^图[0-9一二三四五六七八九十百]+`)
var plainTopologyCaption = regexp.MustCompile(`^(?:` + topologyCaptionSubject + `)*(?:拓扑图|架构图)(?:示意)?$`)
var topologyOutline = regexp.MustCompile(`^\s*[0-9０-９]+(?:[.．][0-9０-９]+)*` +
	`(?:[.．、:：)）]+|[\s　]+)\s*`)
var topologyLeadIn = regexp.MustCompile(`^(?:该系统|本次|其|对象|` + topologyCaptionSubject +
	`)*拓扑图(?:如下图?(?:所示)?|见(?:下图|附图)|如(?:下图|图[0-9一二三四五六七八九十百]+)所示)$`)

// FilingTopologyCaption 判断正文行是否是定级报告中的明确网络拓扑图题。
// 参数 text 为原件在单段或单页中的一行文字。
// 返回值 明确图题时为真，仅在叙述中提到拓扑图时为假。
func FilingTopologyCaption(text string) bool {
	caption := comparable(text)
	if utf8.RuneCountInString(caption) > 48 {
		return false
	}
	if plainTopologyCaption.MatchString(caption) {
		return true
	}
	return topologyFigureNumber.MatchString(caption) &&
		(strings.HasSuffix(caption, "拓扑图") || strings.HasSuffix(caption, "拓扑图示意") ||
			strings.HasSuffix(caption, "架构图") || strings.HasSuffix(caption, "架构图示意"))
}

// wordTopologyCaption 判断 Word 的明确图题或直接指向配图的短句。
// 参数 text 为原件中的一段文字。
// 返回值 序号图题或明确图引语时为真，普通文字讨论保持未核验。
func wordTopologyCaption(text string) bool {
	text = headingPrefix.ReplaceAllString(topologyOutline.ReplaceAllString(strings.TrimSpace(text), ""), "")
	if FilingTopologyCaption(text) {
		return true
	}
	caption := comparable(text)
	return utf8.RuneCountInString(caption) <= 32 && topologyLeadIn.MatchString(caption)
}
