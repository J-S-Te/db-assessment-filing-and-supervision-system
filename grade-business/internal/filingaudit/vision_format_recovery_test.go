package filingaudit

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

// TestVisualFormatCorrectionKeepsImageAndEffort 验证单图格式纠正使用原图和原推理档位。
// 参数 t 提供合成图片、回环模型及断言。
// 返回值 无。
func TestVisualFormatCorrectionKeepsImageAndEffort(t *testing.T) {
	var requests []completionInput
	var requestsLock sync.Mutex
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request completionInput
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Errorf("无法解析图像请求: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		requestsLock.Lock()
		requests = append(requests, request)
		count := len(requests)
		requestsLock.Unlock()
		content := `{"status":"readable","observation":"两个资产"}`
		prompt, _ := request.Messages[0].Content.(string)
		if count > 1 && strings.Contains(prompt, "校正图像响应") {
			content = `{"status":"observed","value":"业务区标注两台防火墙"}`
		}
		result := map[string]any{"choices": []any{map[string]any{
			"finish_reason": "stop", "message": map[string]string{"content": content},
		}}}
		if err := json.NewEncoder(w).Encode(result); err != nil {
			t.Errorf("无法写入模型替身响应: %v", err)
		}
	}))
	defer server.Close()
	model := newDeepSeek(defaultDeepSeekConfig(), "fixture-key")
	model.endpoint = server.URL
	image := Image{Approved: true, RuleID: "assets", MIME: "image/png",
		Question: "按原图核对资产数量和分区", Data: []byte("synthetic-topology")}
	observation, err := model.readVisualValue(t.Context(), image, nil, visualPrompt)
	if err != nil || observation.Status != topologyObserved || observation.Value != "业务区标注两台防火墙" {
		t.Fatalf("图像格式纠正未返回合法观察: %+v, %v", observation, err)
	}

	requestsLock.Lock()
	defer requestsLock.Unlock()
	if len(requests) != 2 ||
		!reflect.DeepEqual(requests[0].Messages[1], requests[1].Messages[1]) ||
		requests[0].ReasoningEffort != requests[1].ReasoningEffort ||
		requests[0].MaxTokens != requests[1].MaxTokens {
		t.Fatalf("纠正必须在相同推理档位下仅重试原图一次，共收到 %d 次", len(requests))
	}
}

// TestInvalidTopologyResponseFallsBackToApprovedOCR 验证 OCR 有线索而定焦仍失败时只保留人工线索。
// 参数 t 提供回环模型、图像观察和 OCR 合成响应。
// 返回值 无。
func TestInvalidTopologyResponseFallsBackToApprovedOCR(t *testing.T) {
	for _, scenario := range []struct{ name, labels string }{
		{name: "有可读标签", labels: "核心交换机、业务区"},
		{name: "没有可读标签"},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			const crop = "approved-topology-crop"
			var attempts, ocrCalls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/v1/tools/ocr" {
					attempts.Add(1)
					_, _ = io.WriteString(w, `{"choices":[{"finish_reason":"stop","message":{"content":"{\"status\":\"readable\",\"observation\":\"不合法的字段\"}"}}]}`)
					return
				}
				ocrCalls.Add(1)
				file, _, err := r.FormFile("file")
				if err != nil || attempts.Load() != 2 || r.FormValue("purpose") != "text_recognition" {
					t.Errorf("OCR 应在两轮图像校验都失败后读取相同区域：%v", err)
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				defer file.Close()
				data, err := io.ReadAll(file)
				if err != nil || string(data) != crop {
					t.Errorf("OCR 图片内容与批准区域不同：%v", err)
				}
				_, _ = fmt.Fprintf(w, `{"object":"ocr.result","page_count":1,"pages":[{"index":0,"text":%q,"finish_reason":"stop"}]}`, scenario.labels)
			}))
			defer server.Close()
			model := newDeepSeek(defaultDeepSeekConfig(), "fixture-key")
			model.endpoint = server.URL + "/chat/completions"
			doc := Document{Kind: report, AttachmentID: "approved-report", FileName: "合成报告.docx"}
			image := Image{Approved: true, RuleID: "assets", Topology: true, Location: "第 11 段 · 批准区域",
				MIME: "image/png", Data: []byte(crop)}
			store := memoryReviewCheckpoints{results: make(map[string]BatchResult)}
			progress := func(string) error { return nil }
			observations, state, err := model.observeImages(t.Context(), doc, []Image{image}, store, progress)
			if ocrCalls.Load() != 1 {
				t.Fatalf("两次图像格式错误后应补读原图一次，OCR %d，错误 %v", ocrCalls.Load(), err)
			}
			if scenario.labels == "" {
				var gaps *imageObservationGaps
				if state != topologyFailed || len(observations) != 0 || attempts.Load() != 2 ||
					len(store.results) != 0 || !errors.As(err, &gaps) || len(gaps.failures) != 1 ||
					!errors.Is(gaps.failures[0].reason, modelInvalid) || gaps.failures[0].location != image.Location {
					t.Fatalf("补读无文字时保留该图的技术缺项：%s，%+v，%v", state, observations, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("保留了可复查的 OCR 线索，应按局部可读处理：%v", err)
			}
			if attempts.Load() != 3 || len(store.results) != 1 {
				t.Fatalf("有 OCR 线索后只补一次视觉并保存人工线索：视觉 %d，缓存 %d", attempts.Load(), len(store.results))
			}
			if state != topologyPartial || len(observations) != 1 || observations[0].Ref.Kind != "image_location" ||
				observations[0].Ref.Location != image.Location || !strings.Contains(observations[0].Ref.Quote, scenario.labels) {
				t.Fatalf("补读标签只应形成局部文字及原图位置：%s，%+v", state, observations)
			}
			if hasVisualEvidence(doc, image.Location, "assets", []Result{{
				RuleID: "assets", TopologyStatus: state, Evidence: []Evidence{observations[0].Ref},
			}}) {
				t.Fatal("OCR 文字不得单独证明已完成拓扑核验")
			}
			resumed, resumeState, err := model.observeImages(t.Context(), doc, []Image{image}, store, progress)
			if err != nil || resumeState != topologyPartial || !reflect.DeepEqual(resumed, observations) ||
				attempts.Load() != 3 || ocrCalls.Load() != 1 {
				t.Fatalf("再次领取应复用待核线索，保持人工，且不重发模型：%s，%+v，%v", resumeState, resumed, err)
			}
		})
	}
}

