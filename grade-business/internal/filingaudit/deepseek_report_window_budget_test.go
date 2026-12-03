package filingaudit

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"sync"
	"testing"
)

// TestReportWindowHeavyGroupAvoidsReasoningOnlyResend 用途 验证两段定级报告在实测输出范围内无需整组重发。
// 参数 t 为回环模型、原文及检查点的测试上下文。
// 返回值 无。
func TestReportWindowHeavyGroupAvoidsReasoningOnlyResend(t *testing.T) {
	// 第一窗采用有效答复的实测用量，第二窗复现超过旧额度的最小边界。
	thresholds := []int{22126, 20481}
	for index, threshold := range thresholds {
		t.Run(fmt.Sprintf("原文窗口%d", index+1), func(t *testing.T) {
			doc, meta := windowGroupResumeMaterial()
			doc.Kind, doc.FileName = report, "合成定级报告.doc"
			meta.Number = index + 1
			sources, _ := prepareAISources(doc)
			var lock sync.Mutex
			var heavyBudgets, otherBudgets []int
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var request struct {
					Tokens   int    `json:"max_tokens"`
					Effort   string `json:"reasoning_effort"`
					Messages []struct{ Content json.RawMessage }
				}
				if err := json.NewDecoder(r.Body).Decode(&request); err != nil || len(request.Messages) != 2 {
					t.Errorf("无法读取范围请求：%v", err)
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				input := readWindowCoverageFixture(t, request.Messages[1].Content)
				if request.Effort != "high" || !reflect.DeepEqual(input.Window, &meta) ||
					!reflect.DeepEqual(input.Sources, sourcePrompts(sources)) {
					t.Errorf("请求改动了原有档位、原文或定位：档位 %s，窗口 %+v", request.Effort, input.Window)
				}
				heavy := slices.ContainsFunc(input.Rules, func(rule Rule) bool {
					return rule.ID == "business_description"
				})
				lock.Lock()
				if heavy {
					heavyBudgets = append(heavyBudgets, request.Tokens)
				} else {
					otherBudgets = append(otherBudgets, request.Tokens)
				}
				lock.Unlock()
				if heavy && request.Tokens < threshold {
					_, _ = fmt.Fprintf(w, `{"choices":[{"finish_reason":"length","message":{"content":"","reasoning_content":"用尽推理额度"}}],
						"usage":{"prompt_tokens":100,"completion_tokens":%d,"completion_tokens_details":{"reasoning_tokens":%d}}}`,
						request.Tokens, request.Tokens)
					return
				}
				writeWindowCoverageFixture(w, input)
			}))
			defer server.Close()
			config := defaultDeepSeekConfig()
			config.DocumentReasoningEffort = "max"
			config.maxTokensExplicit = true
			model := newDeepSeek(config, "fixture-key")
			model.endpoint = server.URL
			store := memoryReviewCheckpoints{results: make(map[string]BatchResult)}
			for attempt := range 2 {
				result, incomplete, err := model.assessDocumentWindow(
					t.Context(), doc, doc.Lines, meta, Unit{}, store, make(documentWindowCoverage),
				)
				if err != nil || incomplete || !reusableRuleChecks(result.Checks, Rules()) ||
					!slices.ContainsFunc(result.Checks, windowBusinessResultHasEvidence) {
					t.Fatalf("第 %d 次必须保留 11 条规则和业务原文引文：结果 %+v，错误 %v", attempt+1, result.Checks, err)
				}
			}
			lock.Lock()
			defer lock.Unlock()
			if !slices.Equal(heavyBudgets, []int{24576}) || !slices.Equal(otherBudgets, []int{20480}) {
				t.Errorf("五规则组应首发成功、另一组额度应照旧：五规则组 %v，另一组 %v", heavyBudgets, otherBudgets)
			}
		})
	}
}
