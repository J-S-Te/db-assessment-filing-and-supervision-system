package filingaudit

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
)

// TestTruncatedSummaryResumesUnfinishedRules 用途 验证终审截断后逐条续审并复用已核验项。
// 参数 t 提供合成终审输入、模型替身和检查点。
// 返回值 无。
func TestTruncatedSummaryResumesUnfinishedRules(t *testing.T) {
	group := auditRuleGroups[0]
	group.rules = []string{"object_number", "classification_date", "responsible_person"}
	rules := group.selectedRules()
	var mu sync.Mutex
	var requests []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var wire completionInput
		var input summaryInput
		if err := json.NewDecoder(r.Body).Decode(&wire); err != nil || len(wire.Messages) != 2 {
			t.Error("无法读取模型请求", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		content, _ := wire.Messages[1].Content.(string)
		if err := json.Unmarshal([]byte(content), &input); err != nil {
			t.Error(err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		var ids []string
		for _, rule := range input.Rules {
			ids = append(ids, rule.ID)
		}
		mu.Lock()
		requests = append(requests, strings.Join(ids, ","))
		number := len(requests)
		mu.Unlock()

		reason := "stop"
		var body string
		switch {
		case len(ids) > 1:
			reason = "length"
			body = `{"items":[{"ruleId":"object_number","status":"pass","message":"编号一致",` +
				`"evidence":[{"sourceId":"s1"}]},` +
				`{"ruleId":"classification_date","status":"pass","message":"日期一致",` +
				`"evidence":[{"sourceId":"unknown"}]},{"ruleId":"responsible_`
		case number == 2:
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		default:
			raw, _ := json.Marshal(map[string][]aiItem{"items": {
				{RuleID: ids[0], Status: "manual", Message: "请核实原件"},
			}})
			body = string(raw)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{
			"finish_reason": reason, "message": map[string]string{"content": body},
		}}})
	}))
	defer server.Close()

	store := memoryReviewCheckpoints{results: make(map[string]BatchResult)}
	source := preparedSource{
		Prompt: promptSource{ID: "s1", RuleID: "object_number", Text: "定级对象编号：A01"},
		Ref:    Evidence{FileName: "备案表.docx", Location: "表一", Quote: "定级对象编号：A01"},
	}
	review := boundedSummaryGroup{group: group, scope: "test-summary", store: store,
		sources: []preparedSource{source}}
	first := newDeepSeek(defaultDeepSeekConfig(), "fixture-key")
	first.endpoint = server.URL
	results, err := first.summarizeBoundedGroup(t.Context(), review, rules, make(map[string]Result))
	if !errors.Is(err, modelUnavailable) || len(results) != 1 || results[0].RuleID != "object_number" ||
		results[0].Status != "pass" || len(results[0].Evidence) != 1 {
		t.Fatalf("截断时应仅保留通过原文校验的完整项：%+v，%v", results, err)
	}

	restarted := newDeepSeek(defaultDeepSeekConfig(), "fixture-key")
	restarted.endpoint = server.URL
	results, err = restarted.summarizeBoundedGroup(t.Context(), review, rules, make(map[string]Result))
	if err != nil || len(results) != 3 || results[0].Status != "pass" || results[1].Status != "manual" {
		t.Fatalf("续跑应复用编号结论并完成两项：%+v，%v", results, err)
	}
	mu.Lock()
	defer mu.Unlock()
	want := []string{"object_number,classification_date,responsible_person", "classification_date",
		"classification_date", "responsible_person"}
	if !slices.Equal(requests, want) {
		t.Fatalf("模型调用范围 %v，期望 %v", requests, want)
	}
}
