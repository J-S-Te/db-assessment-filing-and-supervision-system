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
