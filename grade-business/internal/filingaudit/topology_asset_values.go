package filingaudit

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/text/width"
)

const topologyAssetCountField = "topology_asset_count"
const topologyCountValue = `([0-9]{1,9}|[零〇一二两三四五六七八九十]{1,3})\s*(台|套|个)`

var (
	topologyCountPrefix = regexp.MustCompile(`^` +
		`(?:[\s:=()]+|图中|图示|图例|图上|正文|报告|网络拓扑结构描述|网络拓扑描述|说明|记载|显示|标注|可见|` +
		`部署在|部署于|位于|部署|装有|设有|配置|安装|设置|有|在|于)*`)
	topologyCountZone = regexp.MustCompile(`^(dmz(?:区)?|` +
		`[\p{Han}a-z0-9_-]{1,16}?(?:区域|分区|网段|机房|区))`)
	topologyCountAfter = regexp.MustCompile(`^\s*(?:\(|数量\s*[:=]?|[:=]|共计|合计|总计|共|为|有)?\s*` +
		topologyCountValue + `\s*\)?$`)
	topologyCountMarked = regexp.MustCompile(`^\s*(?:\(|（)?\s*(?:数量\s*[:=]?|[×x*])\s*` +
		`([0-9]{1,9}|[零〇一二两三四五六七八九十]{1,3})\s*\)?$`)
	topologyCountBefore   = regexp.MustCompile(topologyCountValue + `\s*$`)
	topologyCountNonExact = regexp.MustCompile(`[0-9][.,][0-9]|[~～<>≤≥+±]|每|各|分别|至少|至多|` +
		`不少于|不超过|大于|小于|约|左右|以上|以下|若干|示意|计划|拟部署|预计`)
	topologyAssetIdentifier = regexp.MustCompile(`[a-z][a-z0-9_.-]*[0-9]`)
	topologyCountQualifier  = regexp.MustCompile(`^(?:(?:主用|备用|核心|汇聚|接入|边界|出口|入口|主备))?$`)
)

type topologyAssetAmount struct {
	count                 int
	unit, zone, qualifier string
}

// verifyTopologyAssetCount 用途 使用同一份报告图文中的确定数量核对模型意见。
// 参数 finding 为模型数量项，refs 为通过同报告图文验证的来源。
// 返回值 带有原件引文的数量一致、不一致或待核事项。
func verifyTopologyAssetCount(finding reviewFinding, refs []Evidence) reviewFinding {
	image, diagram, imageOK := topologyAmountSide(refs, finding.Subject, "image")
	text, prose, textOK := topologyAmountSide(refs, finding.Subject, "")
	differentZones := image.zone != text.zone
	differentUnits := image.unit != "" && text.unit != "" && image.unit != text.unit
	if !imageOK || !textOK || diagram.materialKey() != prose.materialKey() ||
		differentZones || image.qualifier != text.qualifier || differentUnits {
		subject := finding.Subject
		if subject == "" {
			subject = "设备资产"
		}
		finding.Kind = "pending"
		finding.Text = subject + "缺少同一设备范围、同一口径的明确图文数量，需复核。"
		return finding
	}
	finding.Kind, finding.Source = "checked", "local_rules"
	device := image.qualifier + finding.Subject
	if containsTopologyAssetSubject(diagram.Quote, device) && containsTopologyAssetSubject(prose.Quote, device) {
		finding.Subject = device
	}
	finding.Place = image.zone
	if finding.Place == "" {
		finding.Place = diagram.Location
	}
	finding.Evidence = []Evidence{diagram, prose}
	relation := "一致"
	if image.count != text.count {
		finding.Kind = "defect"
		relation = "不一致"
	}
	finding.Text = fmt.Sprintf("%s的图文数量%s，图中为 %s，正文为 %s。", device, relation,
		strings.TrimSpace(fmt.Sprintf("%d %s", image.count, image.unit)),
		strings.TrimSpace(fmt.Sprintf("%d %s", text.count, text.unit)))
	return finding
}

// topologyAmountSide 用途 找到图像或正文一侧唯一可核实的明确数量。
// 参数 refs 为已配对的引文，subject 为设备，kind 为图像或正文来源类型。
// 返回值 数量、其原件引文及是否没有其他相冲突的值或范围。
func topologyAmountSide(refs []Evidence, subject, kind string) (topologyAssetAmount, Evidence, bool) {
	var amount topologyAssetAmount
	var source Evidence
	for _, ref := range refs {
		if ref.Kind != kind {
			continue
		}
		current, ok := topologyAmountFromQuote(ref.Quote, subject)
		if !ok {
			continue
		}
		if source.Location != "" && (source.materialKey() != ref.materialKey() || current != amount) {
			return topologyAssetAmount{}, Evidence{}, false
		}
		amount, source = current, ref
	}
	return amount, source, source.Location != ""
}

// topologyAmountFromQuote 用途 从同一语句内读取设备旁紧邻的数量与归属范围。
// 参数 quote 为原件引文，subject 为当前核验的设备名称或设备组。
// 返回值 只有唯一、明确且带单位的数量时返回可比值。
func topologyAmountFromQuote(quote, subject string) (topologyAssetAmount, bool) {
	normalized := strings.ToLower(width.Narrow.String(quote))
	name := strings.ToLower(width.Narrow.String(strings.TrimSpace(subject)))
	if topologyCountNonExact.MatchString(normalized) {
		return topologyAssetAmount{}, false
	}
	var values []topologyAssetAmount
	for _, clause := range topologyQuantityClauses(normalized) {
		clause = strings.TrimSpace(clause)
		for _, start := range topologyAssetSubjectStarts(clause, name) {
			if entry, ok := topologyAmountAtSubject(clause, name, start); ok && !slices.Contains(values, entry) {
				values = append(values, entry)
			}
		}
	}
	if len(values) != 1 {
		return topologyAssetAmount{}, false
	}
	return values[0], true
}

