package filingaudit

import (
	"slices"
	"strings"
	"testing"
)

// TestMergeLocalAssetFindingKeepsVerifiedTopology 用途 验证本地资产缺陷和模型图像观察同时保存。
// 参数 t 为资产规则合并测试的上下文。
// 返回值 无。
func TestMergeLocalAssetFindingKeepsVerifiedTopology(t *testing.T) {
	const location = "第 11 段 · 内嵌图像 topology.png"
	doc := Document{AttachmentID: "report", FileName: "report.docx", Kind: report}
	image := doc.evidenceAt(location, "核心交换机位于核心区")
	image.Kind = "image"
	position := doc.evidenceAt(location, "R02 网络拓扑图（内嵌图像）")
	position.Kind = "image_location"
	local := doc.evidenceAt("第 8 段", "设备型号：待补充")
	text := doc.evidenceAt("第 12 段", "核心区部署核心交换机")
	other := Document{AttachmentID: "other", FileName: "other.docx", Kind: report}.
		evidenceAt("第 12 段", "核心区还有接入交换机")
	const compared = "【已核对】R02 拓扑图及正文均把核心交换机列在核心区。"
	modelChecks := []Result{{RuleID: "assets", Status: "pass", TopologyStatus: topologyObserved,
		Message: "整体符合要求。\n" + compared, Evidence: []Evidence{image, position, text, other}}}
	localChecks := []Result{{RuleID: "assets", Status: "fail", Message: "报告设备型号未填写",
		Evidence: []Evidence{local, position}}}

	merged := MergeLocalChecks(modelChecks, localChecks)[0]
	if merged.Status != "fail" || merged.TopologyStatus != topologyObserved ||
		!slices.Equal(merged.Evidence, []Evidence{local, position, image, text}) {
		t.Fatalf("应同时保留本地缺陷和已经验证的图像依据：%+v", merged)
	}
	if !strings.Contains(merged.Message, compared) || strings.Contains(merged.Message, "整体符合要求") {
		t.Fatalf("应保留图文对子项的核对说明：%q", merged.Message)
	}
	if slices.ContainsFunc(AuditIssues([]Result{merged}, nil), func(issue Issue) bool {
		return strings.Contains(issue.Message, "核心交换机")
	}) {
		t.Fatal("已核对的拓扑说明不能产生补正事项")
	}
	if !hasVisualEvidence(doc, location, "assets", []Result{merged}) {
		t.Fatal("已核验的同一图像不得在最终结果中变成覆盖缺口")
	}
	if len(localChecks[0].Evidence) != 2 {
		t.Fatal("合并不得改写输入证据")
	}
}
