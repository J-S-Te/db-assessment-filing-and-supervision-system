package filingaudit

import (
	"encoding/json"
	"strings"
	"testing"
)

// TestCoverageSeparatesTableAndCrossMaterialDates 用途 验证落款日期不能替代跨材料实填日期。
// 参数 t 为当前测试上下文。
// 返回值 无，表内和跨材料核验失去各自状态或位置时失败。
func TestCoverageSeparatesTableAndCrossMaterialDates(t *testing.T) {
	docs := []Document{
		{AttachmentID: "form", FileName: "备案表.docx", Kind: form, Lines: []Line{
			{Location: "第 1 段", Text: "定级对象名称：城市档案系统"},
			{Location: "第 2 段", Text: "表三 定级对象情况"},
			{Location: "第 3 段", Text: "定级时间：2026年10月22日", Structure: &wordLocation{Table: 3, Row: 4, Column: 2}},
			{Location: "第 4 段", Text: "填表日期：2026年10月22日", Structure: &wordLocation{Table: 3, Row: 9, Column: 2}},
			{Location: "第 5 段", Text: "投入运行日期：2026年8月12日"},
		}},
		{AttachmentID: "report", FileName: "定级报告.docx", Kind: report, Lines: []Line{
			{Location: "第 1 段", Text: "定级对象名称：城市档案系统"},
			{Location: "第 2 段", Text: "报告落款：2026年10月23日"},
		}},
	}
	coverage := AuditCoverage(docs, BatchResult{}, nil, true)
	AttachWordEvidenceAnchors(docs, nil, coverage, nil)
	raw, err := json.Marshal(coverage)
	if err != nil {
		t.Fatal(err)
	}
	var view struct {
		Subchecks []struct {
			Key, Status string
			Evidence    []struct {
				AttachmentID string
				Location     string
				WordAnchor   struct{ Paragraph, Table, Row, Column int }
			}
		}
	}
	if err := json.Unmarshal(raw, &view); err != nil {
		t.Fatal(err)
	}
	var legacyCount, tableCount int
	for _, check := range view.Subchecks {
		if strings.HasPrefix(check.Key, filingTableCountPrefix) {
			tableCount++
		} else {
			view.Subchecks[legacyCount] = check
			legacyCount++
		}
	}
	view.Subchecks = view.Subchecks[:legacyCount]
	if tableCount != 6 {
		t.Fatalf("整表范围需要独立的六项回执，实得 %d", tableCount)
	}
	if len(view.Subchecks) != 4 {
		t.Fatalf("表内一项和跨材料两项应独立入账，实得 %d", len(view.Subchecks))
	}
	if view.Subchecks[0].Key != "filing_form_dates" || view.Subchecks[0].Status != "checked" ||
		len(view.Subchecks[0].Evidence) != 2 {
		t.Fatalf("表三两项均已核验：%+v", view.Subchecks[0])
	}
	cell := view.Subchecks[0].Evidence[0].WordAnchor
	if cell.Paragraph != 3 || cell.Table != 3 || cell.Row != 4 || cell.Column != 2 {
		t.Fatalf("表三日期应保留 Word 结构锚点：%+v", cell)
	}
	for i, anchor := range []struct {
		key, location string
		paragraph     int
	}{
		{"form_report_classification_date", "第 3 段", 3},
		{"form_report_commission_date", "第 5 段", 5},
	} {
		check := view.Subchecks[i+1]
		if check.Key != anchor.key || check.Status != "insufficient_evidence" {
			t.Fatalf("报告落款不足以结清跨材料子项：%+v", check)
		}
		if len(check.Evidence) != 1 || check.Evidence[0].AttachmentID != "form" ||
			check.Evidence[0].Location != anchor.location ||
			check.Evidence[0].WordAnchor.Paragraph != anchor.paragraph {
			t.Fatalf("待核日期须保留对应备案表原文和位置：%+v", check)
		}
	}
}

