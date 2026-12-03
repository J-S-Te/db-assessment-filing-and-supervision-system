package filingaudit

import (
	"slices"
	"strings"
	"testing"
)

// TestMergeLocalAssetFindingKeepsVerifiedTopology 用途 验证模型图文结论已核验时跳过本地结论。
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
	if merged.Status != "pass" || merged.TopologyStatus != topologyObserved ||
		!slices.Equal(merged.Evidence, modelChecks[0].Evidence) {
		t.Fatalf("图文证据已验证时应保留模型结论：%+v", merged)
	}
	if merged.Message != modelChecks[0].Message {
		t.Fatalf("应保留模型对子项的核对说明：%q", merged.Message)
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

// TestLocalFallbackPreservesUnconfirmedModelSubitem 用途 验证本地缺陷不会提升不同的模型待核事项。
// 参数 t 为同时有原件引文和未完成终审的测试上下文。
// 返回值 无。
func TestLocalFallbackPreservesUnconfirmedModelSubitem(t *testing.T) {
	prior := Evidence{AttachmentID: "report", Location: "第 2 段", Quote: "投入运行日期为 2026 年 8 月"}
	model := Result{RuleID: "classification_date", Status: "manual", Message: "【已核对】报告记载了投运月份。\n" + incompleteSummaryMessage,
		Evidence: []Evidence{prior}, findings: []reviewFinding{{Kind: "defect", Field: "commission_date",
			Text: "投运时间待跨材料核验", Evidence: []Evidence{prior}}}}
	local := Result{RuleID: model.RuleID, Status: "fail", Message: "填表日期早于定级日期",
		Evidence: []Evidence{{AttachmentID: "form", Location: "第 3 段", Quote: "填表日期为 2026 年 1 月"}}}
	merged := MergeLocalChecks([]Result{model}, []Result{local})
	issues := AuditIssues(merged, nil)
	if !slices.ContainsFunc(issues, func(issue Issue) bool {
		return issue.Field == "commission_date" && issue.Status == "pending" && slices.Contains(issue.Evidence, prior)
	}) {
		t.Fatalf("本地确认另一处日期差异时，投运日期仍须保留为待核：%+v", merged)
	}
	if !slices.ContainsFunc(issues, func(issue Issue) bool {
		return issue.Status == "confirmed" && slices.Equal(issue.Evidence, local.Evidence)
	}) {
		t.Fatalf("本地缺陷只应引用本地判定所依据的位置：%+v", issues)
	}
	local.Status, local.Evidence = "pass", nil
	if got := MergeLocalChecks([]Result{model}, []Result{local})[0]; got.Status != "manual" {
		t.Fatalf("前序引文不能让无证据的本地通过生效：%+v", got)
	}
}
