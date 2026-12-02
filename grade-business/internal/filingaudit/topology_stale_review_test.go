package filingaudit

import (
	"slices"
	"strings"
	"testing"
)

const staleNoTopology = `2、第10段仅有“网络拓扑图如下所示”，本轮无可用拓扑图像，待人工核对网络分区、设备位置和数量、边界及定级范围。`
const staleTopologyAdvice = "提供可读拓扑图后逐项核对设备与边界。"
const uncertainTopologyAssets = "第11段拓扑图可见外部区、防火墙边界和内区设备，但集群及终端台数标注不清，待人工核对设备数量与分区对应关系。"

// TestTopologyReviewDropsOnlySupersededWaitMessages 验证同一原图有真实观察时移除已经过时的通用待核与重传说明。
// 参数 t 为模拟终审、原图出处和结构化事项的测试上下文。
// 返回值 无。
func TestTopologyReviewDropsOnlySupersededWaitMessages(t *testing.T) {
	file, result := topologyStaleReviewFixture()
	checks := []Result{result}
	preserveTopologyReviews(checks, []reviewedDocument{file})
	AppendLocalTopologyEvidence(checks, []Document{file.doc})
	got := checks[0]
	if strings.Contains(got.Message, "本轮无可用拓扑图像") || strings.Contains(got.Message, staleTopologyAdvice) {
		t.Fatalf("同原件实际已核图，过时的默认提示应撤销：%s", got.Message)
	}
	for _, wanted := range []string{"【已核对】R02", uncertainTopologyAssets, "第13段的补充图缺失", "图文不一致"} {
		if !strings.Contains(got.Message, wanted) {
			t.Fatalf("核对结果或独立问题丢失 %q：%s", wanted, got.Message)
		}
	}
	if got.TopologyStatus != topologyObserved || got.Status != "fail" ||
		!hasVisualEvidence(file.doc, file.doc.Images[0].Location, "assets", checks) ||
		len(got.findings) != 2 || got.findings[0].Text != uncertainTopologyAssets || got.findings[1].Kind != "defect" {
		t.Fatalf("清理通用待核时应保留证据、状态和独立事项：%+v", got)
	}
}

// TestTopologyReviewKeepsWaitWhenAnyImageUnverified 验证只观察部分报告、错误范围或缺图时继续显示待核。
// 参数 t 为多范围、已定位图像和报告覆盖缺口的测试上下文。
// 返回值 无。
func TestTopologyReviewKeepsWaitWhenAnyImageUnverified(t *testing.T) {
	for _, scenario := range []string{
		"另一报告未观察", "不同范围的观察", "同报告第二处未观察", "同报告另有缺图", "只有原图位置", "只有其他类型图像",
	} {
		t.Run(scenario, func(t *testing.T) {
			file, result := topologyStaleReviewFixture()
			files := []reviewedDocument{file}
			switch scenario {
			case "另一报告未观察":
				files = append(files, reviewedDocument{doc: Document{Kind: report, AttachmentID: "second", FileName: "另一份报告.docx"}})
			case "不同范围的观察":
				file.checks[0].Evidence[0].ScopeID = "other-scope"
			case "同报告第二处未观察":
				files[0].doc.LocalTopologyText = append(file.doc.LocalTopologyText,
					TopologyText{Location: "第 15 段 · 旧版内嵌图像", Text: "另一个设备节点"})
			case "同报告另有缺图":
				files[0].doc.VisualGaps = []CoverageGap{{Location: "第 15 段", Reason: "无法确认图题对应的正文内嵌拓扑图"}}
			case "只有原图位置":
				file.checks[0].Evidence[0].Kind = "image_location"
			case "只有其他类型图像":
				files[0].doc.Images = []Image{{Approved: true, RuleID: "filing_certificate", Location: file.doc.Images[0].Location}}
				files[0].doc.Lines = nil
				files[0].doc.LocalTopologyText = nil
			}
			checks := []Result{result}
			preserveTopologyReviews(checks, files)
			docs := make([]Document, 0, len(files))
			for _, evaluated := range files {
				docs = append(docs, evaluated.doc)
			}
			AppendLocalTopologyEvidence(checks, docs)
			if !strings.Contains(checks[0].Message, staleNoTopology) || len(checks[0].findings) != 3 ||
				!slices.ContainsFunc(checks[0].findings, func(f reviewFinding) bool { return f.Field == "topology_availability" }) {
				t.Fatalf("缺少本批完整图像依据时保留现有事项：%+v", checks[0])
			}
		})
	}
}

// topologyStaleReviewFixture 构造带真实图像观察以及前序通用等待说明的合成资产结果。
// 参数 无。
// 返回值 本地已关联图像的报告和终审合并前的资产结果。
func topologyStaleReviewFixture() (reviewedDocument, Result) {
	const location = "第 11 段 · 内嵌图像 image1.png"
	doc := Document{Kind: report, AttachmentID: "synthetic", FileName: "报告.docx", ScopeID: report,
		Lines:             []Line{{Location: "第 11 段", TopologyImages: []string{"image1.png"}}},
		Images:            []Image{{Approved: true, Topology: true, RuleID: "assets", Location: location}},
		LocalTopologyText: []TopologyText{{Location: location, Text: "设备标注"}}}
	image := doc.evidenceAt(location, "核心交换机连接业务区")
	image.Kind = "image"
	checked := Result{RuleID: "assets", Status: "pass", TopologyStatus: topologyObserved, Evidence: []Evidence{image}}
	result := Result{RuleID: "assets", Status: "fail", Message: strings.Join([]string{
		"【已核对】R02 第11段拓扑图与第8段正文均标明核心交换机位于业务区。",
		staleNoTopology, staleTopologyAdvice, uncertainTopologyAssets, "第13段的补充图缺失。", "报告备用设备图文不一致。",
	}, "\n"), findings: []reviewFinding{
		{Kind: "pending", Code: "R02", Field: "topology_availability", Text: staleNoTopology,
			Evidence: []Evidence{doc.evidenceAt("第 10 段", "网络拓扑图如下所示")}},
		{Kind: "pending", Code: "R02", Field: "topology_asset_count", Text: uncertainTopologyAssets},
		{Kind: "defect", Code: "R02", Field: "topology_asset_mismatch", Text: "报告备用设备图文不一致。"},
	}}
	return reviewedDocument{doc: doc, checks: []Result{checked}}, result
}