// TestUnreadableVisualReceiptIsReused 用途 验证有效的不可读回执与响应失败分开，且跨续审复用原图观察。
// 参数 t 提供回环模型和合成图像。
// 返回值 无。
func TestUnreadableVisualReceiptIsReused(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		switch calls.Load() {
		case 1:
			_, _ = fmt.Fprintf(w, `{"choices":[{"finish_reason":"stop","message":{"content":%q}}]}`,
				`{"status":"unreadable","value":""}`)
		case 2:
			w.WriteHeader(http.StatusServiceUnavailable)
		default:
			_, _ = fmt.Fprintf(w, `{"choices":[{"finish_reason":"stop","message":{"content":%q}}]}`,
				`{"status":"observed","value":"可见系统图例"}`)
		}
	}))
	t.Cleanup(server.Close)
	model := newDeepSeek(defaultDeepSeekConfig(), "fixture-key")
	model.endpoint = server.URL
	doc := Document{Kind: report, AttachmentID: "approved-report", FileName: "合成报告.docx"}
	images := []Image{
		{Approved: true, RuleID: "assets", Location: "第 2 段 · 合成图一", MIME: "image/png", Data: []byte("first")},
		{Approved: true, RuleID: "assets", Location: "第 3 段 · 合成图二", MIME: "image/png", Data: []byte("second")},
	}
	store := memoryReviewCheckpoints{results: map[string]BatchResult{}}
	progress := func(string) error { return nil }

	first, _, err := model.observeImages(t.Context(), doc, images, store, progress)
	batch := BatchResult{}
	cause := recordImageObservationGaps(&batch, doc, err)
	if len(first) != 0 || cause != nil || !IsRetryableReviewGap(batch.RecoverableReviewGap()) ||
		batch.Coverage == nil || len(batch.Coverage.Gaps) != 1 ||
		batch.Coverage.Gaps[0].Location != images[1].Location {
		t.Fatalf("仅第二张图的服务故障应进入补审：%+v，%+v，%v", first, batch, err)
	}
	second, _, err := model.observeImages(t.Context(), doc, images, store, progress)
	if err != nil || calls.Load() != 3 || len(second) != 1 || second[0].Ref.Location != images[1].Location {
		t.Fatalf("续审应复用第一张的不可读回执，仅请求第二张：调用 %d，%+v，%v", calls.Load(), second, err)
	}
}
