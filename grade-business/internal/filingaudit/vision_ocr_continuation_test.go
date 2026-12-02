package filingaudit

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

// TestTopologyFormatFailureRefocusesWithinFollowup 用途 验证有 OCR 线索时当次审核重取视觉观察。
// 参数 t 为回环模型、批准合成图像和同一续审检查点的测试上下文。
// 返回值 无。
func TestTopologyFormatFailureRefocusesWithinFollowup(t *testing.T) {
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
	if err != nil || fixture.images.Load() != 3 || fixture.ocr.Load() != 1 || fixture.text.Load() != 1 {
		t.Fatalf("首次应在两次图像格式失败后补读并定焦一次再继续文字审核：视觉 %d，OCR %d，续审 %d，错误 %v",
			fixture.images.Load(), fixture.ocr.Load(), fixture.text.Load(), err)
	}
	assertContinuationObservation(t, first, image.Location, topologyObserved, "image", "连接业务区")
	fixture.assertFocusKeptRequest(t)

	second, err := fixture.model.followupDocument(t.Context(), file, forms, Unit{}, store, progress)
	if err != nil || fixture.images.Load() != 3 || fixture.ocr.Load() != 1 || fixture.text.Load() != 1 {
		t.Fatalf("再次领取应复用视觉和文字核验：视觉 %d，OCR %d，续审 %d，错误 %v",
			fixture.images.Load(), fixture.ocr.Load(), fixture.text.Load(), err)
	}
	assertContinuationObservation(t, second, image.Location, topologyObserved, "image", "连接业务区")
}

// TestOCRFallbackDoesNotCompleteFollowupCheckpoint 用途 验证保存的 OCR 线索仍保留人工待核状态。
// 参数 t 为视觉定焦失败及再次领取的测试上下文。
// 返回值 无。
func TestOCRFallbackDoesNotCompleteFollowupCheckpoint(t *testing.T) {
	fixture := newOCRContinuationFixture(t)
	fixture.refocusFails.Store(true)
	docs := checkpointDocuments()
	file := reviewedDocument{doc: docs[1]}
	image := Image{Approved: true, Topology: true, RuleID: "assets", Location: "第 11 段 · 批准区域",
		MIME: "image/png", Data: []byte("approved-topology")}
	file.doc.Images = []Image{image}
	forms := []reviewedDocument{{doc: docs[0]}}
	store := memoryReviewCheckpoints{results: make(map[string]BatchResult)}
	for range 2 {
		checks, err := fixture.model.followupDocument(t.Context(), file, forms, Unit{}, store, func(string) error { return nil })
		if err != nil {
			t.Fatalf("应保留图像待核线索并继续文字审核：%v", err)
		}
		assertContinuationObservation(t, checks, image.Location, topologyPartial, "image_location", "核心交换机")
	}
	if fixture.images.Load() != 3 || fixture.ocr.Load() != 1 || fixture.text.Load() != 1 {
		t.Fatalf("应复用待核线索和已核验的文字，视觉 %d，OCR %d，续审 %d",
			fixture.images.Load(), fixture.ocr.Load(), fixture.text.Load())
	}
	for _, saved := range store.results {
		if len(saved.Checks) != len(Rules()) {
			continue
		}
		if slices.ContainsFunc(saved.Checks, func(check Result) bool {
			return check.RuleID == "assets" && check.TopologyStatus == topologyPartial
		}) {
			t.Fatal("OCR 线索只能以待核证据保存，不能写入整份续审检查点")
		}
	}
}

type ocrContinuationFixture struct {
	model             *DeepSeek
	images, ocr, text atomic.Int32
	mu                sync.Mutex
	visualRequests    []completionInput
	refocusFails      atomic.Bool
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

// reply 用途 调度合成图像理解、OCR 和对应的跨材料续审响应。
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
		count := fixture.images.Add(1)
		var input completionInput
		if err := json.Unmarshal(raw, &input); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		fixture.mu.Lock()
		fixture.visualRequests = append(fixture.visualRequests, input)
		fixture.mu.Unlock()
		if count > 2 && !fixture.refocusFails.Load() {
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

// assertFocusKeptRequest 用途为验证格式兜底的定焦仍使用首次视觉请求的原图和推理配置。
// 参数 t 为测试断言上下文。
// 返回值 无。
func (fixture *ocrContinuationFixture) assertFocusKeptRequest(t *testing.T) {
	t.Helper()
	fixture.mu.Lock()
	defer fixture.mu.Unlock()
	if len(fixture.visualRequests) != 3 {
		t.Fatalf("应收到三个视觉请求，实际 %d", len(fixture.visualRequests))
	}
	first, focused := fixture.visualRequests[0], fixture.visualRequests[2]
	if !reflect.DeepEqual(first.Messages[1], focused.Messages[1]) || first.Model != focused.Model ||
		first.ReasoningEffort != focused.ReasoningEffort || first.MaxTokens != focused.MaxTokens {
		t.Fatal("定焦必须使用同一张原图、同一模型、档位及预算")
	}
	prompt, _ := focused.Messages[0].Content.(string)
	if !strings.Contains(prompt, `"status"`) || !strings.Contains(prompt, `"value"`) ||
		strings.Contains(prompt, "核心交换机") || strings.Contains(prompt, "备案证明") ||
		strings.Contains(prompt, "校正图像响应") {
		t.Fatal("独立定焦仅应要求拓扑 JSON，不携带 OCR 推测、其他核验类型或旧纠正说明")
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
