package filingaudit

import (
	"slices"
	"strings"
	"testing"
)

// TestTopologyWarningPreservesDeviceRows 用途 验证一条待核保留每个设备的图文对照明细。
// 参数 t 为同一图中的双边设备、图中未匹配设备及可定位的正文测试上下文。
// 返回值 无。
func TestTopologyWarningPreservesDeviceRows(t *testing.T) {
	doc := Document{Kind: report, AttachmentID: "report", FileName: "报告.docx"}
	image := doc.evidenceAt("第 11 段 · 内嵌图像 image1.png", "终端接入设备")
	image.Kind, image.VisualRegionID = "image", "diagram"
	counted := image
	counted.Quote = "核心交换机"
	firewall := image
	firewall.Quote = "互联区边界防火墙"
	unknown := image
	unknown.Quote = "协议转换器"
	prose := doc.evidenceAt("第 10 段", "互联区设置核心交换机和防火墙")
	fr := []Evidence{firewall, prose}
	check := Result{RuleID: "assets", Status: "manual", findings: []reviewFinding{
		{Kind: "checked", Field: topologyAssetIdentityField, Subject: "核心交换机",
			Text: "图文设备名称一致", Evidence: []Evidence{counted, prose}},
		{Kind: "defect", Field: topologyAssetIdentityField, Subject: "防火墙",
			Text: "图文资产名称需核对", Evidence: fr},
		{Kind: "pending", Field: topologyAssetIdentityField, Subject: "图中未匹配设备",
			DiagramAssetName: "终端接入设备、协议转换器", Evidence: []Evidence{image, unknown}},
	}}
	settleTopologyVisualWarnings(&check, &Coverage{})
	if len(check.TopologyComparisons) != 4 {
		t.Fatalf("应保留四条逐设备回执：%+v", check.TopologyComparisons)
	}
	for _, subject := range []string{"防火墙", "终端接入设备", "协议转换器"} {
		if !slices.ContainsFunc(check.TopologyComparisons, func(row TopologyComparison) bool {
			return row.Subject == subject && row.Status == "pending" && len(row.Evidence) > 0
		}) {
			t.Errorf("设备 %q 缺少可定位待核行", subject)
		}
	}
	if len(check.findings) != 2 || !strings.Contains(check.findings[1].Text, "设备名称") {
		t.Fatalf("风险列表仍应只留一条同图复核：%+v", check.findings)
	}
}

// TestTopologyQuantityDoesNotSwallowOtherFindings 用途 验证数量卡片不吞并同图的网络结构与名称待核。
// 参数 t 为数量占位以及同图、不同核验维度的测试上下文。
// 返回值 无。
func TestTopologyQuantityDoesNotSwallowOtherFindings(t *testing.T) {
	image := Evidence{AttachmentID: "report", FileName: "报告.docx", Location: "第 11 段 · 内嵌图像 image1.png"}
	items := []AuditConclusion{
		{RuleIDs: []string{"assets"}, Conclusion: "pending", CheckKey: topologyAssetCountField,
			Title: "拓扑资产数量的核验范围", Reason: "正文未按设备给出同口径数量", Evidence: []Evidence{image}},
		{RuleIDs: []string{"assets"}, Conclusion: "pending", CheckKey: topologyVisualWordingField,
			Title: "拓扑图与报告图文差异", Reason: topologyVisualWarning + "：网络结构及边界、设备名称。", Evidence: []Evidence{image}},
	}
	if got := deduplicateConclusionsByFact(items); len(got) != 2 {
		t.Fatalf("数量和图文差异属于不同维度：%+v", got)
	}
}
