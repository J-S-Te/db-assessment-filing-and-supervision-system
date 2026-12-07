package filingaudit

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
)

// TestTopologyOCRFollowupAddsMissingLabels 用途 验证缺少的原图标签与同报告拓扑描述进入续审。
// 参数 t 为构造不同图像观察和规则范围的测试上下文。
// 返回值 无。
func TestTopologyOCRFollowupAddsMissingLabels(t *testing.T) {
	for _, tc := range []struct {
		name, observation, observationLocation, wantLabel, unwantedLabel string
	}{
		{name: "尚无视觉观察", wantLabel: "USG-6000"},
		{name: "视觉遗漏型号", observation: "核心区部署 FW-01。",
			wantLabel: "USG-6000", unwantedLabel: "FW-01"},
		{name: "视觉遗漏分区", observation: "可见设备 FW-01，型号 USG-6000。",
			wantLabel: "核心区", unwantedLabel: "USG-6000"},
		{name: "同一图的视觉观察齐全", observation: "核心区部署 FW-01，型号 USG-6000。"},
		{name: "型号前缀相同仍需核对", observation: "核心区部署 FW-01，型号 USG-60000。",
			wantLabel: "USG-6000", unwantedLabel: "FW-01"},
		{name: "另一图不抵消本图标签", observation: "核心区部署 FW-01，型号 USG-6000。",
			observationLocation: "第 13 段", wantLabel: "USG-6000"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc, image := topologyOCRFollowupFixture()
			var observations []preparedSource
			if tc.observation != "" {
				if tc.observationLocation != "" {
					image.Location = tc.observationLocation
				}
				observations = append(observations, *imageObservationSource(doc, image, 0,
					visualObservation{Status: topologyObserved, Value: tc.observation}))
			}
			input, sources := comparisonInput(nil, observations, nil, doc, []Rule{{ID: "assets"}}, nil)
			isOCR := func(source promptSource) bool {
				return source.Kind == "image_location" && source.Location == doc.LocalTopologyText[0].Location
			}
			ocr := slices.IndexFunc(input.Sources, isOCR)
			if tc.wantLabel == "" {
				if ocr >= 0 {
					t.Fatalf("完整视觉观察已含各字段，应省略重复 OCR：%+v", input.Sources[ocr])
				}
				return
			}
			if ocr < 0 || !strings.Contains(input.Sources[ocr].Text, tc.wantLabel) {
				t.Fatalf("缺少应随续审请求发送的 OCR 标签 %q：%+v", tc.wantLabel, input.Sources)
			}
			if tc.unwantedLabel != "" && strings.Contains(input.Sources[ocr].Text, tc.unwantedLabel) {
				t.Fatalf("视觉已包含的标签 %q 重复送审：%+v", tc.unwantedLabel, input.Sources[ocr])
			}
			if !slices.ContainsFunc(sources, func(source preparedSource) bool {
				return source.Prompt.ID == input.Sources[ocr].ID && source.Ref.Kind == "image_location" &&
					source.Ref.Location == doc.LocalTopologyText[0].Location &&
					source.Ref.materialKey() == doc.materialKey()
			}) || !slices.ContainsFunc(sources, func(source preparedSource) bool {
				return source.Prompt.Text == doc.Lines[1].Text && source.Ref.Location == doc.Lines[1].Location &&
					source.Ref.materialKey() == doc.materialKey()
			}) {
				t.Fatalf("OCR 标签与报告原文须保留可定位的同范围来源：%+v", sources)
			}
		})
	}
}

// TestTopologyOCRFollowupChangesOnlyBatchFingerprint 用途 验证新标签能绕开旧整批缓存并复用独立单件审核。
// 参数 t 用于核对有效标签及原文的检查点身份。
// 返回值 无。
func TestTopologyOCRFollowupChangesOnlyBatchFingerprint(t *testing.T) {
	doc, _ := topologyOCRFollowupFixture()
	model := newDeepSeek(defaultDeepSeekConfig(), "fixture-key")
	before, docsBefore, err := model.checkpointKeys([]Document{doc}, Unit{})
	if err != nil {
		t.Fatal(err)
	}
	doc.LocalTopologyText = nil
	after, docsAfter, err := model.checkpointKeys([]Document{doc}, Unit{})
	if err != nil {
		t.Fatal(err)
	}
	if before == after || !slices.Equal(docsBefore, docsAfter) {
		t.Fatal("有效拓扑标签应更新整批指纹，同时保留材料独立审核指纹")
	}
}

// TestTopologyOCRFollowupExcludesUnrelatedText 用途 验证续审只取设备和区域的短标签。
// 参数 t 用于核对外送摘录不包含转写内的杂项字句和号码。
// 返回值 无。
func TestTopologyOCRFollowupExcludesUnrelatedText(t *testing.T) {
	doc, _ := topologyOCRFollowupFixture()
	doc.LocalTopologyText[0].Text = "外部说明，联系电话13800138000\nSWT FW-01 核心区"
	sources := topologyOCRSources(doc, nil)
	if len(sources) != 1 || !strings.Contains(sources[0].Prompt.Text, "SWT") ||
		strings.Contains(sources[0].Prompt.Text, "外部说明") || strings.Contains(sources[0].Prompt.Text, "138") {
		t.Fatalf("应提取图上设备简称并丢弃说明和电话号码：%+v", sources)
	}
}

