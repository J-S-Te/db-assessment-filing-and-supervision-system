package filingaudit

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

// TestTopologyAssetFollowupIncludesR02Text 用途 验证现有续审能把同报告 R02 设备描述和原图送入。
// 参数 t 为使用合成报告和视觉观察的测试上下文。
// 返回值 无。
func TestTopologyAssetFollowupIncludesR02Text(t *testing.T) {
	doc, image := topologyRefocusInput()
	const written = "网络拓扑描述列明核心交换机两台、防火墙一台。"
	doc.Lines = []Line{
		{Location: "第 7 段", Text: "（二）网络拓扑描述"},
		{Location: "第 8 段", Text: written},
		{Location: "第 9 段", Text: "图 1 网络拓扑图"},
	}
	rules := []Rule{{ID: "assets"}}
	observe := func(status string) preparedSource {
		return *imageObservationSource(doc, image, 0, visualObservation{
			Status: status, Value: "图中标注核心交换机 2 台、防火墙 1 台。",
		})
	}
	for _, tc := range []struct {
		name, status string
		want         bool
	}{
		{"完整原图", topologyObserved, true},
		{"局部线索", topologyPartial, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, sources := comparisonInput(nil, []preparedSource{observe(tc.status)}, nil, doc, rules)
			got := slices.ContainsFunc(sources, func(source preparedSource) bool {
				return source.Prompt.RuleID == "assets" && source.Prompt.Text == written &&
					source.Ref.Location == "第 8 段" && source.Ref.materialKey() == doc.materialKey()
			})
			if got != tc.want {
				t.Fatalf("续审未按图像状态附上同报告可定位的 R02 设备原文，got %v want %v", got, tc.want)
			}
		})
	}
}

// TestTopologyAssetDifferenceNeedsPairedEvidence 用途 验证续审和终审的设备差异需要真实同报告双证。
// 参数 t 为校验多种图文来源和模型结果的测试上下文。
// 返回值 无。
func TestTopologyAssetDifferenceNeedsPairedEvidence(t *testing.T) {
	doc, image := topologyRefocusInput()
	const device = "SW-01"
	const imageName = "核心交换机"
	const textName = "汇聚交换机"
	const visual = device + " 标注为" + imageName
	const written = "网络拓扑描述中 " + device + " 标注为" + textName
	const difference = "图中 " + device + " 标注为" + imageName + "，正文标注为" + textName + "。"
	const message = "R02 拓扑图与正文在设备名称上不一致。"
	rules := []Rule{{ID: "assets"}}
	for _, tc := range []struct {
		name, status    string
		onlyImage       bool
		otherScope      bool
		otherAttachment bool
		want            string
	}{
		{"完整双证", topologyObserved, false, false, false, "fail"},
		{"只有图像", topologyObserved, true, false, false, "manual"},
		{"不同报告范围", topologyObserved, false, true, false, "manual"},
		{"不同附件", topologyObserved, false, false, true, "manual"},
		{"局部图像", topologyPartial, false, false, false, "manual"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			observed := imageObservationSource(doc, image, 0,
				visualObservation{Status: tc.status, Value: visual})
			textDoc := doc
			if tc.otherScope {
				textDoc.ScopeID = "另一定级对象"
			}
			if tc.otherAttachment {
				textDoc.AttachmentID = "另一定级报告原件"
			}
			writtenSource := aiSource(1, textDoc, "第 8 段")
			writtenSource.Prompt.Text = written
			sources := []preparedSource{*observed, writtenSource}
			citations := []aiCitation{{SourceID: observed.Prompt.ID, Quote: visual}}
			if !tc.onlyImage {
				citations = append(citations, aiCitation{SourceID: writtenSource.Prompt.ID, Quote: written})
			}
			raw, err := json.Marshal(map[string]any{"comparisons": []aiItem{}, "items": []aiItem{{
				RuleID: "assets", Status: "fail", Message: message, Evidence: citations,
				Findings: []aiFinding{{Kind: "defect", Code: "R02", Field: topologyAssetIdentityField,
					Subject: device, Text: difference, Evidence: citations,
					DiagramAssetName: imageName, DescriptionAssetName: textName}},
			}}})
			if err != nil {
				t.Fatal(err)
			}
			followup, err := validateFollowupRules(context.Background(), raw, sources, false, rules)
			if err != nil {
				t.Fatal(err)
			}
			summary, err := validateSummaryItems(raw, sources, rules)
			if err != nil {
				t.Fatal(err)
			}
			for _, results := range [][]Result{followup, summary} {
				if len(results) != 1 || results[0].Status != tc.want {
					t.Fatalf("设备差异应根据同报告双证决定状态，want %s got %+v", tc.want, results)
				}
				finding := results[0].findings[0]
				if tc.want == "fail" &&
					(finding.Kind != "defect" || len(finding.Evidence) != 2 || finding.Subject != device) {
					t.Fatalf("已证实的差异应独立保留图文双证：%+v", finding)
				}
				if tc.want == "manual" && (finding.Kind != "pending" ||
					strings.Contains(results[0].Message, "不一致")) {
					t.Fatalf("未证实的差异应成为对应设备的待核事项：%+v", results[0])
				}
			}
		})
	}
}

