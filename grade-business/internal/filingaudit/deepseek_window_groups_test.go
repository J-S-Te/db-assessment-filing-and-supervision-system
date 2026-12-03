package filingaudit

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestWideDocumentWindowReviewsDisjointRulesWithExistingSlots 用途 验证宽窗口并发补审时保持原审核条件。
// 参数 t 用于合成原件、回环模型及请求对比。
// 返回值 无。
func TestWideDocumentWindowReviewsDisjointRulesWithExistingSlots(t *testing.T) {
	doc := auditFixture(form, "合成备案表.doc", "承载业务：电子档案管理", "运行地点：合成测试区域")
	doc.Lines[0].Location = "第 5 段"
	doc.Lines[1].Location = "第 6 段"
	window := reviewWindow{
		Number: 1, Total: 2, First: "第 5 段", Last: "第 6 段", Table: 1,
		TableContext: []tableContextCell{{Column: 1, ColumnSpan: 2, Text: "项目与填报值"}},
	}
	sources, _ := prepareAISources(doc)
	record := windowCallRecord{rules: make(map[string]int), ready: make(chan struct{})}
	catalog := make(map[string]Rule)
	for _, rule := range Rules() {
		catalog[rule.ID] = rule
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			Budget   int    `json:"max_tokens"`
			Effort   string `json:"reasoning_effort"`
			Messages []struct{ Content json.RawMessage }
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil || len(request.Messages) != 2 {
			t.Errorf("无法读取补审请求：%v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		payload := readWindowCoverageFixture(t, request.Messages[1].Content)
		if request.Budget != wantFullFormWindowTestBudget(payload.Rules) || request.Effort != "high" {
			t.Errorf("宽窗口首发应使用适度额度和原档位：额度 %d，档位 %q", request.Budget, request.Effort)
		}
		if !reflect.DeepEqual(payload.Window, &window) ||
			!reflect.DeepEqual(payload.Sources, sourcePrompts(sources)) {
			t.Error("子请求改变了原窗口首尾、表头语境或可引用原文")
		}
		containsProtection := false
		for _, rule := range payload.Rules {
			if rule != catalog[rule.ID] {
				t.Errorf("规则目录内容发生变化：%s", rule.ID)
			}
			containsProtection = containsProtection || rule.ID == "protection_level"
		}
		record.start(payload.Rules)
		defer record.end()
		if len(payload.Rules) >= 8 || containsProtection && request.Budget < 18000 {
			_, _ = fmt.Fprint(w, `{"choices":[{"finish_reason":"length","message":{"content":""}}]}`)
			return
		}
		if strings.Contains(string(request.Messages[0].Content), "沿用现有 11 项 JSON") {
			t.Error("子请求不应要求返回 11 项 JSON")
		}
		if strings.Count(string(request.Messages[0].Content), conciseOutputPrompt) != 1 {
			t.Error("提额的首发子请求应携带一份已有的精简输出要求")
		}
		select {
		case <-record.ready:
			writeWindowCoverageFixture(w, payload)
		case <-r.Context().Done():
		}
	}))
	defer server.Close()
	config := defaultDeepSeekConfig()
	config.DocumentReasoningEffort = "max"
	model := newDeepSeek(config, "fixture-key")
	model.endpoint = server.URL
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	result, incomplete, err := model.assessDocumentWindow(
		ctx, doc, doc.Lines, window, Unit{}, nil, make(documentWindowCoverage),
	)
	if err != nil || incomplete || !reusableRuleChecks(result.Checks, Rules()) {
		t.Errorf("两个子请求合并后应覆盖 11 项：收到 %d，未完成 %t，错误 %v",
			len(result.Checks), incomplete, err)
	}
	record.lock.Lock()
	defer record.lock.Unlock()
	if record.calls != 2 || record.peak != 2 {
		t.Errorf("预期两个同时在途的请求，实际请求 %d，峰值 %d", record.calls, record.peak)
	}
	for _, rule := range Rules() {
		if record.rules[rule.ID] != 1 {
			t.Errorf("规则 %s 应仅发送一次，实际 %d 次", rule.ID, record.rules[rule.ID])
		}
	}
}

type windowCallRecord struct {
	lock                sync.Mutex
	calls, active, peak int
	rules               map[string]int
	ready               chan struct{}
}

// start 用途 记录回环模型收到的规则和同时在途请求，并释放并发门闩。
// 参数 rules 是当前原文补审请求所含的规则。
// 返回值 无。
func (record *windowCallRecord) start(rules []Rule) {
	record.lock.Lock()
	defer record.lock.Unlock()
	record.calls++
	record.active++
	if record.active > record.peak {
		record.peak = record.active
		if record.peak == 2 {
			close(record.ready)
		}
	}
	for _, rule := range rules {
		record.rules[rule.ID]++
	}
}

// end 用途 记录一个回环请求已返回，减少同时在途的数量。
// 参数 无。
// 返回值 无。
func (record *windowCallRecord) end() {
	record.lock.Lock()
	defer record.lock.Unlock()
	record.active--
}
