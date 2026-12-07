package filingaudit

import (
	"regexp"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/text/width"
)

const topologyOCRLabelPrefix = "本机 OCR 标签（仅供待核）："

const topologyOCRCheck = "topology_ocr_labels"

var topologyOCRLabel = regexp.MustCompile(`(?i)` +
	`[a-z][a-z0-9._/-]{1,31}|[\p{Han}]{0,9}服务器|政务云|政务外网|策略路由|坐席|座席|[\p{Han}a-z0-9_-]{1,12}?(?:区域|分区|网段|机房|区)|` +
	`防火墙|交换机|路由器|网关|堡垒机|服务器|网闸|负载均衡|无线控制器|接入点`)

var topologyOCRAbbreviation = regexp.MustCompile(`^[A-Z]{2,6}$`)

// topologyOCRSources 用途 为拓扑续审提取本机识别且同一图的有效视觉观察尚未提供的标签。
// 参数 doc 为当前定级报告，observations 为本轮已取得的视觉依据。
// 返回值 有原图出处的有限摘录，证据类型为定位线索，不能确认图文结论。
func topologyOCRSources(doc Document, observations []preparedSource) []preparedSource {
	if doc.Kind != report || doc.AttachmentID == "" || len(doc.LocalTopologyText) == 0 ||
		len(topologyAssetTextSources(doc, 0)) == 0 {
		return nil
	}
	var sources []preparedSource
	for _, item := range doc.LocalTopologyText {
		if item.Location == "" || item.Text == "" || item.Failure != "" {
			continue
		}
		labels := missingTopologyOCRLabels(doc, item, observations)
		if len(labels) == 0 {
			continue
		}
		source := aiSource(0, doc, item.Location)
		source.Prompt.ID = "TO" + strconv.Itoa(len(sources)+1)
		source.Prompt.RuleID, source.Prompt.Kind = "assets", "image_location"
		source.Prompt.Text = topologyOCRLabelPrefix + strings.Join(labels, " · ")
		source.Ref.Kind, source.Ref.Quote = source.Prompt.Kind, source.Prompt.Text
		sources = append(sources, source)
		if len(sources) == TopologyEvidenceLimit {
			break
		}
	}
	return sources
}

// isTopologyOCRHint 用途 在证据归并时识别本机标签线索。
// 参数 ref 为已经绑定实际材料及位置的引文。
// 返回值 引文来自本机 OCR 且只有定位线索效力时为真。
func isTopologyOCRHint(ref Evidence) bool {
	return ref.Kind == "image_location" && strings.HasPrefix(ref.Quote, topologyOCRLabelPrefix)
}

// missingTopologyOCRLabels 用途 只保留当前图片中未被同图有效观察覆盖的设备或区域标签。
// 参数 doc、item、observations 分别为材料归属、本机转写及视觉依据。
// 返回值 按图上读取顺序去重的最多八个脱敏标签。
func missingTopologyOCRLabels(doc Document, item TopologyText, observations []preparedSource) []string {
	visual := slices.DeleteFunc(slices.Clone(observations), func(source preparedSource) bool {
		return source.Prompt.RuleID != "assets" || source.Ref.materialKey() != doc.materialKey() ||
			!visualLocationIncludes(item.Location, source.Ref.Location) || !topologyImageObservation(source.Ref)
	})
	var labels []string
	seen := make(map[string]bool)
	for _, label := range topologyOCRLabel.FindAllString(width.Narrow.String(maskPersonalData(item.Text)), -1) {
		key := strings.ToUpper(label)
		if seen[key] || !isTopologyOCRLabel(label) || slices.ContainsFunc(visual, func(source preparedSource) bool {
			return containsTopologyAssetSubject(source.Ref.Quote, label)
		}) {
			continue
		}
		labels, seen[key] = append(labels, label), true
		if len(labels) == 8 {
			break
		}
	}
	return labels
}

// isTopologyOCRLabel 用途 从转写中的文本片段限制设备缩写、型号和区域标签。
// 参数 label 为有界的 OCR 候选片段。
// 返回值 候选是可用于拓扑设备定位的标签时为真。
func isTopologyOCRLabel(label string) bool {
	if label[0] >= 128 || topologyAssetModel.MatchString(label) || topologyOCRAbbreviation.MatchString(label) {
		return true
	}
	switch strings.ToUpper(label) {
	case "WEB", "FW", "SW", "DMZ", "WAF", "VPN", "IDS", "IPS", "AC", "AP", "LB", "NAC", "OLT", "UTM":
		return true
	}
	return topologyAssetIdentifier.MatchString(strings.ToLower(label))
}
