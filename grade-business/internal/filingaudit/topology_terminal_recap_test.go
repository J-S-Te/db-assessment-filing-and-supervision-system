package filingaudit

import (
	"slices"
	"strings"
	"testing"
)

// TestTerminalTopologyQuantityUsesOneLocatedIssue 用途 验证数量摘要收回同一报告原文的字段主卡。
// 参数 t 为合成原文和规则发布测试上下文。
// 返回值 无。
func TestTerminalTopologyQuantityUsesOneLocatedIssue(t *testing.T) {
	doc := auditFixture(report, "定级报告.docx", "网络拓扑显示在服务器区部署服务器和交换机。", "网络拓扑图")
	doc.Lines[0].Location, doc.Lines[1].Location = "第 1 段", "第 2 段"
	doc.Lines[1].TopologyImages = []string{"image1.png"}
	raw := doc.evidenceAt(doc.Lines[0].Location, doc.Lines[0].Text)
	mismatch := doc
	mismatch.AttachmentID = "different-attachment"
	const summary = "定级报告第1段仅列设备类别，未载明各类设备数量，设备数量待核实。"
	const different = "定级报告第1段只列设备类别，未载明各类设备数量，需核实实际数量。"
	result := Result{RuleID: "assets", Status: "manual", Evidence: []Evidence{raw},
		Message: summary + "\n" + summary + "另需核实网络边界。",
		findings: []reviewFinding{
			{Field: topologyAssetCountField, Kind: "pending", Text: "请按图文核对报告所列设备的实际台数。",
				Evidence: []Evidence{raw}},
			{Field: "report_equipment_deployment", Kind: "pending", Text: different,
				Evidence: []Evidence{mismatch.evidenceAt(raw.Location, raw.Quote)}},
		}}
	issues := PublishTerminalAuditIssues([]Result{result}, nil, []Document{doc})
	if len(issues) != 3 || slices.ContainsFunc(issues, func(item Issue) bool { return item.Message == summary }) ||
		!slices.ContainsFunc(issues, func(item Issue) bool { return strings.Contains(item.Message, "另需核实网络边界") }) ||
		!slices.ContainsFunc(issues, func(item Issue) bool { return item.Message == different }) {
		t.Fatalf("同一字段重复摘要应归并；异附件及独立事项应保留：%+v", issues)
	}
	if !slices.ContainsFunc(issues[0].ReviewLocations, func(ref IssueReviewLocation) bool {
		return ref.AttachmentID == doc.AttachmentID && ref.Quote == "" &&
			ref.Location == doc.Lines[1].Location+" · 内嵌图像 image1.png"
	}) {
		t.Fatalf("主卡须提供原图入口，仍仅将正文作为实证：%+v", issues[0])
	}
}
