package filingaudit

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestDeepSeekProductionStageDefaults 用途 验证语义包与质量复核使用生产默认思考配置。
// 参数 t 为 Go 测试环境。
// 返回值 无。
func TestDeepSeekProductionStageDefaults(t *testing.T) {
	type stageWire struct {
		Effort   string `json:"reasoning_effort"`
		Thinking struct {
			Type string `json:"type"`
		} `json:"thinking"`
		Messages []aiMessage `json:"messages"`
	}
	d := newDeepSeek(defaultDeepSeekConfig(), "fake")
	semantic, err := d.semanticJobWire(semanticJob{compact: true, bundle: bundleA}, Unit{})
	if err != nil {
		t.Fatal(err)
	}
	var parsed stageWire
	if err := json.Unmarshal(semantic, &parsed); err != nil ||
		parsed.Thinking.Type != "disabled" || parsed.Effort != "none" {
		t.Errorf("语义包应显式关闭思考，收到 %+v，错误 %v", parsed, err)
	}

	wires := make(chan stageWire, 2)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var wire stageWire
		if json.NewDecoder(r.Body).Decode(&wire) != nil {
			http.Error(w, "bad wire", http.StatusBadRequest)
			return
		}
		wires <- wire
		fmt.Fprint(w, visualCompletionFixture(`{"findings":[]}`))
	}))
	defer server.Close()
	d.endpoint = server.URL
	for _, prefix := range []string{"甲对象摘要", "乙对象摘要"} {
		if _, _, err := d.reviewQualityCall(t.Context(), prefix, "正文", nil, nil); err != nil {
			t.Fatal(err)
		}
	}
	first, second := <-wires, <-wires
	if first.Thinking.Type != "disabled" || first.Effort != "none" {
		t.Errorf("质量复核应显式关闭思考，收到 %+v", first)
	}
	if first.Messages[0].Content != second.Messages[0].Content ||
		!strings.HasPrefix(first.Messages[1].Content.(string), "甲对象摘要") ||
		!strings.HasPrefix(second.Messages[1].Content.(string), "乙对象摘要") {
		t.Fatal("质量复核应使用固定系统前缀，并把变化的对象摘要放在用户消息顶部")
	}
}

// TestSemanticLegacySystemPromptIsStatic 用途 验证兼容协议也不将章节条文混入系统消息。
// 参数 t 为 Go 测试环境。
// 返回值 无。
func TestSemanticLegacySystemPromptIsStatic(t *testing.T) {
	d := newDeepSeek(defaultDeepSeekConfig(), "fake")
	for _, bundle := range []checkpointBundle{bundleB, bundleC} {
		raw, err := d.semanticJobWire(semanticJob{bundle: bundle,
			summary: &semanticObjectSummary{Name: "本案摘要"}}, Unit{})
		if err != nil {
			t.Fatal(err)
		}
		var wire completionInput
		if err := json.Unmarshal(raw, &wire); err != nil {
			t.Fatal(err)
		}
		user := wire.Messages[1].Content.(string)
		if wire.Messages[0].Content != semanticBundlePrompt ||
			!strings.HasPrefix(user, `{"object_summary":`) ||
			!strings.Contains(user, `"section_instructions":`) {
			t.Fatalf("包 %s 应固定系统消息并保留用户消息中的摘要与章节条文", bundle)
		}
	}
}
