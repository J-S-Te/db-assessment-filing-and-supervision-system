package filingaudit

import (
	"strings"
	"testing"
)

// TestTopologyAssetScopeKeepsPositionAndBothAssetChecks 用途 验证本地规则的位置、名称和数量各自需要可复查依据。
// 参数 t 为同一报告中有明确资产标识、图像和正文引用的测试上下文。
// 返回值 无。
func TestTopologyAssetScopeKeepsPositionAndBothAssetChecks(t *testing.T) {
	img := Evidence{AttachmentID: "report-fixture", ScopeID: report, Kind: "image", VisualRegionID: "region",
		Location: "第 11 段 · 图", Quote: "SW-01 图中资产名称核心交换机"}
	nameText := Evidence{AttachmentID: img.AttachmentID, ScopeID: report,
		Location: "第 12 段", Quote: "SW-01 正文资产名称汇聚交换机"}
	countImg := img
	countImg.Quote = "防火墙 ×2"
	countText := nameText
	countText.Quote = "防火墙 3 台"
	positionImage, positionText := img, nameText
	positionImage.Quote, positionText.Quote = "SW-01 位于业务区", "SW-01 部署于管理区"
	input := Result{RuleID: "assets", Status: "fail", Message: "设备位置与网络分区不符。",
		findings: []reviewFinding{
			{Kind: "defect", Code: "R02", Field: "topology_asset_location", Subject: "SW-01",
				Text: "设备位置与网络分区不符。", Evidence: []Evidence{positionImage, positionText}},
			{Kind: "defect", Code: "R02", Field: topologyAssetIdentityField, Subject: "SW-01",
				DiagramAssetName: "核心交换机", DescriptionAssetName: "汇聚交换机",
				Text: "设备名称有差异。", Evidence: []Evidence{img, nameText}},
			{Kind: "checked", Code: "R02", Field: topologyAssetCountField, Subject: "防火墙",
				Text: "防火墙数量一致。", Evidence: []Evidence{countImg, countText}},
		},
	}
	result := guardTopologyAssetResult(input)
	if result.Status != "fail" || len(result.findings) != 3 || !strings.Contains(result.Message, "设备位置") {
		t.Fatalf("位置、名称、数量为三个独立图文事项：%+v", result)
	}
	for _, finding := range result.findings {
		if finding.Kind != "defect" || len(finding.Evidence) != 2 || !topologyImageObservation(finding.Evidence[0]) {
			t.Errorf("差异必须有原图和同份报告正文：%+v", finding)
		}
	}
	if !strings.Contains(result.findings[1].Text, "核心交换机") ||
		!strings.Contains(result.findings[1].Text, "汇聚交换机") ||
		!strings.Contains(result.findings[2].Text, "图中为 2") ||
		!strings.Contains(result.findings[2].Text, "正文为 3 台") {
		t.Fatalf("应展示两侧可复查的实填资产名和数量：%+v", result.findings)
	}
}

// TestTopologyConfirmedCountDoesNotCreatePendingDuplicate 用途 验证已证实数量可支撑同一条汇总案语。
// 参数 t 为模型明细和本地复核案语完全一致的合成上下文。
// 返回值 无。
func TestTopologyConfirmedCountDoesNotCreatePendingDuplicate(t *testing.T) {
	const message = "核心交换机的图文数量不一致，图中为 2 台，正文为 3 台。"
	input := Result{RuleID: "assets", Status: "fail", Message: message,
		findings: []reviewFinding{{
			Kind: "defect", Code: "R02", Field: topologyAssetCountField, Subject: "核心交换机", Text: message,
			Evidence: []Evidence{
				{AttachmentID: "matched", ScopeID: report, Kind: "image", VisualRegionID: "region",
					Location: "第 11 段图", Quote: "核心交换机 2 台"},
				{AttachmentID: "matched", ScopeID: report,
					Location: "第 12 段", Quote: "正文记载核心交换机 3 台"},
			},
		}},
	}
	got := guardTopologyAssetResult(input)
	if got.Status != "fail" || len(got.findings) != 1 || got.findings[0].Kind != "defect" {
		t.Fatalf("已核确认的数量差异不能重复生成待核项：%+v", got)
	}
}

// TestTopologyScopeMovesUnprovenLocationToPending 用途 验证同位置单边或异件引文不能支持差异。
// 参数 t 为没有同一报告图文双证的测试上下文。
// 返回值 无。
func TestTopologyScopeMovesUnprovenLocationToPending(t *testing.T) {
	const message = "SW-01 的设备位置不一致。"
	finding := reviewFinding{Kind: "defect", Code: "R02", Field: "topology_asset_location", Subject: "SW-01", Text: message,
		Evidence: []Evidence{
			{AttachmentID: "report-a", ScopeID: report, Kind: "image", VisualRegionID: "region", Location: "原图", Quote: "SW-01 位于业务区"},
			{AttachmentID: "report-b", ScopeID: report, Location: "正文", Quote: "SW-01 位于管理区"},
		}}
	got := guardTopologyAssetResult(Result{RuleID: "assets", Status: "fail", Message: message, findings: []reviewFinding{finding}})
	if got.Status != "manual" || len(got.findings) != 1 || got.findings[0].Kind != "pending" {
		t.Fatalf("不同报告的图文差异必须保留为待核：%+v", got)
	}
}
