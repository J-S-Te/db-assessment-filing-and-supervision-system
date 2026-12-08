package filingaudit

import (
	"slices"
	"strings"
	"testing"
)

// TestTopologyDeviceAliasesAndNumberedServerNames 用途 验证常见网络设备写法归一后可核对名称。
// 参数 t 为每组可定位图文设备名称的测试上下文。
// 返回值 无。别名或服务器编号被误报为差异、数量或位置时失败。
func TestTopologyDeviceAliasesAndNumberedServerNames(t *testing.T) {
	for _, names := range [][2]string{
		{"下一代防火墙", "边界防火墙"}, {"运维堡垒机", "堡垒机"},
		{"日志审计", "日志审计系统"}, {"Web应用防护", "WAF"}, {"WAF", "漏洞防护"},
		{"应用服务器-01", "应用服务器"},
	} {
		t.Run(names[0]+"/"+names[1], func(t *testing.T) {
			doc, image := topologyRefocusInput()
			written := "业务区部署" + names[1]
			job := targetVisionJob{doc: doc, image: image, sources: []preparedSource{{
				Prompt: promptSource{ID: "device", Text: written}, Ref: doc.evidenceAt("第 5 段", written),
			}}}
			asset := topologyVisionAsset{DiagramName: names[0], DiagramQuote: "业务区" + names[0],
				ReportName: names[1], Report: aiCitation{SourceID: "device", Quote: written}}
			got := targetTopologyAssets(job, []topologyVisionAsset{asset})
			if len(got) != 1 || got[0].Status != "checked" || len(got[0].Evidence) != 2 {
				t.Fatalf("同类设备应有双边名称回执：%+v", got)
			}
			results := mergeTargetVisionReceipts(nil, &Coverage{}, got)
			AppendLocalTopologyEvidence(results, []Document{doc})
			if len(results[0].TopologyComparisons) != 1 || results[0].TopologyComparisons[0].Status != "matched" {
				t.Fatalf("最终发布应保留实际图文名称的匹配结论：%+v", results)
			}
			asset.ReportName, asset.Report = "", aiCitation{}
			got = targetTopologyAssets(job, []topologyVisionAsset{asset})
			if len(got) != 1 || got[0].Status != "checked" || got[0].Evidence[1].Quote != names[1] {
				t.Fatalf("缺少模型正文引用时应本地定位唯一的同义名原文：%+v", got)
			}
		})
	}
}

// TestTopologyUnmatchedAssetsShareOneDiagramReview 用途 验证同图未匹配标签只生成一次人工核对。
// 参数 t 为两个未匹配设备和一个有证据数量差异的测试上下文。
// 返回值 无。同图产生多条未匹配问题或独立数量差异丢失时失败。
func TestTopologyUnmatchedAssetsShareOneDiagramReview(t *testing.T) {
	doc, image := topologyRefocusInput()
	const written = "正文业务区数据库服务器2台"
	job := targetVisionJob{doc: doc, image: image, sources: []preparedSource{{
		Prompt: promptSource{ID: "database", Text: written}, Ref: doc.evidenceAt("第 5 段", written),
	}}}
	got := targetTopologyAssets(job, []topologyVisionAsset{
		{DiagramName: "接入交换机", DiagramQuote: "接入交换机"},
		{DiagramName: "应用服务器-01", DiagramQuote: "应用服务器-01"},
		{DiagramName: "数据库服务器", DiagramQuote: "业务区数据库服务器3台", ReportName: "数据库服务器",
			Report: aiCitation{SourceID: "database", Quote: written}},
	})
	issues := AuditIssues(mergeTargetVisionReceipts(nil, &Coverage{}, got), nil)
	if len(issues) != 2 || !slices.ContainsFunc(issues, func(issue Issue) bool {
		return issue.Status == "pending" && strings.Contains(issue.Message, "接入交换机") &&
			strings.Contains(issue.Message, "应用服务器-01") && issue.Evidence[0].Location == image.Location
	}) || !slices.ContainsFunc(issues, func(issue Issue) bool {
		return issue.Status == "confirmed" && issue.Field == topologyAssetCountField && issue.Subject == "数据库服务器"
	}) {
		t.Fatalf("应生成一次同图复核并保留已确认的数量差异：%+v", issues)
	}
}

