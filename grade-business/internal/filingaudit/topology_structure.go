package filingaudit

import (
	"encoding/json"
	"strings"
)

type diagramZoneReceipt struct {
	Name   string     `json:"name"`
	Report aiCitation `json:"report"`
}

type diagramLinkReceipt struct {
	From   string     `json:"from"`
	To     string     `json:"to"`
	Via    string     `json:"via"`
	Report aiCitation `json:"report"`
}

// decodeVisionStrings 用途 兼容新版字符串数组及旧版 {name} 对象的视觉回执。
// 参数 raw 为 zones/boundaries/connections 的 JSON 数组。
// 返回值 去空后的字符串列表，无法解码为空。
func decodeVisionStrings(raw []byte) []string {
	var values []string
	if json.Unmarshal(raw, &values) == nil {
		out := make([]string, 0, len(values))
		for _, value := range values {
			if strings.TrimSpace(value) != "" {
				out = append(out, strings.TrimSpace(value))
			}
		}
		return out
	}
	var objects []struct {
		Name string `json:"name"`
	}
	if json.Unmarshal(raw, &objects) != nil {
		return nil
	}
	out := make([]string, 0, len(objects))
	for _, item := range objects {
		if strings.TrimSpace(item.Name) != "" {
			out = append(out, strings.TrimSpace(item.Name))
		}
	}
	return out
}

// appendVisionStringReceipts 用途 核对图上安全域名称或边界设备是否在同份 R02 相应位置有描述。
// 参数 job、names、dimension、title 为视觉任务、图上名称、核验维度和卡片标题。
// 返回值 可以绑定原图及报告文字的核验回执。
func appendVisionStringReceipts(job targetVisionJob, names []string, dimension, title string) []AuditSubcheck {
	var checks []AuditSubcheck
	for _, name := range names {
		ref, ok := targetAliasReport(job, name)
		if !ok {
			continue
		}
		if dimension == "boundary" {
			ref.Quote = topologyBoundaryClause(job, ref)
			if ref.Quote == "" {
				continue
			}
		}
		if check, ok := topologyStringReceipt(job, dimension, title, name, []Evidence{ref}); ok {
			checks = append(checks, check)
		}
	}
	return checks
}

func topologyStringReceipt(job targetVisionJob, dimension, title, observed string, refs []Evidence) (AuditSubcheck, bool) {
	if len(refs) == 0 || strings.TrimSpace(observed) == "" {
		return AuditSubcheck{}, false
	}
	return targetImageReceipt(job, topologyDimensionKey(dimension), title, observed,
		"拓扑图与 R02 均明确记载「"+observed+"」。", "", nil, refs), true
}

// compareStructuredTopology 用途 以同报告 R02 做结构化分区、设备和外部连接的逐项互证。
// 参数 job、reply 为同一本报告、其图像和模型转录。
// 返回值 原件引文及图像双边均得到确认的检查点。设备差异仍走既有预警收口。
func compareStructuredTopology(job targetVisionJob, reply topologyVisionReceipt) []AuditSubcheck {
	devices := decodeVisionItems[topologyVisionAsset](reply.Devices)
	if len(devices) == 0 {
		devices = decodeVisionItems[topologyVisionAsset](reply.Assets)
	}
	checks := targetTopologyAssets(job, devices)
	extra := appendVisionStringReceipts(job, decodeVisionStrings(reply.Boundaries), "boundary", "拓扑图边界设备")
	extra = append(extra, appendVisionStringReceipts(job, decodeVisionStrings(reply.Zones), "zones", "拓扑图安全域")...)
	for _, connection := range decodeVisionStrings(reply.Connections) {
		from, to, ok := strings.Cut(connection, "->")
		if !ok {
			continue
		}
		from, to = strings.TrimSpace(from), strings.TrimSpace(to)
		for _, source := range job.sources {
			if source.Ref.materialKey() != job.doc.materialKey() || source.Ref.Kind != "" || source.Ref.Location == "" {
				continue
			}
			quote := topologyConnectionClause(source.Prompt.Text, from, to)
			if quote == "" {
				continue
			}
			ref := source.Ref
			ref.Quote = evidenceQuote(quote)
			if check, ok := topologyStringReceipt(job, "links", "拓扑图连接关系", connection, []Evidence{ref}); ok {
				extra = append(extra, check)
			}
			break
		}
	}
	checks = append(checks, extra...)
	index := indexPreparedSources(job.sources)
	zones := decodeVisionItems[diagramZoneReceipt](reply.Zones)
	if len(zones) <= 30 {
		for _, zone := range zones {
			if zone.Name == "" || len([]rune(zone.Name)) > 64 {
				continue
			}
			item := topologyVisionItem{Dimension: "zones", Status: "match", Observed: zone.Name, Citation: zone.Report}
			ref, ok := topologyDimensionSource(job, item, index)
			if ok && containsTopologyAssetSubject(ref.Quote, zone.Name) {
				checks = append(checks, targetImageReceipt(job, topologyDimensionKey("zones"), "拓扑图安全域分区",
					zone.Name, "拓扑图与 R02 均标有「"+zone.Name+"」。", "", nil, []Evidence{ref}))
			}
		}
	}
	links := decodeVisionItems[diagramLinkReceipt](reply.ExternalLinks)
	if len(links) > 30 {
		return checks
	}
	for _, link := range links {
		if link.From == "" || link.To == "" || comparable(link.From) == comparable(link.To) {
			continue
		}
		observed := link.From + " → " + link.To
		item := topologyVisionItem{Dimension: "links", Status: "match", Observed: observed, Citation: link.Report}
		ref, ok := topologyDimensionSource(job, item, index)
		quote := topologyConnectionClause(ref.Quote, link.From, link.To)
		if !ok || quote == "" || link.Via != "" && !strings.Contains(comparable(quote), comparable(link.Via)) {
			continue
		}
		ref.Quote = evidenceQuote(quote)
		checks = append(checks, targetImageReceipt(job, topologyDimensionKey("links"), "拓扑图外部连线",
			observed, "拓扑图与 R02 均载明「"+observed+"」。", "", nil, []Evidence{ref}))
	}
	return checks
}

