package filingaudit

import (
	"encoding/json"
	"testing"
)

// TestTopologyAssetComparisonsKeepPairedCitations 用途 校验发布后逐设备结论仍有各自的证据。
// 参数 t 为测试环境。
// 返回值 无，已核对结论缺一侧或跨材料时不进入已核对列表。
func TestTopologyAssetComparisonsKeepPairedCitations(t *testing.T) {
	image := Evidence{AttachmentID: "report", FileName: "定级报告.docx",
		Location: "第 11 段 · 内嵌图像 p11.png", Quote: "核心交换机", Kind: "image",
		VisualRegionID: "e809431659f31e8b4dbaf012e225677b0268861154fabcde307775212bb23765"}
	text := Evidence{AttachmentID: "report", FileName: "定级报告.docx",
		Location: "第 12 段", Quote: "网络拓扑描述标有核心交换机"}
	foreign := text
	foreign.ScopeID = "other"
	checks := []Result{{RuleID: "assets", Status: "manual", TopologyStatus: topologyObserved,
		findings: []reviewFinding{
			{Kind: "checked", Field: topologyAssetIdentityField, Subject: "核心交换机",
				Text: "图和正文均实填核心交换机", Evidence: []Evidence{image, text}},
			{Kind: "checked", Field: topologyAssetIdentityField, Subject: "核心交换机",
				Text: "不同范围中的名称一致", Evidence: []Evidence{image, foreign}},
			{Kind: "pending", Field: "topology_asset_location", Subject: "核心交换机",
				Text: "所属区域无法辨认", Evidence: []Evidence{image, text}},
			{Kind: "pending", Field: "topology_asset_count", Subject: "核心交换机",
				Text: "正文未明确数量", Evidence: []Evidence{text}},
		}}}
	AppendLocalTopologyEvidence(checks, nil)
	encoded, err := json.Marshal(checks[0])
	if err != nil {
		t.Fatal(err)
	}
	var published struct {
		TopologyComparisons []struct {
			Status, Subject string
			Evidence        []Evidence
		}
		Evidence []Evidence
	}
	if err := json.Unmarshal(encoded, &published); err != nil {
		t.Fatal(err)
	}
	rows := published.TopologyComparisons
	if len(rows) != 2 || rows[0].Status != "matched" || rows[0].Subject != "核心交换机" ||
		len(rows[0].Evidence) != 2 || rows[0].Evidence[0] != image || rows[0].Evidence[1] != text ||
		rows[1].Status != "pending" || len(published.Evidence) != 2 {
		t.Fatalf("发布结果未按设备保留各自的双边或待核引用：%s", encoded)
	}
}
