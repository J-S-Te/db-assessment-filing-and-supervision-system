package filingaudit

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
)

// TestVisualCorrectionReplacesOriginalInstructions 用途 验证纠错只替换系统提示且保留同一张批准图。
// 参数 t 为合成图像、回环模型和用量断言的测试上下文。
// 返回值 无。
func TestVisualCorrectionReplacesOriginalInstructions(t *testing.T) {
	const firstPrompt = "仅用于首轮的长提示标记"
	var requests []completionInput
	var requestsMu sync.Mutex
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request completionInput
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Errorf("无法解码合成图像请求：%v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		requestsMu.Lock()
		requests = append(requests, request)
		attempt := len(requests)
		requestsMu.Unlock()
		body := `{"status":"readable","value":"正文标记"}`
		if attempt == 2 {
			body = `{"status":"observed","value":"经本轮观察的可见信息"}`
		}
		fmt.Fprint(w, visualCompletionFixture(body))
	}))
	t.Cleanup(server.Close)
	model := newDeepSeek(defaultDeepSeekConfig(), "fixture-key")
	model.endpoint = server.URL
	var usages []Usage
	ctx := WithUsageObserver(t.Context(), func(_ context.Context, usage Usage) {
		usages = append(usages, usage)
	})
	image := Image{Approved: true, RuleID: "seals", Question: "核对局部签章",
		MIME: "image/png", Data: []byte("fixture-approved-crop")}
	observation, err := model.readVisualValue(ctx, image, nil, firstPrompt)
	requestsMu.Lock()
	defer requestsMu.Unlock()
	if err != nil || observation.Status != topologyObserved || len(requests) != 2 || len(usages) != 2 {
		t.Fatalf("纠错应返回完整观察及两次回执：%+v，%v，调用 %d 次", observation, err, len(requests))
	}
	first, corrected := requests[0], requests[1]
	prompt, _ := corrected.Messages[0].Content.(string)
	if strings.Contains(prompt, firstPrompt) || !strings.Contains(prompt, "校正图像响应") ||
		!reflect.DeepEqual(first.Messages[1:], corrected.Messages[1:]) ||
		first.Model != corrected.Model || first.ReasoningEffort != corrected.ReasoningEffort ||
		first.MaxTokens != corrected.MaxTokens || !reflect.DeepEqual(first.ResponseFormat, corrected.ResponseFormat) {
		t.Fatal("纠错只能替换视觉系统提示，批准图像、事项和模型请求参数应保持一致")
	}
	if firstReason := visualTraceReason(t, usages[0]); firstReason != "visual_status_invalid" ||
		visualTraceReason(t, usages[1]) != "" || usages[1].Trace.RetryReason != "format" {
		t.Fatalf("应区分首次状态错误和纠错成功：首次 %q，第二次 %+v", firstReason, usages[1])
	}
}

// TestVisualInvalidResponsesRecordSpecificReasons 用途 验证外层协议、图像正文格式和取证语义错误分别计量。
// 参数 t 为回环模型和脱敏失败回执的测试上下文。
// 返回值 无。
func TestVisualInvalidResponsesRecordSpecificReasons(t *testing.T) {
	for _, scenario := range []struct{ name, body, reason, validation string }{
		{"外层非法", `{"choices":`, "response_envelope_invalid", ""},
		{"回包项缺失", `{"choices":[]}`, "response_choice_invalid", ""},
		{"正文为空", visualCompletionFixture("  "), "visual_content_empty", "invalid"},
		{"正文不是对象", visualCompletionFixture("[]"), "visual_json_object_required", "invalid"},
		{"正文 JSON 损坏", visualCompletionFixture(`{"status":`), "visual_json_invalid", "invalid"},
		{"状态未提供", visualCompletionFixture(`{"value":"正文标记"}`), "visual_status_missing", "invalid"},
		{"类型不匹配", visualCompletionFixture(`{"status":"partial","value":["正文标记"]}`),
			"visual_value_type_invalid", "invalid"},
		{"有结论无内容", visualCompletionFixture(`{"status":"observed","value":"   "}`),
			"visual_value_required", "invalid"},
		{"不可读仍附内容", visualCompletionFixture(`{"status":"unreadable","value":"正文标记"}`),
			"visual_value_unexpected", "invalid"},
		{"观察过长", visualCompletionFixture(`{"status":"observed","value":"` + strings.Repeat("字", 181) + `"}`),
			"visual_value_too_long", "invalid"},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = io.WriteString(w, scenario.body)
			}))
			t.Cleanup(server.Close)
			model := newDeepSeek(defaultDeepSeekConfig(), "fixture-key")
			model.endpoint = server.URL
			var usages []Usage
			ctx := WithUsageObserver(t.Context(), func(_ context.Context, usage Usage) {
				usages = append(usages, usage)
			})
			image := Image{Approved: true, RuleID: "seals", MIME: "image/png", Data: []byte("fixture-approved-crop")}
			_, err := model.readVisualValue(ctx, image, nil, visualPrompt)
			if !errors.Is(err, modelInvalid) || len(usages) != 2 {
				t.Fatalf("两次非法回包应维持失败和固定纠错次数：%v，调用 %d 次", err, len(usages))
			}
			for _, usage := range usages {
				if reason := visualTraceReason(t, usage); reason != scenario.reason || usage.Validation != scenario.validation {
					t.Errorf("失败子类与既有校验状态不符：%q / %q", reason, usage.Validation)
				}
			}
		})
	}
}