// TestTopologySubcheckReportsUnverifiedScope 用途 验证一个设备已核对仍保留该图的覆盖缺口和安全展示。
// 参数 t 为只返回一个设备的合成图文核验结果。
// 返回值 无。设备子项、范围待核和脱敏原图定位缺一不可。
func TestTopologySubcheckReportsUnverifiedScope(t *testing.T) {
	const phone = "13812345678"
	doc := Document{AttachmentID: "zip", FileName: "材料.zip / " + phone + "/定级报告.docx", Kind: report,
		Lines: []Line{{Location: "第 3 段", TopologyImages: []string{"image1.png"}}}}
	ref := doc.evidenceAt("第 3 段 · 内嵌图像 image1.png", "防火墙 2 台")
	ref.Kind = "image"
	finding := reviewFinding{Field: topologyAssetCountField, Kind: "checked", Subject: "防火墙", Evidence: []Evidence{ref}}
	coverage := AuditCoverage([]Document{doc}, BatchResult{}, []Result{{RuleID: "assets", findings: []reviewFinding{finding}}}, true)
	AttachWordEvidenceAnchors([]Document{doc}, nil, coverage, nil)
	var checked, uncovered bool
	for _, check := range coverage.Subchecks {
		for _, evidence := range check.Evidence {
			if strings.Contains(evidence.FileName, phone) {
				t.Fatalf("新增覆盖台账不应显示完整个人号码：%+v", check)
			}
		}
		if check.Key == topologyAssetCountField {
			checked = checked || check.Status == "checked"
			uncovered = uncovered || check.Status == "insufficient_evidence" && len(check.Evidence) == 1 &&
				check.Evidence[0].WordAnchor.Paragraph == 3
		}
	}
	if !checked || !uncovered {
		t.Fatalf("单设备已核对，未枚举图源范围仍需待核：%+v", coverage.Subchecks)
	}
}

// TestTopologyCountPublishesOnePendingPerEvidenceGap 用途 复现同图同设备重复待核。
// 参数 t 为含两个设备、不同图和独立位置待核的测试上下文。
// 返回值 无。汇总、逐项和问题卡必须使用同一份数量结论。
func TestTopologyCountPublishesOnePendingPerEvidenceGap(t *testing.T) {
	const scope = "第 11 段 · 内嵌图像 image1.png"
	doc := Document{AttachmentID: "report", Kind: report,
		Lines: []Line{
			{Location: "第 7 段", Text: "网络拓扑描述"},
			{Location: "第 8 段", Text: "用户通过内部网络交换机访问系统，再通过边界防火墙。"},
			{Location: "第 11 段", TopologyImages: []string{"image1.png"}},
			{Location: "第 13 段", TopologyImages: []string{"image2.png"}},
		},
	}
	image := doc.evidenceAt(scope, "内部网络区：核心交换机、业务服务器集群、REDIS缓存集群")
	image.Kind, image.VisualRegionID = "image", "region"
	brief := image
	brief.Quote = "服务器/缓存集群台数待核。"
	otherImage := image
	otherImage.Location, otherImage.VisualRegionID = "第 13 段 · 内嵌图像 image2.png", "other"
	makeCount := func(kind, subject, place, message string, refs ...Evidence) reviewFinding {
		return reviewFinding{Code: "R02", Field: topologyAssetCountField, Kind: kind,
			Subject: subject, Place: place, Text: message, Evidence: refs}
	}
	wide := makeCount("pending", "公共卫生云平台", "定级报告第11段拓扑图及第8段",
		"定级报告第11段拓扑图中业务服务器集群、REDIS缓存集群等未标注台数，第8段正文也无设备数量，实际设备台数和部署位置待人工核对。", image)
	narrow := makeCount("pending", "业务服务器集群、REDIS缓存集群", "报告第11段拓扑图·内部网络区",
		"图中业务服务器集群、REDIS缓存集群未标注台数，正文第8段亦无数量，需人工核对实际台数", brief)
	separate := makeCount("pending", "核心交换机", "内部网络区",
		"图中核心交换机未标注台数，正文第8段亦无数量。", image)
	sameElsewhere := narrow
	sameElsewhere.Evidence, sameElsewhere.Place, sameElsewhere.Text = []Evidence{otherImage}, "第13段",
		"第13段拓扑图中业务服务器集群、REDIS缓存集群未标注台数。"
	location := reviewFinding{Code: "R02", Field: "topology_asset_location", Kind: "pending",
		Subject: "防火墙", Text: "防火墙位置待核。", Evidence: []Evidence{image}}
	checks := []Result{{RuleID: "assets", Status: "manual", TopologyStatus: topologyObserved,
		Message: strings.Join([]string{wide.Text, narrow.Text,
			"第11段拓扑图内部网络区列出业务服务器集群、REDIS缓存集群等，未标注台数，第8段正文也无数量，需人工核对实际台数。",
			separate.Text, sameElsewhere.Text, location.Text}, "\n"),
		findings: []reviewFinding{wide, separate, narrow, sameElsewhere, location}}}

	AppendLocalTopologyEvidence(checks, []Document{doc})
	coverage := AuditCoverage([]Document{doc}, BatchResult{}, checks, true)
	issues := AuditIssues(checks, nil)
	var counts, pending int
	for _, subcheck := range coverage.Subchecks {
		if subcheck.Key == topologyAssetCountField {
			counts++
		}
	}
	for _, issue := range issues {
		if issue.Field == topologyAssetCountField {
			pending++
		}
	}
	if counts != 3 || pending != 3 || len(issues) != 4 || len(checks[0].TopologyComparisons) != 3 {
		t.Fatalf("两张图上三个数量问题和一个独立位置问题应各出现一次：%+v；%+v", coverage.Subchecks, issues)
	}
	first := checks[0].TopologyComparisons[0]
	if first.Subject != narrow.Subject || len(first.Evidence) != 2 ||
		first.Evidence[0] != image || first.Evidence[1].Location != "第 8 段" ||
		strings.Contains(checks[0].Message, "实际设备台数和部署位置") {
		t.Fatalf("待核数量应保留原图和原件正文定位，不混入位置推测：%+v", checks[0])
	}
}