// TestTopologyOCRNoiseRequiresCurrentApprovedVisual 用途 验证仅在同图当前批准观察有效时筛除短英文乱码。
// 参数 t 为当前、失效及无批准图像观察的测试上下文。
// 返回值 无。真实缩写被丢弃或错误范围过滤识别线索时失败。
func TestTopologyOCRNoiseRequiresCurrentApprovedVisual(t *testing.T) {
	doc, image := topologyOCRFollowupFixture()
	doc.Images = []Image{image}
	item := doc.LocalTopologyText[0]
	item.Text = "YG ABABA DSS WAF FW-01 USG-6000 核心区"
	current := *imageObservationSource(doc, image, 0,
		visualObservation{Status: topologyObserved, Value: "此图可见政务外网和接入交换机。"})
	stale := current
	stale.Ref.VisualRegionID = "old-image"
	stale.Ref.Quote += " YG WAF"
	fallback := current
	fallback.ocrFallback = true
	fallback.Ref.Quote += " YG WAF"
	for _, tc := range []struct {
		name         string
		observations []preparedSource
		wantNoise    bool
	}{
		{"有效批准图像", []preparedSource{current}, false}, {"无观察", nil, true},
		{"不匹配版本", []preparedSource{stale}, true}, {"OCR补读", []preparedSource{fallback}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			labels := missingTopologyOCRLabels(doc, item, tc.observations)
			for _, noise := range []string{"YG", "ABABA", "DSS"} {
				if slices.Contains(labels, noise) != tc.wantNoise {
					t.Fatalf("乱码 %s 的保留状态不符：%+v", noise, labels)
				}
			}
			for _, real := range []string{"WAF", "FW-01", "USG-6000", "核心区"} {
				if !slices.Contains(labels, real) {
					t.Fatalf("设备或区域标签 %s 丢失：%+v", real, labels)
				}
			}
		})
	}
}

// TestSemanticTopologyOCRUsesCurrentVisualReview 用途 验证生产语义登记使用视觉之后过滤及归并的标签。
// 参数 t 为实际 OCR 标签、同图视觉设备及覆盖回执的测试上下文。
// 返回值 无。乱码成为待办、真实补充标签丢失或独立数量差异丢失时失败。
func TestSemanticTopologyOCRUsesCurrentVisualReview(t *testing.T) {
	doc, image := topologyOCRFollowupFixture()
	doc.TargetImages = []Image{image}
	doc.LocalTopologyText[0].Text = "YG ABABA DSS WAF USG-6000"
	written := "网络拓扑描述中部署防火墙。"
	src := preparedSource{Prompt: promptSource{ID: "r02", Text: written},
		Ref: doc.evidenceAt("第 9 段", written)}
	bindSemanticSource(&src, "owner", "R02", 1)
	job := semanticJob{owner: "owner", compact: true, docs: []Document{doc}}
	spec := checkpointRegistration{RuleID: "assets", CheckpointID: topologyOCRCheck}
	picture := topologyOCRSources(doc, nil)[0]
	bindSemanticSource(&picture, job.owner, "R02", 2)
	job.local = localTopologyTextReceipts(spec, job, []preparedSource{picture, src})
	if len(job.local) != 1 || !strings.Contains(job.local[0].result.Message, "ABABA") {
		t.Fatalf("缺少现象复现所需的先期 OCR 待核：%+v", job.local)
	}
	visualJob := targetVisionJob{doc: doc, image: image, sources: []preparedSource{src}}
	visuals := targetTopologyAssets(visualJob, []topologyVisionAsset{
		{DiagramName: "接入交换机", DiagramQuote: "接入交换机"},
		{DiagramName: "WAF", DiagramQuote: "WAF"},
	})
	jobs := []semanticJob{job}
	visuals = reconcileTopologyOCRWithVision(jobs, []preparedSource{src}, visuals)
	coverage := &Coverage{}
	results, err := reconcileSemanticJobs(jobs, []semanticOutcome{{}}, coverage, true)
	if err != nil {
		t.Fatal(err)
	}
	issues := PublishTerminalAuditIssues(mergeTargetVisionReceipts(results, coverage, visuals), coverage, []Document{doc})
	if len(issues) != 1 || !strings.Contains(issues[0].Message, "USG-6000") ||
		!strings.Contains(issues[0].Message, "接入交换机") || !strings.Contains(issues[0].Message, "WAF") ||
		containsOne(issues[0].Message, []string{"YG", "ABABA", "DSS"}) {
		t.Fatalf("当前图应只有一条含有真实未配名称的待核：%+v", issues)
	}
}
