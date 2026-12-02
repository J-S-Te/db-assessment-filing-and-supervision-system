package filingaudit

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
)

// TestOCRFallbackDoesNotCompleteFollowupCheckpoint 验证后续同一材料仍核验批准图像。
// 参数 t 为回环模型、批准合成图像和同一续审检查点的测试上下文。
// 返回值 无。
func TestOCRFallbackDoesNotCompleteFollowupCheckpoint(t *testing.T) {
	fixture := newOCRContinuationFixture(t)
	docs := checkpointDocuments()
	file := reviewedDocument{doc: docs[1]}
	image := Image{Approved: true, Topology: true, RuleID: "assets", Location: "第 11 段 · 批准区域",
		MIME: "image/png", Data: []byte("approved-topology")}
	file.doc.Images = []Image{image}
	forms := []reviewedDocument{{doc: docs[0]}}
	store := memoryReviewCheckpoints{results: make(map[string]BatchResult)}
	progress := func(string) error { return nil }

	first, err := fixture.model.followupDocument(t.Context(), file, forms, Unit{}, store, progress)
	if err != nil || fixture.images.Load() != 2 || fixture.ocr.Load() != 1 || fixture.text.Load() != 1 {
		t.Fatalf("首次应在两次图像格式失败后补读并继续文字审核：视觉 %d，OCR %d，续审 %d，错误 %v",
			fixture.images.Load(), fixture.ocr.Load(), fixture.text.Load(), err)
	}
	assertContinuationObservation(t, first, image.Location, topologyPartial, "image_location", "核心交换机")

	second, err := fixture.model.followupDocument(t.Context(), file, forms, Unit{}, store, progress)
	if err != nil || fixture.images.Load() != 3 || fixture.ocr.Load() != 1 || fixture.text.Load() != 2 {
		t.Fatalf("再次领取应重新观察图像并续审：视觉 %d，OCR %d，续审 %d，错误 %v",
			fixture.images.Load(), fixture.ocr.Load(), fixture.text.Load(), err)
	}
	assertContinuationObservation(t, second, image.Location, topologyObserved, "image", "连接业务区")
}

type ocrContinuationFixture struct {
	model             *DeepSeek
	images, ocr, text atomic.Int32
}

// newOCRContinuationFixture 模拟首次图像格式错误、OCR 补读及再次观察成功。
// 参数 t 为回环服务和自动清理的测试上下文。
// 返回值 带模型和调用计数的回环夹具。
func newOCRContinuationFixture(t *testing.T) *ocrContinuationFixture {
	t.Helper()
	fixture := &ocrContinuationFixture{model: newDeepSeek(defaultDeepSeekConfig(), "fixture-key")}
	server := httptest.NewServer(http.HandlerFunc(fixture.reply))
	t.Cleanup(server.Close)
	fixture.model.endpoint = server.URL + "/chat/completions"
	return fixture
}

// reply 调度合成图像理解、OCR 和对应的跨材料续审响应。
// 参数 w、r 分别为回环模型的响应和当前请求。
// 返回值 无。
func (fixture *ocrContinuationFixture) reply(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/v1/tools/ocr" {
		fixture.ocr.Add(1)
		_, _ = io.WriteString(w, `{"object":"ocr.result","page_count":1,"pages":[`+
			`{"index":0,"text":"核心交换机","finish_reason":"stop"}]}`)
		return
	}
	raw, err := io.ReadAll(r.Body)
	if err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	switch {
	case bytes.Contains(raw, []byte("data:image/png;base64,")):
		content := `\"status\":\"readable\",\"observation\":\"字段不合法\"`
		if fixture.images.Add(1) > 2 {
			content = `\"status\":\"observed\",\"value\":\"边界设备连接业务区\"`
		}
		_, _ = io.WriteString(w, `{"choices":[{"finish_reason":"stop","message":{"content":"{`+
			content+`}"}}]}`)
	case bytes.Contains(raw, []byte(`\"stage\":\"cross_check\"`)):
		fixture.text.Add(1)
		writeScopedFixture(w, Rules(), true)
	default:
		w.WriteHeader(http.StatusBadRequest)
	}
}

// assertContinuationObservation 核对资产规则的观察性质、可定位出处和实际可读内容。
// 参数 t、checks、location、status、kind、quote 为测试上下文、核验项和观察预期。
// 返回值 无。
func assertContinuationObservation(t *testing.T, checks []Result, location, status, kind, quote string) {
	t.Helper()
	index := slices.IndexFunc(checks, func(check Result) bool { return check.RuleID == "assets" })
	if index < 0 || checks[index].TopologyStatus != status ||
		!slices.ContainsFunc(checks[index].Evidence, func(ref Evidence) bool {
			return ref.Kind == kind && ref.Location == location && strings.Contains(ref.Quote, quote)
		}) {
		t.Fatalf("资产规则没有保留 %s 对应的 %s 图像依据：%+v", status, kind, checks)
	}
}
