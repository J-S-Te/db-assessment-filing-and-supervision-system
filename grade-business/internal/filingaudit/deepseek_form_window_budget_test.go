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

// TestFilingFormWindowHeavyGroupAvoidsReasoningOnlyResend 用途 验证备案表的两个原文分段在实测输出范围内无需整组重发。
// 参数 t 为回环模型、原文及检查点的测试上下文。
// 返回值 无。
func TestFilingFormWindowHeavyGroupAvoidsReasoningOnlyResend(t *testing.T) {
	// 第一窗采用有效答复的实测用量，第二窗复现超过旧额度的最小边界。
	for index, scenario := range []struct {
		threshold, sourceCount, firstParagraph int
	}{{22126, 321, 2}, {20481, 150, 323}} {
		t.Run(fmt.Sprintf("原文窗口%d", index+1), func(t *testing.T) {
			doc, meta := windowGroupResumeMaterial()
			doc.Lines = make([]Line, scenario.sourceCount)
			for index := range doc.Lines {
				doc.Lines[index] = Line{
					Location: fmt.Sprintf("第 %d 段", scenario.firstParagraph+index),
					Text:     fmt.Sprintf("附栏内容 %d", scenario.firstParagraph+index),
				}
			}
			doc.Lines[0].Text = "承载业务：电子档案管理"
			meta.Number, meta.First, meta.Last = index+1, doc.Lines[0].Location, doc.Lines[len(doc.Lines)-1].Location
			sources, shortened := prepareAISources(doc)
			if shortened || len(sources) != scenario.sourceCount {
				t.Fatalf("合成备案表分段应保留 %d 条可引用依据，实际 %d 条，裁剪 %t", scenario.sourceCount, len(sources), shortened)
			}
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
				if heavy && request.Tokens < scenario.threshold {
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
					!slices.ContainsFunc(result.Checks, func(check Result) bool {
						return check.RuleID == "business_description" && check.Status == "pass" &&
							slices.ContainsFunc(check.Evidence, func(ref Evidence) bool {
								return ref.AttachmentID == doc.AttachmentID && ref.ScopeID == doc.ScopeID &&
									ref.Location == meta.First && ref.Quote == "电子档案管理"
							})
					}) {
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