// TestTopologyAssetFollowupMergeKeepsPairedFinding 用途 验证另一项跨材料缺陷不覆盖已核设备和数量待核事项。
// 参数 t 为构造独立资产问题与同报告已核双证的测试上下文。
// 返回值 无。
func TestTopologyAssetFollowupMergeKeepsPairedFinding(t *testing.T) {
	doc, image := topologyRefocusInput()
	observed := imageObservationSource(doc, image, 0, visualObservation{
		Status: topologyObserved, Value: "图中可辨核心交换机名称，接入交换机台数无法辨认。",
	})
	written := doc.evidenceAt("第 8 段", "网络拓扑描述列有核心交换机和三台接入交换机。")
	checked := reviewFinding{Kind: "checked", Code: "R02", Field: topologyAssetIdentityField,
		Subject: "核心交换机", Text: "拓扑图和正文均标有核心交换机。", Evidence: []Evidence{observed.Ref, written}}
	pending := reviewFinding{Kind: "pending", Code: "R02", Field: "topology_asset_count",
		Subject: "接入交换机", Text: "拓扑图接入交换机台数无法辨认。", Evidence: []Evidence{observed.Ref, written}}
	result := mergeFollowupRule(
		Result{RuleID: "assets", Status: "manual", Message: "还有接入交换机数量待核。",
			findings: []reviewFinding{checked, pending}},
		Result{RuleID: "assets", Status: "fail", Message: "备案表遗漏业务数据资产。", CrossMaterial: true},
	)
	result = MergeLocalChecks([]Result{result}, []Result{{
		RuleID: "assets", Status: "fail", Message: "报告未说明是否采用云计算。",
		Evidence: []Evidence{doc.evidenceAt("第 7 段", "云计算采用情况：空白。")},
	}})[0]
	if result.Status != "fail" || !result.CrossMaterial || len(result.findings) != 2 ||
		!slices.ContainsFunc(result.findings, func(finding reviewFinding) bool {
			return finding.Subject == "核心交换机" && finding.Kind == "checked"
		}) ||
		!strings.Contains(result.Message, checked.Text) || !strings.Contains(result.Message, pending.Text) ||
		!slices.Contains(result.Evidence, observed.Ref) || !slices.Contains(result.Evidence, written) {
		t.Fatalf("合并后应保有跨材料缺陷、设备核对、独立数量待核及原图原文：%+v", result)
	}
}