// TestTopologyOCRFollowupDoesNotConfirmWithoutVisualEvidence 用途 验证 OCR 与正文组合只提供待核线索。
// 参数 t 为构造模型误判素材和校验结果的测试上下文。
// 返回值 无。
func TestTopologyOCRFollowupDoesNotConfirmWithoutVisualEvidence(t *testing.T) {
	doc, _ := topologyOCRFollowupFixture()
	rules := []Rule{{ID: "assets"}}
	_, sources := comparisonInput(nil, nil, nil, doc, rules, nil)
	ocr := slices.IndexFunc(sources, func(source preparedSource) bool {
		return source.Ref.Kind == "image_location" && strings.Contains(source.Prompt.Text, "USG-6000")
	})
	written := slices.IndexFunc(sources, func(source preparedSource) bool {
		return source.Ref.Kind == "" && source.Prompt.Text == doc.Lines[1].Text
	})
	if ocr < 0 || written < 0 {
		t.Fatalf("应同时具备图中文字线索和报告原文：%+v", sources)
	}
	citations := []aiCitation{{SourceID: sources[ocr].Prompt.ID, Quote: "FW-01"},
		{SourceID: sources[written].Prompt.ID, Quote: doc.Lines[1].Text}}
	const claim = "FW-01 在拓扑图与报告正文中的型号不一致。"
	raw, err := json.Marshal(map[string]any{"comparisons": []aiItem{}, "items": []aiItem{{
		RuleID: "assets", Status: "fail", Message: claim, Evidence: citations,
		Findings: []aiFinding{{Kind: "defect", Code: "R02", Field: "topology_asset_identity",
			Subject: "FW-01", Text: claim, Evidence: citations}},
	}}})
	if err != nil {
		t.Fatal(err)
	}
	checks, err := validateFollowupRules(t.Context(), raw, sources, false, rules)
	if err != nil {
		t.Fatal(err)
	}
	if len(checks) != 1 || checks[0].Status != "manual" || len(checks[0].findings) != 1 ||
		checks[0].findings[0].Kind != "pending" {
		t.Fatalf("只有 OCR 和正文时，确认缺陷须降为待核：%+v", checks)
	}
	publishTopologyComparisons(&checks[0])
	if len(checks[0].TopologyComparisons) != 1 || !slices.ContainsFunc(checks[0].TopologyComparisons[0].Evidence,
		func(ref Evidence) bool {
			return ref.Location == doc.LocalTopologyText[0].Location && isTopologyOCRHint(ref)
		}) {
		t.Fatalf("待核事项应保留可定位的原图线索：%+v", checks[0].TopologyComparisons)
	}
}

// TestTopologyOCRFollowupSendsTextRequestWithoutVisualInput 用途 验证可定位 OCR 能触发文字续审。
// 参数 t 为使用合成报告及回环模型替身的测试上下文。
// 返回值 无。
func TestTopologyOCRFollowupSendsTextRequestWithoutVisualInput(t *testing.T) {
	doc, _ := topologyOCRFollowupFixture()
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
			return
		}
		request, _ := readGroupFixture(t, raw)
		if len(request.Rules) != 1 || request.Rules[0].ID != "assets" {
			t.Errorf("仅有本机 OCR 标签时应只续审资产项：%+v", request.Rules)
		}
		if !slices.ContainsFunc(request.Sources, func(source promptSource) bool {
			return source.Kind == "image_location" && source.Location == doc.LocalTopologyText[0].Location &&
				strings.Contains(source.Text, "USG-6000")
		}) || !slices.ContainsFunc(request.Sources, func(source promptSource) bool {
			return source.Location == doc.Lines[1].Location && source.Text == doc.Lines[1].Text
		}) {
			t.Errorf("实际文字续审请求缺少图文来源：%+v", request.Sources)
		}
		items := make([]aiItem, 0, len(request.Rules))
		for _, rule := range request.Rules {
			items = append(items, aiItem{RuleID: rule.ID, Status: "manual", Message: "待引用原件核对"})
		}
		payload, err := json.Marshal(map[string]any{"items": items, "comparisons": []aiItem{}})
		if err != nil {
			t.Error(err)
			return
		}
		fmt.Fprintf(w, `{"choices":[{"finish_reason":"stop","message":{"content":%q}}]}`, payload)
	}))
	t.Cleanup(server.Close)
	model := newDeepSeek(defaultDeepSeekConfig(), "fixture-key")
	model.endpoint = server.URL
	file := reviewedDocument{doc: doc}
	_, err := model.followupDocument(t.Context(), file, nil, Unit{}, nil, func(string) error { return nil })
	if err != nil || calls.Load() == 0 {
		t.Fatalf("无视觉输入时应以 OCR 标签和正文发起文字续审，调用 %d 次，错误 %v", calls.Load(), err)
	}
}

// topologyOCRFollowupFixture 用途 生成带独立报告范围、图像位置和模拟标签的材料。
// 参数 无。
// 返回值 具有定位依据的合成报告和拓扑图。
func topologyOCRFollowupFixture() (Document, Image) {
	doc, image := topologyRefocusInput()
	doc.ScopeID = "合订报告中的本系统"
	doc.Lines = []Line{
		{Location: "第 10 段", Text: "网络拓扑描述"},
		{Location: "第 12 段", Text: "核心区部署防火墙 FW-01，型号 USG-6300。"},
	}
	doc.LocalTopologyText = []TopologyText{{Location: image.Location, Text: "FW-01 USG-6000 核心区"}}
	return doc, image
}