// TestTopologyCountPublishesDeterministicFinding 用途 验证原件的确切数量直接结案。
// 参数 t 为模型仍报待核、图文原件已明确两侧数量的测试上下文。
// 返回值 无。确定性结论应进入逐项、主规则和问题卡。
func TestTopologyCountPublishesDeterministicFinding(t *testing.T) {
	for _, text := range []struct{ quote, status, checked string }{
		{"业务区部署核心交换机 2 台。", "pass", "matched"},
		{"业务区部署核心交换机 3 台。", "fail", "different"},
		{"业务区有核心交换机图例。", "manual", "pending"},
		{"报告部署核心交换机 3 台。", "manual", "pending"},
	} {
		doc := Document{AttachmentID: "report", Kind: report,
			Lines: []Line{{Location: "第 9 段", TopologyImages: []string{"image1.png"}}}}
		visual := doc.evidenceAt("第 9 段 · 内嵌图像 image1.png", "业务区核心交换机 2 台")
		visual.Kind, visual.VisualRegionID = "image", "region"
		written := doc.evidenceAt("第 8 段", text.quote)
		const message = "核心交换机的图文数量需人工核实。"
		checks := []Result{{RuleID: "assets", Status: "manual", TopologyStatus: topologyObserved, Message: message,
			findings: []reviewFinding{{Code: "R02", Field: topologyAssetCountField, Kind: "pending",
				Subject: "核心交换机", Text: message, Evidence: []Evidence{visual, written}}}}}
		AppendLocalTopologyEvidence(checks, []Document{doc})
		got := checks[0]
		if got.Status != text.status || len(got.TopologyComparisons) != 1 ||
			got.TopologyComparisons[0].Status != text.checked {
			t.Errorf("确切原件状态为 %s，实际 %+v", text.status, got)
		}
	}
}

// TestTopologyCountPendingPreservesUnassignedScope 用途 保留没有归属证明的同名设备。
// 参数 t 为同图两个已知区域及一条归属未知的待核测试上下文。
// 返回值 无。先后顺序不能改变未知项的独立性。
func TestTopologyCountPendingPreservesUnassignedScope(t *testing.T) {
	const subject = "核心交换机"
	image := Evidence{AttachmentID: "report", Location: "拓扑图", VisualRegionID: "region",
		Kind: "image", Quote: "核心交换机"}
	names := []string{"业务区", "管理区"}
	for range 2 {
		findings := []reviewFinding{{Kind: "pending", Field: topologyAssetCountField, Subject: subject,
			Text: "图中核心交换机未标注台数。", Evidence: []Evidence{image}}}
		for _, zone := range names {
			finding := findings[0]
			finding.Place = zone
			findings = append(findings, finding)
		}
		if groups := groupTopologyCountGaps(findings); len(groups) != 3 {
			t.Errorf("有两个不同区时，无归属的同名设备仍需独立待核：%+v", groups)
		}
		names[0], names[1] = names[1], names[0]
	}
}

