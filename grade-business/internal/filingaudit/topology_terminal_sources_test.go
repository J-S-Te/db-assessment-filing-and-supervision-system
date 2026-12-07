package filingaudit

import (
	"slices"
	"strings"
	"testing"
)

const combinedR02SourceGap = "定级报告正文及拓扑图未在本轮来源中，物理环境、网络结构、边界、安全措施和设备部署无法对照。"

// TestPublishedTopologySourceNotice 用途 验证当前图像观察只关闭混合摘要中的图像缺项。
// 参数 t 为终态资产范围和实际图像引用的测试上下文。
// 返回值 无。
func TestPublishedTopologySourceNotice(t *testing.T) {
	for _, tc := range []struct {
		name      string
		observed  bool
		other     bool
		place     string
		mixed     bool
		wantStale bool
	}{
		{name: "本图已观察", observed: true, place: "定级报告R02-02至R02-07"},
		{name: "证据未绑定的具体图段", observed: true, place: "报告第 20 段", wantStale: true},
		{name: "只有定位", wantStale: true},
		{name: "另一原件没有图像回执", observed: true, other: true, wantStale: true},
		{name: "同句另有具体位置疑点", observed: true, mixed: true, wantStale: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			file, _ := topologyStaleReviewFixture()
			image := file.checks[0].Evidence[0]
			if !tc.observed {
				image.Kind = "image_location"
			}
			text := combinedR02SourceGap
			if tc.mixed {
				text += "另外，核心交换机的部署区与正文不一致，需核实。"
			}
			docs := []Document{file.doc}
			if tc.other {
				other := file.doc
				other.AttachmentID = "different-report"
				docs = append(docs, other)
			}
			checks := []Result{{RuleID: "assets", Status: "manual", TopologyStatus: topologyObserved,
				Message: text, Evidence: []Evidence{image}, findings: []reviewFinding{
					{Kind: "pending", Field: "report_network_structure", Place: tc.place, Text: text},
					{Kind: "pending", Code: "R02", Field: topologyAssetCountField,
						Text: uncertainTopologyAssets, Evidence: []Evidence{image}},
				}}}
			AppendLocalTopologyEvidence(checks, docs)
			ReconcileTerminalAuditSummary(checks, nil, docs)
			issues := AuditIssues(checks, nil)
			AttachWordEvidenceAnchors(docs, checks, nil, issues)

			stale := strings.Contains(checks[0].Message, "拓扑图未在本轮来源中") ||
				slices.ContainsFunc(issues, func(issue Issue) bool {
					return strings.Contains(issue.Message, "拓扑图未在本轮来源中")
				})
			if stale != tc.wantStale {
				t.Fatalf("图像来源说明必须与本批回执一致，旧提示出现=%v：%+v", stale, issues)
			}
			if tc.wantStale {
				return
			}
			var body, count int
			for _, issue := range issues {
				switch issue.Field {
				case "report_network_structure":
					if !strings.Contains(issue.Message, "正文") || !strings.Contains(issue.Message, "设备部署") {
						t.Fatalf("正文职责应独立保留：%+v", issue)
					}
					body++
				case topologyAssetCountField:
					if len(issue.Evidence) != 1 || issue.Evidence[0].WordAnchor.Paragraph != 11 {
						t.Fatalf("数量仍待核且须保留原图定位：%+v", issue)
					}
					count++
				}
			}
			if body != 1 || count != 1 || len(issues) != 2 {
				t.Fatalf("只保留独立正文与数量事项：%+v", issues)
			}
		})
	}
}