// topologyConnectionClause 用途 核实同一段真实正文确实描述了一对节点的连接。
// 参数 text、from、to 为 R02 原文和图中两端的设备或区域。
// 返回值 两端同时出现且满足正向连接的原句，证据不足时为空。
func topologyConnectionClause(text, from, to string) string {
	if !specificTargetAssetName(from) || !specificTargetAssetName(to) || comparable(from) == comparable(to) {
		return ""
	}
	for _, clause := range topologyQuantityClauses(text) {
		if topologyNamesConnected(clause, from, to) &&
			!containsOne(clause, []string{"不连接", "不互联", "未连接", "不相连", "不连通", "未接入",
				"无互联", "未互联", "无连接", "不接入", "禁止连接", "禁止互联", "未联通", "断开", "计划连接", "计划接入"}) {
			return strings.TrimSpace(clause)
		}
	}
	return ""
}

// topologyNamesConnected 用途 排除共同出现在设备清单或各自连接第三方的两个节点。
// 参数 clause、from、to 为同一原句和已校验的图上节点名。
// 返回值 句中存在直接绑定这两个名称的连接表达时为真。
func topologyNamesConnected(clause, from, to string) bool {
	if !containsTopologyAssetSubject(clause, from) || !containsTopologyAssetSubject(clause, to) {
		return false
	}
	text, first, second := topologyLabelKey(clause), topologyLabelKey(from), topologyLabelKey(to)
	if strings.Index(text, first) > strings.Index(text, second) {
		first, second = second, first
	}
	_, rest, _ := strings.Cut(text, first)
	middle, after, found := strings.Cut(rest, second)
	if !found {
		return false
	}
	if validTopologyDimensionEvidence("links", middle) && !containsOne(middle, []string{"及", "和", "且", "同时", "分别"}) {
		return true
	}
	if middle == "与" || middle == "和" || middle == "同" {
		return strings.HasPrefix(after, "相连") || strings.HasPrefix(after, "互联") ||
			strings.HasPrefix(after, "互通") || strings.HasPrefix(after, "连通")
	}
	return false
}

// topologyBoundaryClause 用途 确认边界设备的正文实填涉及边界或隔离职责。
// 参数 job、ref 为本图任务和已经匹配的设备名称出处。
// 返回值 连续的边界设备职责原句，仅有设备名称时为空。
func topologyBoundaryClause(job targetVisionJob, ref Evidence) string {
	for _, source := range job.sources {
		if source.Ref.materialKey() != ref.materialKey() || source.Ref.Location != ref.Location {
			continue
		}
		for _, clause := range topologyQuantityClauses(source.Prompt.Text) {
			if containsTopologyAssetSubject(clause, ref.Quote) && containsOne(clause, []string{"边界", "隔离", "访问控制"}) &&
				!containsOne(clause, []string{"未配置", "未部署", "无边界", "不隔离"}) {
				return strings.TrimSpace(clause)
			}
		}
	}
	return ""
}
