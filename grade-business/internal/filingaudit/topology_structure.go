package filingaudit

import "strings"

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

// compareStructuredTopology 用途 以同报告 R02 做结构化分区、设备和外部连接的逐项互证。
// 参数 job、reply 为同一本报告、其图像和模型转录。
// 返回值 原件引文及图像双边均得到确认的检查点。设备差异仍走既有预警收口。
func compareStructuredTopology(job targetVisionJob, reply topologyVisionReceipt) []AuditSubcheck {
	devices := decodeVisionItems[topologyVisionAsset](reply.Devices)
	if len(devices) == 0 {
		devices = decodeVisionItems[topologyVisionAsset](reply.Assets)
	}
	checks := targetTopologyAssets(job, devices)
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
		if !ok || !containsTopologyAssetSubject(ref.Quote, link.From) || !containsTopologyAssetSubject(ref.Quote, link.To) ||
			containsOne(ref.Quote, []string{"不连接", "不互联", "未连接", "不连通", "未接入", "无互联"}) ||
			link.Via != "" && !strings.Contains(comparable(ref.Quote), comparable(link.Via)) {
			continue
		}
		checks = append(checks, targetImageReceipt(job, topologyDimensionKey("links"), "拓扑图外部连线",
			observed, "拓扑图与 R02 均载明「"+observed+"」。", "", nil, []Evidence{ref}))
	}
	return checks
}