// topologyQuantityClauses 用途 将拓扑设备数量分成独立语句，避免借用附近其他设备的数值。
// 参数 text 为图像观察或正文段落的原始文字。
// 返回值 保留各连续原文片段，不跨标点拼接设备和数量。
func topologyQuantityClauses(text string) []string {
	return strings.FieldsFunc(text, func(r rune) bool {
		return strings.ContainsRune("。｡；;，,、､！!？?\n", r)
	})
}

// topologyAmountAtSubject 用途 读取设备前后紧邻的数量及同语句中的明确分区。
// 参数 clause 为归一后的语句，name 为实际设备名，start 为设备名的起点。
// 返回值 当前出现处的数量与范围，字面不能唯一对应时返回假。
func topologyAmountAtSubject(clause, name string, start int) (topologyAssetAmount, bool) {
	before, after := clause[:start], clause[start+len(name):]
	quantity := topologyCountAfter.FindStringSubmatch(after)
	if marked := topologyCountMarked.FindStringSubmatch(after); quantity == nil && marked != nil {
		quantity = []string{marked[0], marked[1], ""}
	}
	if quantity == nil && strings.TrimSpace(after) == "" {
		if indexes := topologyCountBefore.FindStringSubmatchIndex(before); indexes != nil {
			quantity = topologyCountBefore.FindStringSubmatch(before)
			before = before[:indexes[0]]
		}
	}
	if quantity == nil {
		return topologyAssetAmount{}, false
	}
	scope := topologyCountPrefix.ReplaceAllString(before, "")
	zone := topologyCountZone.FindString(scope)
	rest := strings.TrimPrefix(scope, zone)
	if zone != "" {
		rest = strings.TrimPrefix(strings.TrimPrefix(strings.TrimSpace(rest), "内"), "的")
	}
	qualifier := topologyCountPrefix.ReplaceAllString(rest, "")
	if !topologyCountQualifier.MatchString(qualifier) {
		return topologyAssetAmount{}, false
	}
	count, ok := topologyPrintedCount(quantity[1])
	return topologyAssetAmount{count: count, unit: quantity[2], zone: zone, qualifier: qualifier}, ok
}

// topologyPrintedCount 用途 归一阿拉伯数字和百以内的中文数量写法。
// 参数 raw 为有明确单位的原件数词。
// 返回值 字面可识别时返回非负整数及真。
func topologyPrintedCount(raw string) (int, bool) {
	if number, err := strconv.Atoi(raw); err == nil {
		return number, true
	}
	digits := map[string]int{"零": 0, "〇": 0, "一": 1, "二": 2, "两": 2, "三": 3,
		"四": 4, "五": 5, "六": 6, "七": 7, "八": 8, "九": 9}
	before, after, tens := strings.Cut(raw, "十")
	if !tens {
		number, ok := digits[raw]
		return number, ok
	}
	tensDigit, onesDigit := 1, 0
	if before != "" {
		tensDigit = digits[before]
	}
	if after != "" {
		onesDigit = digits[after]
	}
	return tensDigit*10 + onesDigit, tensDigit > 0 && (after == "" || onesDigit > 0)
}

// containsTopologyAssetSubject 用途 查验引文是否指向指定的实际型号或设备类别。
// 参数 quote 为原件引文，subject 为模型点名的设备。
// 返回值 设备型号保留编号边界，有唯一完整词段时才视为引用了该型号。
func containsTopologyAssetSubject(quote, subject string) bool {
	name := strings.ToLower(width.Narrow.String(strings.TrimSpace(subject)))
	if strings.ContainsAny(name, "abcdefghijklmnopqrstuvwxyz0123456789") {
		return len(topologyAssetSubjectStarts(strings.ToLower(width.Narrow.String(quote)), name)) > 0
	}
	return strings.Contains(comparable(quote), comparable(subject))
}

// topologyAssetSubjectStarts 用途 查找设备名出现处，并排除更长编号内的子串。
// 参数 text、name 分别为归一后的原文和需查找的设备名称。
// 返回值 可作为设备名称的各字节起点。
func topologyAssetSubjectStarts(text, name string) []int {
	if name == "" {
		return nil
	}
	var starts []int
	for offset := 0; offset < len(text); {
		index := strings.Index(text[offset:], name)
		if index < 0 {
			break
		}
		start := offset + index
		end := start + len(name)
		leftID := topologyIdentifierByte(name[0]) && start > 0 &&
			(topologyIdentifierByte(text[start-1]) || start > 1 && text[start-1] == '.' &&
				topologyIdentifierByte(text[start-2]))
		rightID := topologyIdentifierByte(name[len(name)-1]) && end < len(text) &&
			(topologyIdentifierByte(text[end]) || end+1 < len(text) && text[end] == '.' &&
				topologyIdentifierByte(text[end+1]))
		if !leftID && !rightID {
			starts = append(starts, start)
		}
		offset = end
	}
	return starts
}

// topologyIdentifierByte 用途 判断可组成同一设备型号的半角字节。
// 参数 b 为已经转成小写的原文字节。
// 返回值 字母、数字、下划线或连字符时为真。
func topologyIdentifierByte(b byte) bool {
	return b >= 'a' && b <= 'z' || b >= '0' && b <= '9' || b == '_' || b == '-'
}