// TestTopologyAssetPairSurvivesMissingComparison 用途 验证跨材料缺项时不丢已核验的单件图文。
// 参数 t 为构造拓扑双证与尚未完成的跨材料比对的测试上下文。
// 返回值 无。
func TestTopologyAssetPairSurvivesMissingComparison(t *testing.T) {
	doc, image := topologyRefocusInput()
	observed := imageObservationSource(doc, image, 0, visualObservation{
		Status: topologyObserved, Value: "图中标有核心交换机。",
	})
	written := doc.evidenceAt("第 8 段", "网络拓扑描述标有核心交换机。")
	finding := reviewFinding{Kind: "checked", Code: "R02", Field: topologyAssetIdentityField,
		Subject: "核心交换机", Text: "核心交换机的图文名称一致。", Evidence: []Evidence{observed.Ref, written}}
	retained := make(map[string]Result)
	ctx := context.WithValue(context.Background(), followupFindingsKey{}, retained)
	paired := mergeFollowupComparisons(ctx, []Result{{RuleID: "assets", Status: "pass",
		Message: finding.Text, Evidence: finding.Evidence, findings: []reviewFinding{finding}}}, nil)
	item := retained["assets"]
	if len(paired) != 0 || item.Status != "manual" || len(item.findings) != 1 ||
		item.findings[0].Subject != finding.Subject || !slices.Contains(item.Evidence, written) {
		t.Fatalf("跨材料覆盖应仍未完成，已成立的设备核对可独立保留：%+v", item)
	}
}

// TestTopologyAssetWireAndSummaryShareOriginalSources 用途 验证实际请求和终审能各自引用原件。
// 参数 t 为构造匹配和非匹配报告范围、模型档位和请求的测试上下文。
// 返回值 无。
func TestTopologyAssetWireAndSummaryShareOriginalSources(t *testing.T) {
	doc, image := topologyRefocusInput()
	doc.ScopeID = "第一个对象"
	const written = "网络拓扑描述列明核心交换机两台、防火墙一台。"
	doc.Lines = []Line{
		{Location: "第 7 段", Text: "网络拓扑描述"},
		{Location: "第 8 段", Text: written},
	}
	other := doc
	other.ScopeID = "第二个对象"
	observed := imageObservationSource(doc, image, 0, visualObservation{
		Status: topologyObserved, Value: "拓扑图明确标有核心交换机 2 台、防火墙 1 台。",
	})
	files := []reviewedDocument{{doc: doc, checks: []Result{{
		RuleID: "assets", Status: "manual", Evidence: []Evidence{observed.Ref},
	}}}, {doc: other}}
	_, inputs := summarySources(files)
	inputs = appendSummaryTopologyAssetSources(files, inputs)
	if !slices.ContainsFunc(inputs, func(source preparedSource) bool {
		return source.Ref.materialKey() == doc.materialKey() && source.Prompt.Text == written
	}) || slices.ContainsFunc(inputs, func(source preparedSource) bool {
		return source.Ref.materialKey() == other.materialKey() && source.Prompt.Text == written
	}) {
		t.Fatal("终审只应补充具备完整原拓扑观察的同范围设备原文")
	}

	original := completionInput{Model: "model", ReasoningEffort: "max", MaxTokens: 1000,
		Messages: []aiMessage{{Role: "system", Content: "现有提示词"}}}
	wire, err := json.Marshal(original)
	if err != nil {
		t.Fatal(err)
	}
	wire, err = applyTopologyAssetFollowup(wire, doc, []Rule{{ID: "assets"}}, inputs)
	if err != nil {
		t.Fatal(err)
	}
	var request completionInput
	if err := json.Unmarshal(wire, &request); err != nil {
		t.Fatal(err)
	}
	prompt, _ := request.Messages[0].Content.(string)
	if !strings.Contains(prompt, "topology_asset_count") || !strings.Contains(prompt, "现有提示词") ||
		request.ReasoningEffort != original.ReasoningEffort || request.MaxTokens != original.MaxTokens ||
		request.Model != original.Model || len(request.Messages) != len(original.Messages) {
		t.Fatalf("拓扑约束应只扩充原有请求提示：%+v", request)
	}
}

