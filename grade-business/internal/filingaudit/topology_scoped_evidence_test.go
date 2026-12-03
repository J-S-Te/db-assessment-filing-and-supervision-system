package filingaudit

import (
	"slices"
	"strings"
	"testing"
)

// TestScopedTopologyCoverageSurvivesPartialBatch 验证只有具体未核的图像区域产生待核缺口。
// 参数 t 为多原件、归档成员和同位置异裁切的合成测试上下文。
// 返回值 无。
func TestScopedTopologyCoverageSurvivesPartialBatch(t *testing.T) {
	const location = "第 11 段 · 内嵌图像 topology.png"
	const otherLocation = "第 11 段 · 内嵌图像 backup.png"
	reportDoc := Document{AttachmentID: "zip", FileName: "报告.docx", ScopeID: report, Kind: report,
		Lines: []Line{{Location: "第 11 段", Text: "拓扑图", TopologyImages: []string{"topology.png", "backup.png"}}}}
	image := Image{Approved: true, Topology: true, RuleID: "assets",
		Location: location + " · assets 图像区域 (0,0 20×20)", Data: []byte("first")}
	missing := Image{Approved: true, Topology: true, RuleID: "assets", Location: otherLocation, Data: []byte("second")}
	reportDoc.Images = []Image{image, missing}
	reportDoc.LocalTopologyText = []TopologyText{{Location: location, Text: "核心交换机"},
		{Location: otherLocation, Text: "接入路由器"}}
	observed := imageObservationSource(reportDoc, image, 0,
		visualObservation{Status: topologyObserved, Value: "图中标有核心交换机 2 台"})
	partial := imageObservationSource(reportDoc, missing, 1,
		visualObservation{Status: topologyPartial, Value: "OCR 补读标签"})
	result := attachTopologyReview(reportDoc, []Result{{RuleID: "assets", Status: "manual"}},
		[]preparedSource{*observed, *partial}, topologyPartial)[0]
	checks := []Result{result}
	AppendLocalTopologyEvidence(checks, []Document{reportDoc})

	coverage := &Coverage{Status: "complete"}
	reviewed := MaterialReview{AttachmentID: reportDoc.AttachmentID, FileName: reportDoc.FileName,
		ScopeID: reportDoc.ScopeID, Status: "reviewed"}
	recordMaterialCoverage(coverage, reportDoc, BatchResult{Materials: []MaterialReview{reviewed}}, checks)
	if len(coverage.Gaps) != 1 || coverage.Gaps[0].Location != otherLocation {
		t.Fatalf("已核验的图应保留有效，另一个局部图应只记录一次：%+v", coverage.Gaps)
	}
	if !hasVisualEvidence(reportDoc, location, "assets", checks) ||
		!hasVisualEvidence(reportDoc, image.Location, "assets", checks) ||
		hasVisualEvidence(reportDoc, location, "seals", checks) ||
		hasVisualEvidence(reportDoc, "第 11 段 · 内嵌图像 topology", "assets", checks) {
		t.Fatal("只能用于原图、实际批准的子区域及对应规则")
	}
	other := reportDoc
	other.FileName = "另一归档成员.docx"
	if hasVisualEvidence(other, location, "assets", []Result{result}) {
		t.Fatal("同一附件的另一归档成员不能复用观察")
	}
	other = reportDoc
	other.ScopeID = form
	if hasVisualEvidence(other, location, "assets", []Result{result}) {
		t.Fatal("另一个材料范围不能复用观察")
	}
	other = reportDoc
	other.Images = []Image{image}
	other.Images[0].Data = []byte("different version")
	if hasVisualEvidence(other, location, "assets", []Result{result}) {
		t.Fatal("原件覆盖或批准区域像素变化后不能复用旧观察")
	}
}

// TestTopologyExactObservationDoesNotCreateLocationGap 验证不附加子坐标的正确原图不会被列为待核。
// 参数 t 为原件和已经核验图像同位置的合成测试上下文。
// 返回值 无。
func TestTopologyExactObservationDoesNotCreateLocationGap(t *testing.T) {
	file, _ := topologyStaleReviewFixture()
	doc := file.doc
	observed := imageObservationSource(doc, doc.Images[0], 0,
		visualObservation{Status: topologyObserved, Value: "图中标有核心交换机 2 台"})
	result := attachTopologyReview(doc, []Result{{RuleID: "assets", Status: "pass"}},
		[]preparedSource{*observed}, topologyObserved)[0]
	if result.TopologyStatus != topologyObserved || len(result.Evidence) != 1 || result.Evidence[0].Kind != "image" {
		t.Fatalf("准确匹配的图像证据不应附带未核的定位项：%+v", result)
	}
}

