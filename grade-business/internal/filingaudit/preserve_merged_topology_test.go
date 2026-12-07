package filingaudit

import (
	"slices"
	"strings"
	"testing"
)

// TestPreserveMergedTopologyKeepsCheckedComparison 验证已核对图文对照、原图位置和本地待核同时保留。
func TestPreserveMergedTopologyKeepsCheckedComparison(t *testing.T) {
	const location = "第 11 段 · 内嵌图像 topology.png"
	doc := Document{AttachmentID: "report", FileName: "report.docx", Kind: report}
	image := doc.evidenceAt(location, "核心交换机位于核心区")
	image.Kind = "image"
	position := doc.evidenceAt(location, "R02 网络拓扑图（内嵌图像）")
	position.Kind = "image_location"
	text := doc.evidenceAt("第 12 段", "核心区部署核心交换机")
	checked := reviewFinding{Kind: "checked", Code: "R02", Field: topologyAssetIdentityField,
		Subject: "核心交换机", Text: "拓扑图和正文均标有核心交换机。", Evidence: []Evidence{image, text}}
	model := Result{RuleID: "assets", Status: "pass", Message: "整体符合要求。",
		Evidence: []Evidence{image, position, text}, findings: []reviewFinding{checked}}
	merged := Result{RuleID: "assets", Status: "manual", Message: "本地待核。",
		findings: []reviewFinding{{Kind: "pending", Text: "本地待核。"}}}
	preserveMergedTopology(&merged, model)
	if merged.Status != "manual" {
		t.Fatalf("已核对图文不应把本地待核改成 %s", merged.Status)
	}
	for _, ref := range []Evidence{image, position, text} {
		if !slices.Contains(merged.Evidence, ref) {
			t.Fatalf("缺少原图或正文证据：%+v", merged.Evidence)
		}
	}
	if !strings.Contains(merged.Message, "【已核对】拓扑图和正文均标有核心交换机。") {
		t.Fatalf("缺少已核对事项：%q", merged.Message)
	}
	if !slices.ContainsFunc(merged.findings, func(finding reviewFinding) bool {
		return finding.Kind == "checked" && finding.Subject == "核心交换机"
	}) || !slices.ContainsFunc(merged.findings, func(finding reviewFinding) bool {
		return finding.Text == "本地待核。"
	}) {
		t.Fatalf("本地待核和模型已核对事项应同时保留：%+v", merged.findings)
	}
	beforeEvidence, beforeMessage := len(merged.Evidence), merged.Message
	preserveMergedTopology(&merged, model)
	if len(merged.Evidence) != beforeEvidence || merged.Message != beforeMessage {
		t.Fatal("重复保留不应追加重复证据或说明")
	}
}

// TestPreserveMergedTopologyKeepsSpecificPendingReview 验证拓扑名称或数量的具体待核事项保留。
func TestPreserveMergedTopologyKeepsSpecificPendingReview(t *testing.T) {
	const location = "第 11 段 · 内嵌图像 topology.png"
	doc := Document{AttachmentID: "report", FileName: "report.docx", Kind: report}
	image := doc.evidenceAt(location, "图中接入交换机台数无法辨认")
	image.Kind = "image"
	text := doc.evidenceAt("第 12 段", "接入交换机数量待核")
	pending := reviewFinding{Kind: "pending", Code: "R02", Field: topologyAssetCountField,
		Subject: "接入交换机", Text: "接入交换机台数无法辨认。", Evidence: []Evidence{image, text}}
	model := Result{RuleID: "assets", Status: "manual", Message: "还有接入交换机数量待核。",
		findings: []reviewFinding{pending}}
	merged := Result{RuleID: "assets", Status: "manual", Message: "本地说明。"}
	preserveMergedTopology(&merged, model)
	if !strings.Contains(merged.Message, "【待核实】接入交换机台数无法辨认。") {
		t.Fatalf("缺少具体待核事项：%q", merged.Message)
	}
	if !slices.Contains(merged.Evidence, image) || !slices.Contains(merged.Evidence, text) {
		t.Fatalf("缺少待核事项的原图或原文：%+v", merged.Evidence)
	}
	if merged.Status != "manual" {
		t.Fatalf("待核事项不应改变状态：%s", merged.Status)
	}
}

// TestPreserveMergedTopologyIgnoresUnrelatedFinding 验证非拓扑事项不进入资产结论。
func TestPreserveMergedTopologyIgnoresUnrelatedFinding(t *testing.T) {
	unrelated := reviewFinding{Kind: "checked", Field: "unit_information", Text: "单位名称已核对。"}
	model := Result{RuleID: "assets", Message: "", findings: []reviewFinding{unrelated}}
	merged := Result{RuleID: "assets", Message: "本地说明。"}
	preserveMergedTopology(&merged, model)
	if merged.Message != "本地说明。" || len(merged.Evidence) != 0 || len(merged.findings) != 0 {
		t.Fatalf("非拓扑事项不应进入资产结论：%+v", merged)
	}
}