// TestTopologyAssetCheckedRejectsUnrelatedDevices 用途 验证同份报告的无关设备不能为另一设备提供核对双证。
// 参数 t 为覆盖同设备、误配、语义无效的泛称三类核验来源的上下文。
// 返回值 无。
func TestTopologyAssetCheckedRejectsUnrelatedDevices(t *testing.T) {
	doc, image := topologyRefocusInput()
	rules := []Rule{{ID: "assets"}}
	for _, tc := range []struct {
		name, subject, visual, written, want string
	}{
		{"同一实际资产名称", "核心交换机", "图中标有核心交换机。", "网络拓扑描述中列有核心交换机。", "checked"},
		{"不相关设备", "核心交换机", "图中标有接入路由器。", "网络拓扑描述列有边界防火墙。", "pending"},
		{"两类设备泛称", "设备", "拓扑设备标注为接入路由器。", "边界防火墙作为出口设备。", "pending"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			observed := imageObservationSource(doc, image, 0,
				visualObservation{Status: topologyObserved, Value: tc.visual})
			written := aiSource(1, doc, "第 8 段")
			written.Prompt.Text = tc.written
			evidence := []aiCitation{{SourceID: observed.Prompt.ID, Quote: tc.visual},
				{SourceID: written.Prompt.ID, Quote: tc.written}}
			raw, err := json.Marshal(map[string]any{
				"comparisons": []aiItem{}, "items": []aiItem{{
					RuleID: "assets", Status: "pass", Message: "已核对设备名称。", Evidence: evidence,
					Findings: []aiFinding{{Kind: "checked", Code: "R02", Field: topologyAssetIdentityField,
						Subject: tc.subject, Text: "拓扑图和正文实填设备名称一致。", Evidence: evidence}},
				}},
			})
			if err != nil {
				t.Fatal(err)
			}
			checks, err := validateFollowupRules(context.Background(), raw,
				[]preparedSource{*observed, written}, false, rules)
			if err != nil {
				t.Fatal(err)
			}
			if len(checks) != 1 || len(checks[0].findings) != 1 ||
				checks[0].findings[0].Kind != tc.want || checks[0].findings[0].Subject != tc.subject {
				t.Fatalf("具体设备必须被两边引文分别锚定，want %s got %+v", tc.want, checks)
			}
			if tc.want == "pending" && checks[0].Status == "pass" {
				t.Fatalf("没有证实的设备对照不能判通过：%+v", checks[0])
			}
		})
	}
}

// TestTopologyAssetUnstructuredClaimDoesNotUseOCRAsProof 用途 验证仅靠 OCR 和正文的旧式结论不会判图文冲突。
// 参数 t 为构造可辨设备文字、局部图像和独立文字缺陷的测试上下文。
// 返回值 无。
func TestTopologyAssetUnstructuredClaimDoesNotUseOCRAsProof(t *testing.T) {
	doc, image := topologyRefocusInput()
	visual := imageObservationSource(doc, image, 0,
		visualObservation{Status: topologyPartial, Value: "图中文字可辨核心交换机。"})
	written := aiSource(1, doc, "第 8 段")
	written.Prompt.Text = "报告网络拓扑描述写有核心交换机。云计算采用情况留空。"
	const claim = "R02 拓扑图与正文的资产名称不一致。"
	const independent = "云计算采用情况留空。"
	for _, tc := range []struct{ message, want string }{
		{claim, "manual"},
		{claim + "\n" + independent, "fail"},
	} {
		result := verifiedAIItem(aiItem{RuleID: "assets", Status: "fail", Message: tc.message,
			Evidence: []aiCitation{{SourceID: visual.Prompt.ID, Quote: visual.Prompt.Text},
				{SourceID: written.Prompt.ID, Quote: written.Prompt.Text}}},
			map[string]preparedSource{visual.Prompt.ID: *visual, written.Prompt.ID: written})
		if result.Status != tc.want || strings.Contains(result.Message, claim) ||
			(tc.want == "fail" && !strings.Contains(result.Message, independent)) ||
			!slices.ContainsFunc(result.findings, func(finding reviewFinding) bool { return finding.Kind == "pending" }) {
			t.Fatalf("图文结论需待核且不能掩盖独立缺陷，want %s got %+v", tc.want, result)
		}
	}
}