// TestTopologyIssuesShareOnlyTheSameInspection 用途 验证读取历史拓扑结果时沿用原有独立事项和问题标识。
// 参数 t 为带有旧分区检查和实际图像缺口的合成历史结果测试上下文。
// 返回值 无。
func TestTopologyIssuesShareOnlyTheSameInspection(t *testing.T) {
	const base = "第 11 段 · 内嵌图像 topology.png"
	const location = base + " · assets 图像区域 (0,0 20×20)"
	doc := Document{AttachmentID: "zip", FileName: "报告.docx", ScopeID: report, Kind: report,
		Images: []Image{{Approved: true, Topology: true, RuleID: "assets", Location: location}}}
	ref := doc.evidenceAt(location, "原图位置")
	ref.Kind = "image_location"
	findings := []reviewFinding{
		{Kind: "pending", Code: "R02", Field: "topology_availability", Text: "拓扑图无法核验，需人工进行图文对照。", Evidence: []Evidence{ref}},
		{Kind: "pending", Code: "R02", Field: "topology_asset_count", Text: "核心交换机数量标注不清，需核对实际设备数量。", Evidence: []Evidence{ref}},
		{Kind: "pending", Code: "R02", Field: "topology_boundary", Text: "内外网边界标注不清，需核对定级范围。", Evidence: []Evidence{ref}},
		{Kind: "checked", Code: "R02", Field: "topology_connection", Text: "图文均明确核心区和接入区之间的连线。", Evidence: []Evidence{ref}},
		{Kind: "defect", Code: "R02", Field: "topology_asset_mismatch", Text: "拓扑图与文字的接入区设备名称不一致。", Evidence: []Evidence{ref}},
	}
	check := Result{RuleID: "assets", Status: "fail", Evidence: []Evidence{ref}, findings: findings,
		Message: doc.FileName + " · " + topologyStatusText(topologyPartial)}
	coverage := &Coverage{Status: "complete"}
	recordMaterialCoverage(coverage, doc, BatchResult{}, []Result{check})
	issues := AuditIssues([]Result{check}, coverage)
	wantID := IdentifyIssue(Issue{RuleID: "assets", Code: "R02", Field: findings[0].Field, Kind: "pending",
		Message: findings[0].Text, Evidence: findings[0].Evidence}).ID
	if len(issues) != 5 || issues[0].ID != wantID || !slices.ContainsFunc(issues, func(issue Issue) bool {
		return issue.Field == "topology_asset_count" && issue.Status == "pending"
	}) || !slices.ContainsFunc(issues, func(issue Issue) bool {
		return issue.Field == "topology_asset_mismatch" && issue.Status == "confirmed"
	}) || slices.ContainsFunc(issues, func(issue Issue) bool {
		return issue.Field == "topology_connection" || strings.Contains(issue.Message, topologyStatusText(topologyPartial))
	}) {
		t.Fatalf("只应归并相同的原图可用性问题并保持旧标识：%+v", issues)
	}
}

