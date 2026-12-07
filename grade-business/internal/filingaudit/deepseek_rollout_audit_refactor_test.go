package filingaudit

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestAuditRefactorSemanticRolloutDefaults 用途 验证服务默认启用语义包，显式配置优先。
// 参数 t 为当前测试上下文。
// 返回值 无。
func TestAuditRefactorSemanticRolloutDefaults(t *testing.T) {
	t.Chdir(t.TempDir())
	path := filepath.Join(t.TempDir(), "provider.json")
	for _, tc := range []struct {
		content string
		want    bool
	}{
		{"", true},
		{`{}`, true},
		{`{"semantic_section_bundles":true}`, true},
		{`{"semantic_section_bundles":false}`, false},
	} {
		configPath := ""
		if tc.content != "" {
			configPath = path
			if err := os.WriteFile(path, []byte(tc.content), 0600); err != nil {
				t.Fatal(err)
			}
		}
		model, err := LoadDeepSeek(configPath, "synthetic-fixture-key")
		if err != nil || model.WithDefaultSemanticBundles().SemanticBundlesEnabled() != tc.want {
			t.Fatalf("严格通道配置=%q，预期启用=%v，错误=%v", tc.content, tc.want, err)
		}
	}
	var disabled *DeepSeek
	if disabled.WithDefaultSemanticBundles().SemanticBundlesEnabled() {
		t.Fatal("未配置模型时不得启用严格通道")
	}
}

// TestAuditRefactorSemanticSummaryJSONMode 用途 验证终审 JSON 请求符合提供方格式约束。
// 参数 t 为使用回环模型的测试上下文。
// 返回值 无。
func TestAuditRefactorSemanticSummaryJSONMode(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request completionInput
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Errorf("解码终审请求：%v", err)
			http.Error(w, "invalid request", http.StatusBadRequest)
			return
		}
		if request.ResponseFormat["type"] != "json_object" || len(request.Messages) == 0 {
			http.Error(w, "missing JSON mode", http.StatusBadRequest)
			return
		}
		prompt, _ := request.Messages[0].Content.(string)
		if !strings.Contains(strings.ToLower(prompt), "json") {
			http.Error(w, "JSON mode requires JSON in the prompt", http.StatusBadRequest)
			return
		}
		raw := `{"missing_legal_elements":[],"objective_conflicts":[]}`
		_, _ = io.WriteString(w, `{"choices":[{"finish_reason":"stop","message":{"content":`+
			string(mustPhase3JSON(t, raw))+`}}]}`)
	}))
	defer server.Close()

	d := newDeepSeek(defaultDeepSeekConfig(), "test-key")
	d.endpoint, d.client = server.URL, server.Client()
	if err := d.confirmSemanticSummary(t.Context(), []reviewedDocument{{semanticOwner: "甲"}},
		Unit{}, nil); err != nil {
		t.Fatalf("严格终审 JSON 请求未获接受：%v", err)
	}
}