// TestTopologyAssetCountUsesComparableValues 用途 验证续审和终审按实际图文数量复算设备结论。
// 参数 t 为使用同报告批准图像和正文引文的测试上下文。
// 返回值 无。
func TestTopologyAssetCountUsesComparableValues(t *testing.T) {
	for _, tc := range []struct {
		name, subject, visual, written string
		claimed, want, kind            string
	}{
		{
			"同值拒绝冲突", "边界防火墙", "图中业务区边界防火墙 2 台。",
			"正文在业务区部署边界防火墙 2 台。", "fail", "manual", "checked",
		},
		{
			"异值拒绝通过", "边界防火墙", "图中业务区边界防火墙 2 台。",
			"正文在业务区部署边界防火墙 3 台。", "pass", "fail", "defect",
		},
		{
			"不同数量记法等价", "边界防火墙", "图中业务区边界防火墙：２台。",
			"业务区部署两台边界防火墙。", "pass", "pass", "checked",
		},
		{
			"不同分区同名不配对", "防火墙", "图中管理区防火墙 2 台。",
			"正文在业务区部署防火墙 3 台。", "fail", "manual", "pending",
		},
		{
			"同页其他分区不补证", "防火墙", "图中业务区路由器 1 台。管理区防火墙 2 台。",
			"正文在业务区部署防火墙 3 台。", "fail", "manual", "pending",
		},
		{
			"同区不同设备组不配对", "防火墙", "图中业务区核心防火墙 2 台。",
			"正文在业务区部署备用防火墙 3 台。", "fail", "manual", "pending",
		},
		{
			"设备编号必须完整", "FW-01", "图中业务区 FW-010 2 台。",
			"正文在业务区部署 FW-01 2 台。", "pass", "manual", "pending",
		},
		{
			"数量缺失不靠图标猜", "防火墙", "图中业务区可见防火墙图标。",
			"正文在业务区部署防火墙 2 台。", "pass", "manual", "pending",
		},
		{
			"数量区间不当成实数", "防火墙", "图中业务区防火墙 2～3 台。",
			"正文在业务区部署防火墙 3 台。", "pass", "manual", "pending",
		},
		{
			"数量单位不混用", "防火墙", "图中业务区防火墙 2 套。",
			"正文在业务区部署防火墙 2 台。", "pass", "manual", "pending",
		},
		{
			"分组数量不当总数", "防火墙", "图中业务区每组部署防火墙 2 台。",
			"正文在业务区部署防火墙共 3 台。", "fail", "manual", "pending",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			checks := topologyAssetCountReplies(t, tc.subject, tc.visual, tc.written, tc.claimed)
			for _, check := range checks {
				if check.Status != tc.want || len(check.findings) != 1 ||
					check.findings[0].Kind != tc.kind {
					t.Fatalf("想要规则 %s、数量项 %s，实际 %+v", tc.want, tc.kind, check)
				}
				finding := check.findings[0]
				if tc.kind != "pending" {
					publishTopologyComparisons(&check)
					if len(check.TopologyComparisons) != 1 || len(finding.Evidence) != 2 ||
						!slices.Equal(check.TopologyComparisons[0].Evidence, finding.Evidence) ||
						finding.Evidence[0].Kind != "image" || finding.Evidence[0].VisualRegionID == "" ||
						finding.Evidence[0].Quote != tc.visual || finding.Evidence[1].Quote != tc.written {
						t.Fatalf("确定的数量判断必须保留双方原件引文：%+v", check)
					}
				}
				confirmed := slices.ContainsFunc(AuditIssues([]Result{check}, nil), func(issue Issue) bool {
					return issue.Field == "topology_asset_count" && issue.Status == "confirmed"
				})
				if confirmed != (tc.kind == "defect") {
					t.Fatalf("数量问题的确认状态与复算结论不一致：%+v", check)
				}
			}
		})
	}
}

