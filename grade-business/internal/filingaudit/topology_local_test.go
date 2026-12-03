package filingaudit

import (
	"slices"
	"strings"
	"testing"
)

// TestAppendLocalTopologyFailurePreservesScopedVisualConclusion 验证本机失败说明不会降低已证实的视觉结论。
// 参数 t 为同一原件、不同审核范围的结果测试。
// 返回值 无。
func TestAppendLocalTopologyFailurePreservesScopedVisualConclusion(t *testing.T) {
	const location = "第 9 段 · 内嵌图像 topology.png"
	const failure = "本机拓扑 OCR 执行失败"
	doc := Document{AttachmentID: "original", FileName: "材料.docx", Kind: report, ScopeID: report,
		LocalTopologyText: []TopologyText{{Location: location, Failure: failure}}}
	other := Evidence{AttachmentID: doc.AttachmentID, FileName: doc.FileName, ScopeID: form,
		Location: location, Kind: "image_location", Quote: "备案表图片"}
	for _, observed := range []bool{false, true} {
		check := Result{RuleID: "assets", Status: "pass", Evidence: []Evidence{other}}
		if observed {
			check.TopologyStatus = topologyObserved
		}
		results := []Result{check}
		AppendLocalTopologyEvidence(results, []Document{doc})
		actual := results[0]
		if got := slices.ContainsFunc(actual.Evidence, func(ref Evidence) bool {
			return ref.ScopeID == report && ref.Location == location && ref.Kind == "image_location" &&
				strings.Contains(ref.Quote, failure)
		}); !got || !slices.Contains(actual.Evidence, other) {
			t.Errorf("应保留报告范围的失败位置及备案表自身证据，视觉已核验 %t：%+v", observed, actual)
		}
		if observed && (actual.Status != "pass" || actual.TopologyStatus != topologyObserved) {
			t.Errorf("本机失败不能覆盖已取得的视觉结论：%+v", actual)
		}
		if !observed && (actual.Status != "manual" || actual.TopologyStatus != topologyPending) {
			t.Errorf("图像已定位但未取得核验结果，应待查原件：%+v", actual)
		}
	}
}

// TestTopologyStatusTracksOnlyNamesAndCounts 用途 验证只看得到资产名称和数量时可完成图像核验。
// 参数 t 为同附件可读观察、OCR 线索和待核图像的测试上下文。
// 返回值 无。
func TestTopologyStatusTracksOnlyNamesAndCounts(t *testing.T) {
	file, _ := topologyStaleReviewFixture()
	doc := file.doc
	const diagram = "核心交换机 2 台"
	observed := imageObservationSource(doc, doc.Images[0], 0,
		visualObservation{Status: topologyObserved, Value: diagram})
	checks := attachTopologyReview(doc, []Result{{RuleID: "assets", Status: "pass", Message: diagram}},
		[]preparedSource{*observed}, topologyObserved)
	AppendLocalTopologyEvidence(checks, []Document{doc})
	if checks[0].TopologyStatus != topologyObserved || checks[0].Status != "pass" ||
		!slices.Contains(checks[0].Evidence, observed.Ref) {
		t.Fatalf("资产名称和数量已可核验，无其他图文范围要求：%+v", checks[0])
	}
	for _, state := range []string{topologyPending, topologyPartial} {
		message := topologyStatusText(state)
		if !strings.Contains(message, "资产名称和数量") || strings.Contains(message, "边界") ||
			strings.Contains(message, "连线") || !topologyStatusLine(doc.FileName+" · "+message) {
			t.Errorf("拓扑状态说明超出资产核验范围：%s", message)
		}
	}
	for _, saved := range []string{
		"拓扑图已定位，待送检，请核对当前附件版本的批准区域和裁切配置。",
		"拓扑图已送检，部分内容可读，未读清的节点、连线或边界需人工图文对照。",
	} {
		if !topologyStatusLine(doc.FileName + " · " + saved) {
			t.Errorf("历史图像摘要应继续被识别而不成为单独待办：%s", saved)
		}
	}
}
