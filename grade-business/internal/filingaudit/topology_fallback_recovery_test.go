package filingaudit

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

// TestComparisonFallbackPreservesPartialTopology 用途 验证跨材料补审失败后仍保留已取得的拓扑观察。
// 参数 t 为回环模型替身和两份合成材料的测试上下文。
// 返回值 无。
func TestComparisonFallbackPreservesPartialTopology(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(writeTopologyFallbackResponse))
	t.Cleanup(server.Close)
	model := newDeepSeek(defaultDeepSeekConfig(), "fixture-key")
	model.endpoint = server.URL + "/chat/completions"

	const location = "第 3 段 · 内嵌图像 topology.png"
	docs := checkpointDocuments()[:2]
	reportDoc := &docs[1]
	reportDoc.Lines = append(reportDoc.Lines, Line{
		Location: "第 3 段", Text: "R02 网络拓扑图", TopologyImages: []string{"topology.png"},
	})
	reportDoc.Images = []Image{{
		Approved: true, RuleID: "assets", Question: "核对拓扑",
		Location: location + " · 批准区域 1", MIME: "image/png", Data: []byte("approved-crop"),
	}}
	reportDoc.LocalTopologyText = []TopologyText{{Location: location, Text: "核心区"}}

	batch, err := model.AssessBatch(t.Context(), docs, Unit{}, nil)
	if !errors.Is(err, modelIncomplete) {
		t.Fatalf("应走跨材料补审耗尽的回退路径：%v", err)
	}
	AppendLocalTopologyEvidence(batch.Checks, docs)
	index := slices.IndexFunc(batch.Checks, func(check Result) bool { return check.RuleID == "assets" })
	if index < 0 {
		t.Fatal("回退结果缺少资产规则")
	}
	assets := batch.Checks[index]
	kept := slices.ContainsFunc(assets.Evidence, func(ref Evidence) bool {
		return ref.Kind == "image_location" && ref.Location == reportDoc.Images[0].Location &&
			strings.Contains(ref.Quote, "核心区与接入区相连") && strings.Contains(ref.Quote, "接入交换区")
	})
	if assets.TopologyStatus != "partial" || assets.Status != "manual" || !kept {
		t.Fatalf("应保留部分可读的连线、OCR 标签和原图位置，端点仍待核实：%+v", assets)
	}
}

// writeTopologyFallbackResponse 用途 模拟合法的局部视觉与无法补齐的跨材料响应。
// 参数 w、r 为回环模型响应及阶段请求。
// 返回值 无。
func writeTopologyFallbackResponse(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/v1/tools/ocr" {
		fmt.Fprint(w, `{"object":"ocr.result","page_count":1,"pages":[{"index":0,"text":"接入交换区","finish_reason":"stop"}]}`)
		return
	}
	body, err := io.ReadAll(r.Body)
	if err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	switch {
	case bytes.Contains(body, []byte("data:image/png;base64,")):
		fmt.Fprint(w, `{"choices":[{"finish_reason":"stop","message":{"content":"{\"status\":\"partial\",\"value\":\"核心区与接入区相连，设备端点不可辨\"}"}}]}`)
	case bytes.Contains(body, []byte(`\"stage\":\"cross_check\"`)):
		fmt.Fprint(w, `{"choices":[{"finish_reason":"stop","message":{"content":"{\"items\":[],\"comparisons\":[]}"}}]}`)
	default:
		writeScopedFixture(w, Rules(), false)
	}
}