// TestTopologyAssetCountLegacyTextRequiresProof 用途 防止旧式图文数量概述绕过逐设备核验。
// 参数 t 为使用批准图像和独立缺陷引文的测试上下文。
// 返回值 无。
func TestTopologyAssetCountLegacyTextRequiresProof(t *testing.T) {
	doc, image := topologyRefocusInput()
	observed := imageObservationSource(doc, image, 0,
		visualObservation{Status: topologyObserved, Value: "业务区防火墙2台。"})
	prose := aiSource(1, doc, "第 8 段")
	prose.Prompt.Text = "网络拓扑描述列有防火墙2台。云计算采用情况未填写。"
	sources := map[string]preparedSource{observed.Prompt.ID: *observed, prose.Prompt.ID: prose}
	const claim = "图文防火墙台数存在差异。"
	const independent = "云计算采用情况未填写。"
	for _, tc := range []struct{ message, status string }{
		{claim, "manual"},
		{claim + "\n" + independent, "fail"},
	} {
		result := verifiedAIItem(aiItem{RuleID: "assets", Status: "fail", Message: tc.message,
			Evidence: []aiCitation{{SourceID: observed.Prompt.ID, Quote: observed.Prompt.Text},
				{SourceID: prose.Prompt.ID, Quote: prose.Prompt.Text}}}, sources)
		if result.Status != tc.status || strings.Contains(result.Message, claim) ||
			(tc.status == "fail" && !strings.Contains(result.Message, independent)) ||
			!slices.ContainsFunc(result.findings, func(item reviewFinding) bool {
				return item.Field == "topology_asset_count" && item.Kind == "pending"
			}) {
			t.Fatalf("旧式数量主张应待核并保留独立问题，实际 %+v", result)
		}
	}
}

// topologyAssetCountReplies 用途 构造数量模型回包，并经过正式的续审与终审校验。
// 参数 t 为测试上下文，subject、visual、written 为设备及两边引文，claimed 为模型结论。
// 返回值 续审与终审分别核验后的资产规则。
func topologyAssetCountReplies(t *testing.T, subject, visual, written, claimed string) []Result {
	t.Helper()
	doc, image := topologyRefocusInput()
	observed := imageObservationSource(doc, image, 0,
		visualObservation{Status: topologyObserved, Value: visual})
	writtenSource := aiSource(1, doc, "第 8 段")
	writtenSource.Prompt.Text = written
	sources := []preparedSource{*observed, writtenSource}
	citations := []aiCitation{{SourceID: observed.Prompt.ID, Quote: visual},
		{SourceID: writtenSource.Prompt.ID, Quote: written}}
	kind, message := "checked", "拓扑图和正文所示设备数量一致。"
	if claimed == "fail" {
		kind, message = "defect", "拓扑图和正文所示设备数量不一致。"
	}
	raw, err := json.Marshal(map[string]any{"comparisons": []aiItem{}, "items": []aiItem{{
		RuleID: "assets", Status: claimed, Message: message, Evidence: citations,
		Findings: []aiFinding{{Kind: kind, Code: "R02", Field: "topology_asset_count",
			Subject: subject, Place: "业务区", Text: message, Evidence: citations}},
	}}})
	if err != nil {
		t.Fatal(err)
	}
	rules := []Rule{{ID: "assets"}}
	followup, err := validateFollowupRules(context.Background(), raw, sources, false, rules)
	if err != nil || len(followup) != 1 {
		t.Fatalf("无法获得单项续审结论：%+v，%v", followup, err)
	}
	summary, err := validateSummaryItems(raw, sources, rules)
	if err != nil || len(summary) != 1 {
		t.Fatalf("无法获得单项终审结论：%+v，%v", summary, err)
	}
	return []Result{followup[0], summary[0]}
}
