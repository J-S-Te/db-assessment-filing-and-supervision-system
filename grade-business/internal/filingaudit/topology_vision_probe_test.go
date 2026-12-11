package filingaudit

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

// TestVerifySyntheticTopologyVision 用途 验证服务器冒烟走真实图文请求和证据验收流程。
// 参数 t 为回环替身和合成图文测试上下文。
// 返回值 无，图中编号出现在文本输入、未核验或发送多次请求时失败。
func TestVerifySyntheticTopologyVision(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		body, err := io.ReadAll(r.Body)
		if err != nil || !bytes.Contains(body, []byte("data:image/png;base64,")) ||
			!bytes.Contains(body, []byte("fixture-vision")) || bytes.Contains(body, []byte("FW-8264")) {
			t.Error("应通过现有视觉端点发送合成图片，正文不得包含图中的设备编号")
		}
		receipt := `{"devices":[{"name":"边界防火墙 FW-8264","diagram_quote":"边界防火墙 FW-8264"}],
"items":[{"dimension":"boundary","status":"match","observed":"两区由边界防火墙隔离","citation":{"sourceId":"R02-3","quote":"边界防火墙隔离业务区和安全管理区。"}}]}`
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{
			"message": map[string]string{"content": receipt}, "finish_reason": "stop",
		}}})
	}))
	defer server.Close()
	model := newDeepSeek(DeepSeekConfig{Model: "deepseek-flash", VisionModel: "fixture-vision",
		IncludeImages: true, TimeoutSeconds: 2}, "fixture-key").WithDefaultSemanticBundles()
	model.endpoint = server.URL
	if err := model.VerifySyntheticTopologyVision(t.Context()); err != nil || calls.Load() != 1 {
		t.Fatalf("应验证本次合成原图和正文，调用 %d 次，错误 %v", calls.Load(), err)
	}
	model.config.VisionModel = "off"
	if err := model.VerifySyntheticTopologyVision(t.Context()); err == nil ||
		!strings.Contains(err.Error(), "禁用") || calls.Load() != 1 {
		t.Fatalf("视觉停用不得发请求，调用 %d 次，错误 %v", calls.Load(), err)
	}
}
