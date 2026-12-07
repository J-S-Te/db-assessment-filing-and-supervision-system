package filingaudit

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

// TestFullTopologyReportRecoversLimitedQuantityEvidence 用途 核对六条送审上限以后的真实图文数量。
// 参数 t 为同报告、同图、异区域和不同统计口径的合成测试上下文。
// 返回值 无。
func TestFullTopologyReportRecoversLimitedQuantityEvidence(t *testing.T) {
	const late = "第 25 段"
	for _, item := range []struct {
		name, diagram, written, extra, want string
	}{
		{"同分区等值", "业务区防火墙 2 台。", "业务区部署两台防火墙。", "", "checked"},
		{"同分区确证差异", "业务区防火墙 2 台。", "业务区部署三台防火墙。", "", "defect"},
		{"另一分区数量不配对", "业务区防火墙 2 台。", "管理区部署三台防火墙。", "", "pending"},
		{"单位不明不换算", "业务区防火墙 ×2。", "业务区部署两台防火墙。", "", "pending"},
		{"分区内两处数量不同", "业务区防火墙 2 台。", "业务区部署两台防火墙。", "业务区部署三台防火墙。", "pending"},
		{"另一分区不影响确证", "业务区防火墙 2 台。", "业务区部署两台防火墙。", "管理区部署三台防火墙。", "checked"},
		{"同段两分区可区分", "业务区防火墙 2 台。", "管理区部署三台防火墙。业务区部署两台防火墙。", "", "checked"},
		{"长段尾仍可定位", "业务区防火墙 2 台。", strings.Repeat("部署说明。", 80) + "业务区部署两台防火墙。", "", "checked"},
		{"同段冲突不能略过", "业务区防火墙 2 台。", "业务区部署两台防火墙。", "业务区部署三台防火墙。管理区防火墙两台。", "pending"},

		{"图框仅是逻辑节点", "业务区图中列出防火墙和核心交换机。", "业务区部署两台防火墙。", "", "pending"},
	} {
		t.Run(item.name, func(t *testing.T) {
			doc, image := topologyRefocusInput()
			doc.Images = []Image{image}
			doc.Lines = []Line{{Location: "第 12 段", Text: "网络拓扑描述"}}
			for i := range 8 {
				doc.Lines = append(doc.Lines, Line{Location: fmt.Sprintf("第 %d 段", 13+i),
					Text: fmt.Sprintf("业务区部署核心交换机 %d 台。", i+1)})
			}
			doc.Lines = append(doc.Lines, Line{Location: late, Text: item.written})
			if item.extra != "" {
				doc.Lines = append(doc.Lines, Line{Location: "第 26 段", Text: item.extra})
			}
			early := topologyAssetTextSources(doc, 0)
			if len(early) != 6 || slices.ContainsFunc(early, func(source preparedSource) bool {
				return source.Ref.Location == late
			}) {
				t.Fatalf("本例必须复现有六条摘录且具体证据在其后的情况：%+v", early)
			}
			ref := imageObservationSource(doc, image, 0, visualObservation{Status: topologyObserved, Value: item.diagram}).Ref
			findings := []reviewFinding{
				{Kind: "pending", Code: "R02", Field: topologyAssetCountField, Subject: "防火墙",
					Text: "防火墙的图文设备数量待核。", Evidence: []Evidence{ref}},
				{Kind: "pending", Code: "R02", Field: topologyAssetIdentityField, Subject: "防火墙",
					Text: "防火墙实际设备名称待核。", Evidence: []Evidence{ref}},
			}
			checks := []Result{{RuleID: "assets", Status: "manual", TopologyStatus: topologyObserved,
				Evidence: []Evidence{ref}, findings: findings}}
			AppendLocalTopologyEvidence(checks, []Document{doc})
			got := checks[0].findings
			if len(got) != 2 || got[0].Kind != item.want || got[1].Kind != "pending" ||
				got[1].Field != topologyAssetIdentityField {
				t.Fatalf("数量以当前原图同分区及正文为准，独立名称待核保留：%+v", got)
			}
			if item.want != "pending" && (len(got[0].Evidence) != 2 || got[0].Evidence[1].Location != late) {
				t.Fatalf("必须保留第七条以后实际图文数量原文：%+v", got[0].Evidence)
			}
		})
	}
}

