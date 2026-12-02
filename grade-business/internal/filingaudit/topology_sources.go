package filingaudit

import (
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"grade-business/internal/wordtext"
)

const topologyCaptionSubject = `本系统|系统|平台|网络|结构|架构|总体|整体|物理|逻辑|部署|安全|业务|现状`

var topologyFigureNumber = regexp.MustCompile(`^图[0-9一二三四五六七八九十百]+`)
var plainTopologyCaption = regexp.MustCompile(`^(?:` + topologyCaptionSubject + `)*拓扑图(?:示意)?$`)
var legacyTopologyOutline = regexp.MustCompile(`^\s*[0-9０-９]+(?:[.．][0-9０-９]+)*` +
	`(?:[.．、:：)）]+|[\s　]+)\s*`)
var legacyTopologyLeadIn = regexp.MustCompile(`^(?:该系统|本次|其|对象|` + topologyCaptionSubject +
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
		(strings.HasSuffix(caption, "拓扑图") || strings.HasSuffix(caption, "拓扑图示意"))
}

// FilingLegacyTopologyCaption 判断旧版 Word 的明确图题或直接指向配图的短句。
// 参数 text 为原件中的一段文字。
// 返回值 序号图题或明确图引语时为真，普通文字讨论保持未核验。
func FilingLegacyTopologyCaption(text string) bool {
	text = headingPrefix.ReplaceAllString(legacyTopologyOutline.ReplaceAllString(strings.TrimSpace(text), ""), "")
	if FilingTopologyCaption(text) {
		return true
	}
	caption := comparable(text)
	return utf8.RuneCountInString(caption) <= 32 && legacyTopologyLeadIn.MatchString(caption)
}

// LegacyTopologySite 绑定旧版 Word 的图题和唯一匹配的正文图片。
type LegacyTopologySite struct {
	Caption  string
	Location string
	Picture  wordtext.EmbeddedPicture
}

// FilingLegacyTopologySites 将已解析的正文内嵌图片关联到同一材料范围内的明确图题。
// 参数 lines 为保留原段号的当前报告范围，pictures 为原件解析出的全部可见正文图片。
// 返回值 有原件图题的有限位置，图片缺失或归属不明时仅保存图题。
func FilingLegacyTopologySites(lines []Line, pictures []wordtext.EmbeddedPicture) []LegacyTopologySite {
	paragraphs := make(map[int]Line, len(lines))
	for _, line := range lines {
		if number := legacyTopologyParagraph(line.Location); number > 0 {
			paragraphs[number] = line
		}
	}
	available := make(map[int][]wordtext.EmbeddedPicture)
	for _, picture := range pictures {
		if _, scoped := paragraphs[picture.Paragraph]; scoped {
			available[picture.Paragraph] = append(available[picture.Paragraph], picture)
		}
	}
	var sites []LegacyTopologySite
	counts := make(map[int]int)
	for _, line := range lines {
		if !FilingLegacyTopologyCaption(line.Text) || line.Location == "" {
			continue
		}
		site := LegacyTopologySite{Caption: line.Location}
		site.Picture = adjacentLegacyTopologyPicture(available, paragraphs, legacyTopologyParagraph(line.Location))
		if site.Picture.Paragraph > 0 {
			counts[site.Picture.Paragraph]++
			site.Location = paragraphs[site.Picture.Paragraph].Location + " · 旧版内嵌图像"
		}
		sites = append(sites, site)
	}
	for i := range sites {
		if counts[sites[i].Picture.Paragraph] > 1 {
			sites[i] = LegacyTopologySite{Caption: sites[i].Caption}
		}
	}
	return sites[:min(len(sites), TopologyEvidenceLimit)]
}

// legacyTopologyParagraph 解析旧版 Word 正文的原始段号。
// 参数 location 为原件解析器生成的定位。
// 返回值 从一开始的段号，定位不符合格式时为零。
func legacyTopologyParagraph(location string) int {
	value, ok := strings.CutPrefix(location, "第 ")
	if !ok {
		return 0
	}
	value, ok = strings.CutSuffix(value, " 段")
	if !ok {
		return 0
	}
	number, err := strconv.Atoi(value)
	if err != nil {
		return 0
	}
	return max(0, number)
}

// adjacentLegacyTopologyPicture 从图引语所在段及邻近空白排版段找唯一已验证的正文图片。
// 参数 available、paragraphs、number 为当前范围内的可见图片、原段落及明确图引语的原段号。
// 返回值 确认唯一归属的图片，缺失或存在多图时为空。
func adjacentLegacyTopologyPicture(available map[int][]wordtext.EmbeddedPicture,
	paragraphs map[int]Line, number int,
) wordtext.EmbeddedPicture {
	if number < 1 {
		return wordtext.EmbeddedPicture{}
	}
	var found wordtext.EmbeddedPicture
	for _, distance := range []int{0, -1, 1, -2, 2} {
		pictures := available[number+distance]
		if len(pictures) == 0 {
			continue
		}
		if distance == -2 || distance == 2 {
			middle := number + distance/2
			line, scoped := paragraphs[middle]
			if !scoped || strings.TrimSpace(line.Text) != "" || len(available[middle]) != 0 {
				continue
			}
		}
		if len(pictures) != 1 || found.Paragraph != 0 {
			return wordtext.EmbeddedPicture{}
		}
		found = pictures[0]
	}
	return found
}