// TestPartialVisualCheckpointCannotReplaceCompleteObservation 用途 验证同一区域已有完整证据时只保留更充分的结论。
// 参数 t 为独立检查点和图像位置的测试上下文。
// 返回值 无。
func TestPartialVisualCheckpointCannotReplaceCompleteObservation(t *testing.T) {
	doc, image := topologyRefocusInput()
	key := "current-crop"
	store := memoryReviewCheckpoints{results: make(map[string]BatchResult)}
	complete := imageObservationSource(doc, image, 0, visualObservation{
		Status: topologyObserved, Value: "可确认的设备与连接",
	})
	partial := imageObservationSource(doc, image, 0, visualObservation{
		Status: topologyPartial, Value: "只看见设备标记",
	})
	if err := saveVisualObservation(t.Context(), store, key, complete, topologyFocusFinished); err != nil {
		t.Fatal(err)
	}
	if err := saveVisualObservation(t.Context(), store, key, partial, topologyFocusPending); err != nil {
		t.Fatal(err)
	}
	got, err := loadVisualObservation(t.Context(), store, key)
	if err != nil || got == nil || got.Status != topologyObserved || got.Value != complete.Ref.Quote {
		t.Fatalf("同一个裁切的完整观察不能被局部线索覆盖：%+v，%v", got, err)
	}
	const otherKey = "another-crop"
	image.Location, image.Data = "第 12 段", []byte("fixture-other-crop")
	other := imageObservationSource(doc, image, 0, visualObservation{
		Status: topologyPartial, Value: "只看到另一处标记",
	})
	if err := saveVisualObservation(t.Context(), store, otherKey, other, topologyFocusPending); err != nil {
		t.Fatal(err)
	}
	got, err = loadVisualObservation(t.Context(), store, otherKey)
	if err != nil || got == nil || got.Status != topologyPartial || got.Value != other.Ref.Quote {
		t.Fatalf("不同裁切只能使用其自身的观察：%+v，%v", got, err)
	}
}

// visualCompletionFixture 用途 构造供应商外层协议有效的合成视觉回包。
// 参数 content 为此次拟返回的正文。
// 返回值 保留正文原样的 HTTP 响应字符串。
func visualCompletionFixture(content string) string {
	return fmt.Sprintf(`{"choices":[{"finish_reason":"stop","message":{"content":%q}}]}`, content)
}

// visualTraceReason 用途 按持久化的 JSON 形式读取失败分类并拒绝记录原文。
// 参数 t、usage 为测试上下文及一次调用回执。
// 返回值 持久化的视觉校验子类，成功时为空。
func visualTraceReason(t *testing.T, usage Usage) string {
	t.Helper()
	encoded, err := json.Marshal(usage.Trace)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encoded), "正文标记") || strings.Contains(string(encoded), "fixture-approved-crop") {
		t.Fatal("图像回执元数据不能含材料原文或原图")
	}
	var trace map[string]any
	if err := json.Unmarshal(encoded, &trace); err != nil {
		t.Fatal(err)
	}
	reason, _ := trace["validationReason"].(string)
	return reason
}