// TestTopologyAssetCountWithOnlyOneKnownZoneStaysPending 用途 防止一个设备分区取代另一侧范围。
// 参数 t 为图上含业务区、正文缺设备分区的合成回包测试上下文。
// 返回值 无。
func TestTopologyAssetCountWithOnlyOneKnownZoneStaysPending(t *testing.T) {
	for _, check := range topologyAssetCountReplies(t, "防火墙", "业务区防火墙 2 台。", "正文防火墙 3 台。", "fail") {
		if len(check.findings) != 1 || check.findings[0].Kind != "pending" {
			t.Fatalf("分区不对称时只可待核：%+v", check)
		}
	}
}

// TestTopologyComparisonPublishesSameReceiptOnce 用途 验证只归并同字段同图文来源的重复发布。
// 参数 t 为跨阶段重复以及数量和名称独立回执的测试上下文。
// 返回值 无。
func TestTopologyComparisonPublishesSameReceiptOnce(t *testing.T) {
	doc, image := topologyRefocusInput()
	visual := imageObservationSource(doc, image, 0,
		visualObservation{Status: topologyObserved, Value: "业务区防火墙 2 台。"}).Ref
	prose := doc.evidenceAt("第 25 段", "业务区部署防火墙 2 台。")
	count := reviewFinding{Kind: "checked", Code: "R02", Field: topologyAssetCountField, Subject: "防火墙",
		Place: "业务区", Text: "图文同一项已核对。", Evidence: []Evidence{visual, prose}}
	reversed := count
	reversed.Evidence = []Evidence{prose, visual}
	name := count
	name.Field = topologyAssetIdentityField
	secondZone := count
	secondZone.Place = "另一区"
	secondZone.Evidence = []Evidence{visual, doc.evidenceAt("第 26 段", "另一区部署防火墙 2 台。")}
	result := Result{RuleID: "assets", findings: []reviewFinding{count, reversed, name, secondZone}}
	publishTopologyComparisons(&result)
	if len(result.TopologyComparisons) != 3 {
		t.Fatalf("同一数量回执只显示一次，名称和不同分区的出处保留：%+v", result.TopologyComparisons)
	}
}

// TestTopologyAssetNameNeedsOneCurrentDiagram 用途 防止同报告不同拓扑中的重用编号串成名称冲突。
// 参数 t 为同名资产编号出现在两处图中的合成证据上下文。
// 返回值 无。
func TestTopologyAssetNameNeedsOneCurrentDiagram(t *testing.T) {
	doc, image := topologyRefocusInput()
	left := imageObservationSource(doc, image, 0,
		visualObservation{Status: topologyObserved, Value: "SW-01 核心交换机"}).Ref
	image.Location = "第 17 段"
	right := imageObservationSource(doc, image, 1,
		visualObservation{Status: topologyObserved, Value: "SW-01 汇聚交换机"}).Ref
	written := doc.evidenceAt("第 25 段", "SW-01 汇聚交换机")
	item := reviewFinding{Kind: "defect", Code: "R02", Field: topologyAssetIdentityField, Subject: "SW-01",
		DiagramAssetName: "核心交换机", DescriptionAssetName: "汇聚交换机",
		Text: "两个材料出处的交换机名称不一致。", Evidence: []Evidence{left, right, written}}
	result := guardTopologyAssetResult(Result{RuleID: "assets", Status: "fail", Message: item.Text,
		Evidence: item.Evidence, findings: []reviewFinding{item}})
	if len(result.findings) != 1 || result.findings[0].Kind != "pending" || result.Status == "fail" {
		t.Fatalf("编号出现在不同拓扑原图中时不能任选一图确认名称缺陷：%+v", result)
	}
}