// TestTopologySummaryRetainsScopedComparisonAndUnresolvedCount 验证终审和本地合并不丢图文已核对子项及独立数量。
// 参数 t 为一份已读裁切和一份待核报告并存的合成测试上下文。
// 返回值 无。
func TestTopologySummaryRetainsScopedComparisonAndUnresolvedCount(t *testing.T) {
	file, _ := topologyStaleReviewFixture()
	first := &file.checks[0]
	other := Document{AttachmentID: "other", FileName: "补充报告.docx", ScopeID: report, Kind: report}
	otherText := other.evidenceAt("第 8 段", "另一份报告的资产")
	image := first.Evidence[0]
	image.Quote = "图中标有核心交换机"
	text := file.doc.evidenceAt("第 8 段", "网络拓扑描述标有核心交换机")
	const compared = "【已核对】R02 拓扑图与第 8 段均标有核心交换机。"
	const count = "【待核实】拓扑图接入交换机数量标注不清。"
	first.Message = compared + "\n" + count
	first.Evidence = []Evidence{image, text, otherText}
	first.findings = []reviewFinding{
		{Kind: "checked", Code: "R02", Field: topologyAssetIdentityField, Subject: "核心交换机",
			Text: strings.TrimPrefix(compared, "【已核对】"), Evidence: []Evidence{image, text}},
		{Kind: "pending", Code: "R02", Field: topologyAssetCountField, Subject: "接入交换机",
			Text: count, Evidence: []Evidence{image, text}},
	}
	pending := reviewedDocument{doc: other, checks: []Result{{RuleID: "assets", Status: "manual", TopologyStatus: topologyPending}}}
	final := []Result{{RuleID: "assets", Status: "pass", Message: "资产表已有正文。"}}
	preserveTopologyReviews(final, []reviewedDocument{file, pending})
	local := []Result{{RuleID: "assets", Status: "fail", Message: "云计算采用情况未填写。",
		Evidence: []Evidence{file.doc.evidenceAt("第 7 段", "云计算采用情况：空白")}}}
	merged := MergeLocalChecks(final, local)
	if got := merged[0]; got.Status != "manual" || got.TopologyStatus != topologyPartial ||
		!strings.Contains(got.Message, compared) || !strings.Contains(got.Message, count) ||
		strings.Contains(got.Message, "云计算采用情况未填写") ||
		!slices.Contains(got.Evidence, text) || !slices.Contains(got.Evidence, image) ||
		slices.Contains(got.Evidence, otherText) ||
		!slices.ContainsFunc(AuditIssues(merged, nil), func(issue Issue) bool {
			return issue.Field == "topology_asset_count" && issue.Status == "pending"
		}) {
		t.Fatalf("终审和本地合并应保留已核对原图、配套原文及独立数量待核：%+v", got)
	}
}

// TestTopologyDistinctFindingsShareEvidence 验证同图和同规则的两个设备数量可以分别待核。
// 参数 t 为两种独立设备引用同一已核对图像区域的测试上下文。
// 返回值 无。
func TestTopologyDistinctFindingsShareEvidence(t *testing.T) {
	file, _ := topologyStaleReviewFixture()
	photo := file.checks[0].Evidence
	first := reviewFinding{Kind: "pending", Code: "R02", Field: "topology_asset_count",
		Subject: "核心交换机", Place: photo[0].Location,
		Text: "核心交换机数量无法辨认。", Evidence: photo}
	second := first
	second.Subject = "接入交换机"
	second.Text = "接入交换机数量无法辨认。"
	next := mergeReviewFindings([]reviewFinding{first}, []reviewFinding{second, first})
	if len(next) != 2 || next[0].Text != first.Text || next[1].Text != second.Text {
		t.Fatalf("两类设备数量应分别待核，并合并确实重复的事项：%+v", next)
	}
}

// TestTopologyIssuesKeepDistinctVersionsAtOneLocation 验证同坐标的两个裁切版本分别保留待核记录。
// 参数 t 为同一原件同一区域的两个批准图像版本。
// 返回值 无。
func TestTopologyIssuesKeepDistinctVersionsAtOneLocation(t *testing.T) {
	doc, first := topologyRefocusInput()
	second := first
	second.Data = []byte("another crop")
	doc.Images = []Image{first, second}
	coverage := &Coverage{Status: "complete"}
	recordMaterialCoverage(coverage, doc, BatchResult{}, nil)
	var imageIssues []Issue
	for _, issue := range AuditIssues(nil, coverage) {
		if len(issue.Evidence) == 1 && issue.Evidence[0].Location == first.Location {
			imageIssues = append(imageIssues, issue)
		}
	}
	if len(imageIssues) != 2 || imageIssues[0].ID == imageIssues[1].ID {
		t.Fatalf("同位置的不同裁切仍需要独立核验：%+v", imageIssues)
	}
}

