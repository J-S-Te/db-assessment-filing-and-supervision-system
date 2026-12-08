package filingaudit

import (
	"regexp"
	"slices"
	"strings"

	"golang.org/x/text/width"
)

var topologyAssetNameSynonyms = [][]string{
	{"防火墙", "下一代防火墙", "边界防火墙"},
	{"堡垒机", "运维堡垒机"},
	{"日志审计", "日志审计系统"},
	{"Web应用防护", "WAF", "漏洞防护"},
	{"坐席", "坐席设备", "座席", "座席设备"},
}

var topologyServerOrdinal = regexp.MustCompile(`(服务器|server)(?:[-_#－—]?[0-9]{1,8}号?|\([0-9]{1,8}\))$`)

// targetAssetNameKey 用途 统一已知设备同义名并仅在名称比对中忽略服务器序号。
// 参数 name 为图像或报告中实际记载的完整设备名。
// 返回值 局部比对键，保留未登记的设备类型、型号及普通编号。
func targetAssetNameKey(name string) string {
	key := topologyLabelKey(width.Narrow.String(name))
	if aliases := topologyNameSynonyms(key); len(aliases) != 0 {
		return topologyLabelKey(aliases[0])
	}
	return topologyServerOrdinal.ReplaceAllString(key, "$1")
}

// topologyNameSynonyms 用途 获取一个名称在本业务口径中的完整同义词组。
// 参数 key 为已归一排版和大小写的完整设备名。
// 返回值 同义词原写法，未登记时返回空。
func topologyNameSynonyms(key string) []string {
	for _, aliases := range topologyAssetNameSynonyms {
		if slices.ContainsFunc(aliases, func(alias string) bool { return topologyLabelKey(alias) == key }) {
			return aliases
		}
	}
	return nil
}

// topologyLabelQuote 用途 从正文或视觉引文定位设备标签及其已知同义写法。
// 参数 text 为候选原文，label 为等待核对的图上标签。
// 返回值 未经改写的连续原文引文及定位状态。
func topologyLabelQuote(text, label string) (string, bool) {
	label = strings.TrimSpace(label)
	key := topologyLabelKey(width.Narrow.String(label))
	candidates := append([]string{label}, topologyNameSynonyms(key)...)
	if normalized := targetAssetNameKey(label); normalized != key && strings.Contains(key, "服务器") {
		candidates = append(candidates, normalized)
	}
	slices.SortStableFunc(candidates, func(first, second string) int { return len(second) - len(first) })
	for _, candidate := range candidates {
		if containsTopologyAssetSubject(text, candidate) {
			if quote, ok := semanticQuoteSpanWith(text, candidate, topologyLabelKey); ok {
				return quote, true
			}
		}
	}
	return "", false
}

// topologyAssetFindingEvidence 用途 保留资产数量原口径，并为设备同义名补足图文两侧原文。
// 参数 finding 为引用已校验的名称或数量对照事项。
// 返回值 同份报告同一原图和正文的证据，缺少可信配对时为空。
func topologyAssetFindingEvidence(finding reviewFinding) []Evidence {
	refs := pairedTopologyAssetEvidence(finding.Evidence, finding.Subject)
	imageName, textName := finding.DiagramAssetName, finding.DescriptionAssetName
	if finding.Field != topologyAssetIdentityField || imageName == "" || textName == "" ||
		targetAssetNameKey(imageName) != targetAssetNameKey(textName) {
		return refs
	}
	var names []Evidence
	for _, ref := range finding.Evidence {
		if (ref.Kind == "" && ref.Location != "" && containsTopologyAssetSubject(ref.Quote, textName)) ||
			(topologyImageObservation(ref) && containsTopologyAssetSubject(ref.Quote, imageName)) {
			names = append(names, ref)
		}
	}
	paired := topologyComparisonEvidence(names)
	if oneTopologyDiagram(paired) {
		return paired
	}
	return refs
}