// TestTopologyCountPublicationPreservesIndependentPosition 用途 防止数量发布吞掉真实位置事项。
// 参数 t 为已分区的数量待核及含独立位置描述的一组测试结果。
// 返回值 无。位置事实和异区数量说明需要继续展示。
func TestTopologyCountPublicationPreservesIndependentPosition(t *testing.T) {
	const spot = "第 11 段 · 内嵌图像 image1.png"
	doc := Document{AttachmentID: "report", Kind: report, Lines: []Line{
		{Location: "第 11 段", TopologyImages: []string{"image1.png"}},
	}}
	img := doc.evidenceAt(spot, "业务区：核心交换机；管理区：核心交换机")
	img.Kind, img.VisualRegionID = "image", "region"
	const mixed = "图中核心交换机未标注台数，正文另记其部署位置为管理区，位置待核。"
	const other = "第11段拓扑图管理区内，图中核心交换机未标注台数。"
	const single = "图中核心交换机未标注台数。"
	finding := reviewFinding{Kind: "pending", Field: topologyAssetCountField,
		Subject: "核心交换机", Place: "业务区", Text: single, Evidence: []Evidence{img}}
	mixedFinding := finding
	mixedFinding.Text, mixedFinding.Place = mixed, ""
	checks := []Result{{RuleID: "assets", Status: "manual", TopologyStatus: topologyObserved,
		Message: strings.Join([]string{single, mixed, other}, "\n"), findings: []reviewFinding{finding, mixedFinding}}}
	AppendLocalTopologyEvidence(checks, []Document{doc})
	if !strings.Contains(checks[0].Message, mixed) || !strings.Contains(checks[0].Message, other) {
		t.Fatalf("数量归并不能删除独立位置或另一区域待核：%s", checks[0].Message)
	}
}

// TestTopologyCountUsesObservedInventoryLabels 用途 复现实案标题和措辞不同但原图及设备清单相同。
// 参数 t 为同图同设备组、正文补充引用及独立网络顺序问题的测试上下文。
// 返回值 无。节点总数不当作实配台数，重复明细与摘要各有唯一结论。
func TestTopologyCountUsesObservedInventoryLabels(t *testing.T) {
	const location = "第 11 段 · 内嵌图像 image1.png"
	const devices = "核心/汇聚交换机、业务服务器集群、NGINX、REDIS、Zookeeper、Windows应用、Prometheus、独立修改库"
	const extra = "定级报告第8段与第11段拓扑图对防火墙位置及访问顺序记载不一致。"
	doc := Document{AttachmentID: "report", Kind: report, Lines: []Line{
		{Location: "第 11 段", TopologyImages: []string{"image1.png"}},
	}}
	figure := doc.evidenceAt(location, "内部区定级："+devices+"9节点，集群台数待核")
	figure.Kind, figure.VisualRegionID = "image", "region"
	written := doc.evidenceAt("第 8 段", "用户通过系统终端，经由内部网络交换机进行系统访问")
	wide := reviewFinding{Kind: "pending", Code: "R02", Field: topologyAssetCountField,
		Subject: "云平台", Place: "定级报告第11段拓扑图内部区", Evidence: []Evidence{figure},
		Text: "定级报告第11段拓扑图内部区列出9节点但业务服务器集群台数无法辨认，正文未列这些资产数量，需核实" +
			devices + "的实际台数和清单。"}
	narrow := reviewFinding{Kind: "pending", Code: "R02", Field: topologyAssetCountField,
		Subject: "内部区业务服务器集群等9节点", Place: "第11段拓扑图；第8段",
		Text:     "图列" + devices + "等9节点，集群台数待核；正文未列对应数量。",
		Evidence: []Evidence{figure, written}}
	summary := "【待核实】2、拓扑图内部区列" + devices + "等9节点，正文未列这些资产数量，集群台数待核。"
	checks := []Result{{RuleID: "assets", Status: "fail", TopologyStatus: topologyObserved,
		Message:  strings.Join([]string{wide.Text, narrow.Text, summary, extra}, "\n"),
		findings: []reviewFinding{wide, narrow}}}

	AppendLocalTopologyEvidence(checks, []Document{doc})
	coverage := AuditCoverage([]Document{doc}, BatchResult{}, checks, true)
	issues := AuditIssues(checks, nil)
	var counts int
	for _, item := range coverage.Subchecks {
		if item.Key == topologyAssetCountField {
			counts++
		}
	}
	if counts != 1 || len(issues) != 2 || len(checks[0].TopologyComparisons) != 1 ||
		!strings.Contains(checks[0].Message, extra) || strings.Contains(checks[0].Message, "正文未列对应数量") ||
		strings.Contains(checks[0].Message, "9节点") {
		t.Fatalf("有同一图文口径的数量缺口只发布一次，保留独立网络问题：%s / %+v", checks[0].Message, issues)
	}
	comparison := checks[0].TopologyComparisons[0]
	if comparison.Subject != devices || comparison.Status != "pending" || len(comparison.Evidence) != 2 ||
		comparison.Evidence[0] != figure || comparison.Evidence[1] != written {
		t.Fatalf("应依实际原图设备名合并并保留图文位置：%+v", comparison)
	}
}