// TestTopologyScopedWaitExpiresWhileAnotherReportIsPending 验证仅移除有当前图像依据的具体旧待核事项。
// 参数 t 为一份已核和一份未核拓扑报告的合成测试上下文。
// 返回值 无。
func TestTopologyScopedWaitExpiresWhileAnotherReportIsPending(t *testing.T) {
	file, _ := topologyStaleReviewFixture()
	photo := file.checks[0].Evidence[0]
	photo.Kind = "image_location"
	other := Document{AttachmentID: "other", FileName: "另一份报告.docx", ScopeID: report, Kind: report}
	otherPhoto := other.evidenceAt(photo.Location, "补充报告原图位置")
	otherPhoto.Kind = "image_location"
	const stale = "拓扑图无法核验，需人工进行图文对照。"
	checks := []Result{{RuleID: "assets", Status: "manual", TopologyStatus: topologyPartial,
		Message: stale + "\n" + uncertainTopologyAssets, Evidence: file.checks[0].Evidence,
		findings: []reviewFinding{
			{Kind: "pending", Code: "R02", Field: "topology_availability", Text: stale, Evidence: []Evidence{photo}},
			{Kind: "pending", Code: "R02", Field: "topology_availability", Text: stale, Evidence: []Evidence{otherPhoto}},
		}}}
	AppendLocalTopologyEvidence(checks, []Document{file.doc, other})
	if got := checks[0]; len(got.findings) != 1 || got.findings[0].Evidence[0].AttachmentID != other.AttachmentID ||
		!strings.Contains(got.Message, uncertainTopologyAssets) {
		t.Fatalf("已有图像的旧待核应撤除，另一报告和独立数量仍需核验：%+v", got)
	}
}

// TestVerifiedTopologyFindingRequiresScopedImageAndText 验证真实模型入口只接收图文共同支持的已核对发现。
// 参数 t 为合成模型发现、图像和段落的证据校验上下文。
// 返回值 无。
func TestVerifiedTopologyFindingRequiresScopedImageAndText(t *testing.T) {
	doc, image := topologyRefocusInput()
	const visual = "图中标有核心交换机"
	const written = "网络拓扑描述记载核心交换机"
	for _, scenario := range []struct {
		name, visualStatus string
		otherScope, want   bool
	}{
		{"同来源完整图文", topologyObserved, false, true},
		{"局部视觉和 OCR", topologyPartial, false, false},
		{"不同材料范围", topologyObserved, true, false},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			observed := imageObservationSource(doc, image, 0,
				visualObservation{Status: scenario.visualStatus, Value: visual})
			textDoc := doc
			if scenario.otherScope {
				textDoc.ScopeID = form
			}
			text := aiSource(1, textDoc, "第 8 段")
			text.Prompt.Text = written
			refs := []aiCitation{{SourceID: observed.Prompt.ID, Quote: visual},
				{SourceID: text.Prompt.ID, Quote: written}}
			item := aiItem{RuleID: "assets", Status: "manual", Message: "另外的设备数量待核。",
				Findings: []aiFinding{{Kind: "checked", Field: topologyAssetIdentityField, Code: "R02",
					Subject: "核心交换机", Text: "拓扑图和正文均记载资产名称核心交换机。", Evidence: refs}}}
			result := verifiedAIItem(item, map[string]preparedSource{observed.Prompt.ID: *observed, text.Prompt.ID: text})
			if got := len(result.findings) == 1 && result.findings[0].Kind == "checked"; got != scenario.want {
				t.Fatalf("已核对拓扑只应来自同一范围的完整图像和正文：%+v", result.findings)
			}
		})
	}
}

// TestAssetTableCropCannotProveTopologyCoverage 验证同规则的资产表裁切不能代替同页拓扑图证据。
// 参数 t 为同一物理页有拓扑图与其他资产区域的测试上下文。
// 返回值 无。
func TestAssetTableCropCannotProveTopologyCoverage(t *testing.T) {
	const page = "第 3 页"
	doc := Document{AttachmentID: "report", FileName: "报告.pdf", Kind: report,
		Lines: []Line{{Location: page, Text: "网络拓扑图"}}}
	assetTable := Image{Approved: true, RuleID: "assets", Question: "读取资产列表",
		Location: page + " · assets 图像区域 (0,100 20×20)", Data: []byte("asset table")}
	doc.Images = []Image{assetTable}
	ref := imageObservationSource(doc, assetTable, 0,
		visualObservation{Status: topologyObserved, Value: "资产清单列出 5 台设备"}).Ref
	coverage := &Coverage{Status: "complete"}
	reviewed := MaterialReview{AttachmentID: doc.AttachmentID, FileName: doc.FileName, Status: "reviewed"}
	recordMaterialCoverage(coverage, doc, BatchResult{Materials: []MaterialReview{reviewed}},
		[]Result{{RuleID: "assets", Status: "manual", Evidence: []Evidence{ref}}})
	if len(coverage.Gaps) != 1 || coverage.Gaps[0].Location != page ||
		!strings.Contains(coverage.Gaps[0].Reason, "拓扑图") {
		t.Fatalf("可核验的资产表应覆盖自己的区域，仍需核验同页拓扑：%+v", coverage.Gaps)
	}
}
