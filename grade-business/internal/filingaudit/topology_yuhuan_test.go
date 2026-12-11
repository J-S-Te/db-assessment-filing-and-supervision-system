package filingaudit

import (
	"slices"
	"strings"
	"testing"
)

// TestTopologyDeviceAliasesAndNumberedServerNames 用途 验证常见网络设备写法归一后可核对名称。
// 参数 t 为每组可定位图文设备名称的测试上下文。
// 返回值 无。别名或服务器编号被误报为差异、数量或位置时失败。
func TestTopologyDeviceAliasesAndNumberedServerNames(t *testing.T) {
	for _, names := range [][2]string{
		{"下一代防火墙", "边界防火墙"}, {"运维堡垒机", "堡垒机"},
		{"日志审计", "日志审计系统"}, {"Web应用防护", "WAF"}, {"WAF", "漏洞防护"},
		{"应用服务器-01", "应用服务器"},
	} {
		t.Run(names[0]+"/"+names[1], func(t *testing.T) {
			doc, image := topologyRefocusInput()
			written := "业务区部署" + names[1]
			job := targetVisionJob{doc: doc, image: image, sources: []preparedSource{{
				Prompt: promptSource{ID: "device", Text: written}, Ref: doc.evidenceAt("第 5 段", written),
			}}}
			asset := topologyVisionAsset{DiagramName: names[0], DiagramQuote: "业务区" + names[0],
				ReportName: names[1], Report: aiCitation{SourceID: "device", Quote: written}}
			got := targetTopologyAssets(job, []topologyVisionAsset{asset})
			if len(got) != 1 || got[0].Status != "checked" || len(got[0].Evidence) != 2 {
				t.Fatalf("同类设备应有双边名称回执：%+v", got)
			}
			results := mergeTargetVisionReceipts(nil, &Coverage{}, got)
			AppendLocalTopologyEvidence(results, []Document{doc})
			if len(results[0].TopologyComparisons) != 1 || results[0].TopologyComparisons[0].Status != "matched" {
				t.Fatalf("最终发布应保留实际图文名称的匹配结论：%+v", results)
			}
			asset.ReportName, asset.Report = "", aiCitation{}
			got = targetTopologyAssets(job, []topologyVisionAsset{asset})
			if len(got) != 1 || got[0].Status != "checked" || got[0].Evidence[1].Quote != names[1] {
				t.Fatalf("缺少模型正文引用时应本地定位唯一的同义名原文：%+v", got)
			}
		})
	}
}

// TestTopologyUnmatchedAssetsShareOneDiagramReview 用途 验证同图未匹配标签只生成一次人工核对。
// 参数 t 为两个未匹配设备和一个有证据数量差异的测试上下文。
// 返回值 无。同图产生多条未匹配问题或独立数量差异丢失时失败。
func TestTopologyUnmatchedAssetsShareOneDiagramReview(t *testing.T) {
	doc, image := topologyRefocusInput()
	const written = "正文业务区数据库服务器2台"
	job := targetVisionJob{doc: doc, image: image, sources: []preparedSource{{
		Prompt: promptSource{ID: "database", Text: written}, Ref: doc.evidenceAt("第 5 段", written),
	}}}
	got := targetTopologyAssets(job, []topologyVisionAsset{
		{DiagramName: "接入交换机", DiagramQuote: "接入交换机"},
		{DiagramName: "应用服务器-01", DiagramQuote: "应用服务器-01"},
		{DiagramName: "数据库服务器", DiagramQuote: "业务区数据库服务器3台", ReportName: "数据库服务器",
			Report: aiCitation{SourceID: "database", Quote: written}},
	})
	issues := AuditIssues(mergeTargetVisionReceipts(nil, &Coverage{}, got), nil)
	if len(issues) != 2 || !slices.ContainsFunc(issues, func(issue Issue) bool {
		return issue.Status == "pending" && strings.Contains(issue.Message, "接入交换机") &&
			strings.Contains(issue.Message, "应用服务器-01") && issue.Evidence[0].Location == image.Location
	}) || !slices.ContainsFunc(issues, func(issue Issue) bool {
		return issue.Status == "confirmed" && issue.Field == topologyAssetCountField && issue.Subject == "数据库服务器"
	}) {
		t.Fatalf("应生成一次同图复核并保留已确认的数量差异：%+v", issues)
	}
}

// TestTopologyOCRNoiseRequiresCurrentApprovedVisual 用途 验证仅在同图当前批准观察有效时筛除短英文乱码。
// 参数 t 为当前、失效及无批准图像观察的测试上下文。
