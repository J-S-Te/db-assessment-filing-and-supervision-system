package filingaudit

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestModelCallContentRecordsRedactedPhysicalExchange 用途 验证一次实发请求及截断前的真实回包可追溯。
// 参数 t 为使用合成文本和本地 HTTP 模型替身的测试上下文。
// 返回值 无。
func TestModelCallContentRecordsRedactedPhysicalExchange(t *testing.T) {
	const key = "fixture-sensitive-key"
	const response = "部分回包 13800138000 " + key
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{
			map[string]any{"finish_reason": "length", "message": map[string]string{
				"content": response, "reasoning_content": "隐藏推理",
			}},
		}})
	}))
	defer server.Close()
	model := newDeepSeek(defaultDeepSeekConfig(), key)
	model.endpoint = server.URL
	wire := []byte(`{"messages":[{"role":"system","content":"实际系统提示"},{"role":"user","content":[{"type":"text","text":"材料片段 13800138000"},{"type":"image_url","image_url":{"url":"data:image/png;base64,binary-image"}}]}]}`)
	var recorded Usage
	ctx := WithUsageObserver(t.Context(), func(_ context.Context, usage Usage) { recorded = usage })
	_, err := model.complete(withUsageStage(ctx, ReviewingMaterials), wire, nil)
	if err == nil || recorded.Outcome != "incomplete_response" {
		t.Fatalf("应保留未完整回包及原校验结果：%v / %s", err, recorded.Outcome)
	}
	encoded, err := json.Marshal(recorded.Content)
	if err != nil {
		t.Fatal(err)
	}
	wireView := string(encoded)
	for _, wanted := range []string{"实际系统提示", "材料片段 138****8000", "部分回包 138****8000", `"imagesOmitted":true`} {
		if !strings.Contains(wireView, wanted) {
			t.Errorf("记录缺少 %q：%s", wanted, wireView)
		}
	}
	for _, forbidden := range []string{key, "13800138000", "binary-image", "隐藏推理"} {
		if strings.Contains(wireView, forbidden) {
			t.Errorf("调用记录泄露了不应保存的内容")
		}
	}
}
