package filingaudit

import (
	"slices"
	"testing"
)

// TestTopologyInventoryCountRestatesSameEvidenceGap 用途 合并同一实际分区清单的两种通用数量缺证陈述。
// 参数 t 为同图、不同区和不同设备范围的测试上下文。
// 返回值 无。
func TestTopologyInventoryCountRestatesSameEvidenceGap(t *testing.T) {
	const location = "第 11 段 · 内嵌图像 diagram.png"
	doc := Document{Kind: report, AttachmentID: "report-1", FileName: "报告.docx"}
	ref := doc.evidenceAt(location, "内部网络区包含业务服务器集群、业务代理、核心交换机")
	ref.Kind, ref.VisualRegionID = "image", "crop-1"
	first := reviewFinding{Field: topologyAssetCountField, Kind: "pending", Subject: "合成业务系统", Place: "报告第11段拓扑图",
		Text: "定级报告第11段拓扑图中的业务服务器集群等节点数量不可辨，需人工确认实际资产数量。", Evidence: []Evidence{ref}}
	second := reviewFinding{Field: topologyAssetCountField, Kind: "pending", Subject: "业务服务器集群及内部网络区服务组件",
		Place: "第 11 段拓扑图", Text: "图中仅标出资产组名称与组件名，未见可逐一辨认的数量，须人工复核实际台数",
		Evidence: []Evidence{ref}}
	for _, scenario := range []struct {
		name  string
		other reviewFinding
		want  int
	}{
		{"同分区的通用缺证", second, 1},
		{"另一裁切范围", withCountRegion(second, "crop-2"), 2},
		{"具体设备另有数量疑点", withSpecificCountSubject(second), 2},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			check := Result{RuleID: "assets", Status: "manual", Message: first.Text + "\n" + scenario.other.Text,
				findings: []reviewFinding{first, scenario.other}}
			publishTopologyCountFindings(&check, []Document{doc})
			if len(check.findings) != scenario.want || slices.ContainsFunc(check.findings, func(f reviewFinding) bool {
				return f.Kind != "pending" || len(f.Evidence) != 1
			}) {
				t.Fatalf("同图重复只留一条，独立范围或不同裁切不能合并：%+v", check.findings)
			}
		})
	}
}

// withCountRegion 用途 构造另一实际图像裁切的数量待核样例。
// 参数 finding、region 为原发现和不同的裁切版本标识。
// 返回值 不改变原证据的独立裁切发现。
func withCountRegion(finding reviewFinding, region string) reviewFinding {
	finding.Evidence = slices.Clone(finding.Evidence)
	finding.Evidence[0].VisualRegionID = region
	return finding
}

// withSpecificCountSubject 用途 构造专指一个设备的独立数量问题。
// 参数 finding 为原图级待核样例。
// 返回值 明确设备和证据范围的待核发现。
func withSpecificCountSubject(finding reviewFinding) reviewFinding {
	finding.Subject, finding.Text = "核心交换机", "图中核心交换机未标注台数，正文实配数待核。"
	return finding
}

// TestTopologyCountUsesNamesInSameObservedZone 用途 核验图上有总节点标记时，同区同设备的实际数量问题只发布一次。
// 参数 t 为同裁切、不同名称和不同分区的回归测试上下文。
// 返回值 无。
func TestTopologyCountUsesNamesInSameObservedZone(t *testing.T) {
	doc := terminalOrdinalFixture(report, "报告.docx", "拓扑图原件")
	doc.Lines[0].TopologyImages = []string{"diagram.png"}
	ref := doc.evidenceAt("第 1 段 · 内嵌图像 diagram.png",
		"8节点(集群待核)。外(不定级):外部数据系统；内(定级):业务服务器集群、测试缓存集群、核心交换机。")
	ref.Kind, ref.VisualRegionID = "image", "current-crop"
	first := reviewFinding{Kind: "pending", Field: topologyAssetCountField, Subject: "业务系统",
		Text:     "内嵌拓扑图标注“8节点(集群待核)”，业务服务器集群、测试缓存集群等节点数量无法确认，需人工复核实际节点数量。",
		Evidence: []Evidence{ref}}
	another := first
	another.Subject = "业务服务器集群、测试缓存集群等"
	another.Text = "图中标注“8节点(集群待核)”，业务服务器集群、测试缓存集群等实际节点数量无法确认，需人工复核图中资产名称与数量。"
	for _, input := range []struct {
		other string
		want  int
	}{{another.Text, 1}, {"图中业务服务器集群、外部数据系统等实际节点数量无法确认，需人工复核实际数量。", 2}} {
		candidate := another
		candidate.Text = input.other
		check := Result{RuleID: "assets", Status: "manual", findings: []reviewFinding{first, candidate},
			Message: "【待核实】1、第1段内嵌拓扑图标注“8节点(集群待核)”，业务服务器集群、测试缓存集群等实际节点数量无法确认，需人工复核图中资产名称与数量。"}
		publishTopologyCountFindings(&check, []Document{doc})
		if len(check.findings) != input.want || input.want == 1 &&
			(slices.ContainsFunc(check.findings, func(f reviewFinding) bool { return f.Kind != "pending" }) ||
				len(protectionMessageLines(check.Message)) != 1) {
			t.Errorf("原图标记的总数不可当作实配数，同分区同名范围才合并：%+v", check)
		}
	}
}