// TestTopologyReportWideCountUsesOneScopedReceipt 用途 验证执行范围与两个泛称数量待核复用一条回执。
// 参数 t 为真实回包结构、同一报告图文位置及其他材料互联引用的测试上下文。
// 返回值 无。仅使用同报告设备数量证据，逐项和问题卡都保留一次。
func TestTopologyReportWideCountUsesOneScopedReceipt(t *testing.T) {
	const at = "第 11 段 · 内嵌图像 image1.png"
	doc := Document{AttachmentID: "report", Kind: report, Lines: []Line{
		{Location: "第 7 段", Text: "网络拓扑描述"},
		{Location: "第 8 段", Text: "用户通过内部网络交换机访问系统，再通过边界防火墙。"},
		{Location: "第 11 段", TopologyImages: []string{"image1.png"}},
		{Location: "第 12 段", Text: "网络中部署了边界防火墙并与外部网络互联。"},
	}}
	figure := doc.evidenceAt(at, "内部网络区：交换机、业务服务器集群；边界区：边界防火墙")
	figure.Kind, figure.VisualRegionID = "image", "region"
	body := doc.evidenceAt("第 8 段", doc.Lines[1].Text)
	other := Evidence{AttachmentID: "form", Location: "第 221 段", Quote: "与本单位其他系统连接"}
	generic := reviewFinding{Field: topologyAssetCountField, Kind: "pending", Code: "R02",
		Text: "设备图文数量缺少逐项对应的实填依据，需复核。", Evidence: []Evidence{other, figure, body}}
	broad := reviewFinding{Field: topologyAssetCountField, Kind: "pending", Code: "R02",
		Subject: "服务器、交换机、防火墙", Place: "第11段内嵌图像 image1.png／第8段、第12段",
		Text:     "图与正文均未标注各类设备数量，无法核对设备类别、数量与分区、边界的对应关系，需按实际清点结果补填。",
		Evidence: []Evidence{doc.evidenceAt("第 12 段", doc.Lines[3].Text)}}
	const independent = "图示防火墙与报告记载的访问顺序有差异，需按实际链路复核。"
	checks := []Result{{RuleID: "assets", Status: "manual", TopologyStatus: topologyObserved,
		Evidence: []Evidence{figure, body, other},
		Message:  strings.Join([]string{generic.Text, broad.Text, independent}, "\n"),
		findings: []reviewFinding{generic, broad}}}

	AppendLocalTopologyEvidence(checks, []Document{doc})
	coverage := AuditCoverage([]Document{doc}, BatchResult{}, checks, true)
	issues := AuditIssues(checks, nil)
	var rows []AuditSubcheck
	for _, subcheck := range coverage.Subchecks {
		if subcheck.Key == topologyAssetCountField {
			rows = append(rows, subcheck)
		}
	}
	if len(rows) != 1 || rows[0].Status != "insufficient_evidence" ||
		len(issues) != 2 || !strings.Contains(checks[0].Message, independent) {
		t.Fatalf("数量问题只展示一次，独立访问顺序继续保留：%+v / %+v", rows, issues)
	}
	if len(rows[0].Evidence) != 3 || rows[0].Evidence[0] != figure ||
		rows[0].Evidence[1] != body || rows[0].Evidence[2].Location != "第 12 段" {
		t.Fatalf("数量待核应关联报告原图和正文，排除无关备案表：%+v", rows[0].Evidence)
	}
}
