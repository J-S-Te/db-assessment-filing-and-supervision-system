package filingaudit

import (
	"slices"
	"testing"
)

// TestTargetTopologyChecksNamedDevicesIndependently 用途 核对设备名称、数量和部署位置按同设备独立裁决。
// 参数 t 为图像转录和定级报告 R02 的合成引用。
// 返回值 无。边界关系不可读、邻设备数量或设备范围冲突影响其他资产时失败。
func TestTargetTopologyChecksNamedDevicesIndependently(t *testing.T) {
	doc := Document{Kind: report, AttachmentID: "report", FileName: "报告.docx"}
	ref := func(id, location, quote string) preparedSource {
		return preparedSource{Prompt: promptSource{ID: id, Text: quote}, Ref: doc.evidenceAt(location, quote)}
	}
	dbText := "业务区数据库服务器2台"
	firewallText := "政务外网区FW01边界防火墙1台"
	job := targetVisionJob{doc: doc, image: Image{Topology: true, RuleID: "assets", Data: []byte("fixture"), Location: "第 9 段 · 内嵌图像 image1.png"},
		sources: []preparedSource{ref("database", "第 4 段", dbText), ref("firewall", "第 5 段", firewallText)}}
	receipts := targetTopologyAssets(job, []topologyVisionAsset{
		{DiagramName: "数据库服务器", ReportName: "数据库服务器", DiagramQuote: "业务区数据库服务器3台",
			DiagramZone: "业务区", ReportZone: "业务区", Report: aiCitation{SourceID: "database", Quote: dbText}},
		{DeviceID: "FW01", DiagramName: "边界防火墙", ReportName: "边界防火墙", DiagramQuote: "业务区FW01边界防火墙1台",
			DiagramZone: "业务区", ReportZone: "政务外网区", Report: aiCitation{SourceID: "firewall", Quote: firewallText}},
		{DiagramName: "负载均衡", ReportName: "边界防火墙", DiagramQuote: "负载均衡3台",
			Report: aiCitation{SourceID: "firewall", Quote: firewallText}},
	})
	if !slices.ContainsFunc(receipts, func(r AuditSubcheck) bool {
		return r.Key == topologyAssetCountField && r.Status == "issue_found" &&
			r.finding.Subject == "数据库服务器" && len(r.Evidence) == 2
	}) {
		t.Fatalf("应从同设备原文确认数量差异: %+v", receipts)
	}
	if !slices.ContainsFunc(receipts, func(r AuditSubcheck) bool {
		return r.Key == topologyAssetIdentityField && r.Status == "checked" &&
			r.finding.Subject == "数据库服务器"
	}) {
		t.Fatalf("数量差异不能作废同设备名称结果: %+v", receipts)
	}
	if !slices.ContainsFunc(receipts, func(r AuditSubcheck) bool {
		return r.Key == topologyAssetLocationField && r.Status == "issue_found" && r.finding.Subject == "FW01"
	}) {
		t.Fatalf("同一设备编号应支持独立部署位置差异: %+v", receipts)
	}
	if !slices.ContainsFunc(receipts, func(r AuditSubcheck) bool {
		return r.finding.DiagramAssetName == "负载均衡" && r.Status == "insufficient_evidence" && len(r.Evidence) == 1
	}) {
		t.Fatal("没有共同身份时应保留原图位置待核")
	}
}

// TestTargetTopologyLocatesSeatEquipmentFromActualR02 用途 仅在正文能定位确定的坐席设备别名时补足原文依据。
// 参数 t 为图中短标签和报告精确文字夹具。
// 返回值 无，转录省略原文引用或遇到不唯一辖域时误判会失败。
func TestTargetTopologyLocatesSeatEquipmentFromActualR02(t *testing.T) {
	doc := Document{Kind: report, AttachmentID: "report", FileName: "报告.docx"}
	ref := doc.evidenceAt("第 10 段", "部署了坐席设备")
	job := targetVisionJob{doc: doc, image: Image{Topology: true, RuleID: "assets", Data: []byte("fixture"),
		Location: "第 12 段 · 内嵌图像 image1.png"},
		sources: []preparedSource{{Prompt: promptSource{ID: "R02-10", Text: ref.Quote}, Ref: ref}}}
	reports := []topologyVisionAsset{{DiagramName: "坐席", DiagramQuote: "坐席"}}
	got := targetTopologyAssets(job, reports)
	if len(got) != 1 || got[0].Status != "checked" || got[0].Evidence[1].Quote != "坐席设备" {
		t.Fatalf("应定位到正文坐席设备字面: %+v", got)
	}
	other := job.sources[0]
	other.Ref.Location, other.Prompt.ID = "第 11 段", "R02-11"
	job.sources = append(job.sources, other)
	got = targetTopologyAssets(job, reports)
	if len(got) != 1 || got[0].Status != "insufficient_evidence" {
		t.Fatal("正文多个同名设备不能自动关联到其中一个")
	}
}
