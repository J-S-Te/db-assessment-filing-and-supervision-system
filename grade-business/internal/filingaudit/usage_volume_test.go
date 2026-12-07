package filingaudit

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// TestUsageTraceRecordsInputVolume 用途 验证实际输入只记录字节数和本轮证据来源数量。
// 参数 t 为合成请求测试上下文。
// 返回值 无。
func TestUsageTraceRecordsInputVolume(t *testing.T) {
	const system = "合成指令"
	const prior = "不能记入计量的历史正文"
	const payload = `{"ruleGroup":"dates","rules":[{"ruleId":"classification_date"}],"sources":[{"sourceId":"a","text":"合成证据一"},{"sourceId":"b","text":"合成证据二"}]}`
	wire, err := json.Marshal(completionInput{Messages: []aiMessage{
		{Role: "system", Content: system},
		{Role: "assistant", Content: prior},
		{Role: "user", Content: []aiContent{{Type: "text", Text: payload}}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	trace := modelCallTrace(t.Context(), wire, ComparingMaterials, time.Now())
	usage := Usage{Trace: trace}
	usage.readCounts(json.RawMessage(`{"prompt_tokens":100,"completion_tokens":20,"completion_tokens_details":{"reasoning_tokens":0}}`))
	encoded, err := json.Marshal(trace)
	if err != nil {
		t.Fatal(err)
	}
	var stored struct {
		TextInputBytes, EvidenceSourceCount int
		ReasoningReported                   bool
	}
	if err := json.Unmarshal(encoded, &stored); err != nil {
		t.Fatal(err)
	}
	if stored.TextInputBytes != len(system)+len(prior)+len(payload) ||
		stored.EvidenceSourceCount != 2 || !stored.ReasoningReported || usage.CacheReported {
		t.Fatalf("应记录正文体积、两条来源和明确的零推理，缓存保持未知：%+v", stored)
	}
	if bytes.Contains(encoded, []byte(prior)) || bytes.Contains(encoded, []byte("合成证据一")) {
		t.Fatal("计量不应保留材料原文")
	}
}

// TestUsageTraceCountsVisualInputs 用途 验证视觉计量只记录单图数量及原有摘要。
// 参数 t 为合成图像测试上下文。
// 返回值 无。
func TestUsageTraceCountsVisualInputs(t *testing.T) {
	const privateImage = "合成图像字节"
	ctx := withUsageImage(t.Context(), Image{RuleID: "assets", Data: []byte(privateImage)}, "topology-ocr")
	trace := modelCallTrace(ctx, nil, ObservingImages, time.Now())
	encoded, err := json.Marshal(trace)
	if err != nil {
		t.Fatal(err)
	}
	var stored struct {
		ImageCount     int
		TextInputBytes *int
	}
	if err := json.Unmarshal(encoded, &stored); err != nil {
		t.Fatal(err)
	}
	if stored.ImageCount != 1 || stored.TextInputBytes != nil ||
		bytes.Contains(encoded, []byte(privateImage)) {
		t.Fatalf("视觉调用仅统计图像计数：%+v", stored)
	}
}

// TestUsageTraceMeasuresObjectNameRepairReduction 用途 量化定向纠错实发前后的输入体积。
// 参数 t 为只使用合成原文及回环模型替身的测试上下文。
// 返回值 无。
func TestUsageTraceMeasuresObjectNameRepairReduction(t *testing.T) {
	var sources []preparedSource
	for i := range 10 {
		sources = append(sources, preparedSource{Prompt: promptSource{
			ID: fmt.Sprintf("S%d", i+1), Text: "不含业务数据的合成来源",
		}})
	}
	payload, err := json.Marshal(reviewFollowup{Stage: "cross_check",
		Rules: []Rule{{ID: SystemInformationRuleID}}, Sources: sourcePrompts(sources)})
	if err != nil {
		t.Fatal(err)
	}
	wire, err := json.Marshal(completionInput{MaxTokens: 1024, Messages: []aiMessage{
		{Role: "system", Content: "合成审核"},
		{Role: "user", Content: "合成前序原文和完整引文"},
		{Role: "assistant", Content: "合成前序审核输出"},
		{Role: "user", Content: string(payload)},
	}})
	if err != nil {
		t.Fatal(err)
	}
	focused := focusedEvidenceRepairWire(wire, sources[:2], objectNameRepairPrompt, SystemInformationRuleID, "")
	if len(focused) == 0 {
		t.Fatal("定向纠错没有生成有效请求")
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `{"choices":[{"finish_reason":"stop","message":{"content":"{}"}}]}`)
	}))
	t.Cleanup(server.Close)
	model := newDeepSeek(defaultDeepSeekConfig(), "fixture-key")
	model.endpoint = server.URL
	var traces []*ModelCallTrace
	ctx := WithUsageObserver(withUsageStage(t.Context(), ComparingMaterials), func(_ context.Context, usage Usage) {
		traces = append(traces, usage.Trace)
	})
	for _, body := range [][]byte{wire, focused} {
		if _, err := model.complete(ctx, body, nil); err != nil {
			t.Fatal(err)
		}
	}
	if len(traces) != 2 {
		t.Fatalf("应记录两次实际 HTTP 调用，实际 %d", len(traces))
	}
	initial, repaired := traces[0], traces[1]
	if initial.EvidenceSourceCount == nil || *initial.EvidenceSourceCount != 10 ||
		repaired.EvidenceSourceCount == nil || *repaired.EvidenceSourceCount != 2 ||
		initial.TextInputBytes == nil || repaired.TextInputBytes == nil ||
		*repaired.TextInputBytes >= *initial.TextInputBytes {
		t.Fatalf("实际调用应从十条证据收敛到两条并缩小正文输入：初审 %+v，纠错 %+v", initial, repaired)
	}
	t.Logf("合成回环实发来源 %d→%d，文字 UTF-8 字节 %d→%d",
		*initial.EvidenceSourceCount, *repaired.EvidenceSourceCount, *initial.TextInputBytes, *repaired.TextInputBytes)
}
