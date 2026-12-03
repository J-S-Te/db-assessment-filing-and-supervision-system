package filingaudit

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

// TestBoundedSummaryInitialOutputBudget 用途 验证只给默认 max 等级终审组增加首发生成余量。
// 参数 t 提供回环模型替身及不同输出上限配置。
// 返回值 无，通过实际发出的请求核对规则、证据、档位和额度。
func TestBoundedSummaryInitialOutputBudget(t *testing.T) {
	protection := auditRuleGroups[2].selectedRules()
	business := auditRuleGroups[1].selectedRules()
	const input = `{"sources":[{"id":"R1","text":"最终保护等级第二级"}]}`
	for _, fixture := range []struct {
		name      string
		rules     []Rule
		effort    string
		configCap int
		retryCap  int
		wantCap   int
	}{
		{"默认等级组", protection, "max", 0, 0, 32768},
		{"显式终审额度", protection, "max", 16384, 0, 16384},
		{"适用的重试上限", protection, "max", 0, 24576, 24576},
		{"原推理档位高", protection, "high", 0, 0, 16384},
		{"其他规则组", business, "max", 0, 0, 16384},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			requests := make(chan completionInput, 1)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var request completionInput
				if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
					t.Errorf("解析终审模型请求：%v", err)
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				select {
				case requests <- request:
					writeScopedFixture(w, fixture.rules, false)
				default:
					t.Error("得到完整结论后仍发起额外请求")
					w.WriteHeader(http.StatusBadRequest)
				}
			}))
			defer server.Close()

			config := defaultDeepSeekConfig()
			config.ReasoningEffort = fixture.effort
			config.SummaryMaxTokens = fixture.configCap
			config.RetryMaxTokens = fixture.retryCap
			model := newDeepSeek(config, "fixture-only")
			model.endpoint = server.URL
			results, err := model.requestBoundedSummaryGroup(t.Context(), []byte(input),
				nil, fixture.rules, t.Name(), nil)
			if err != nil || len(results) != len(fixture.rules) {
				t.Fatalf("终审结论未通过原有范围校验：%v，%v", results, err)
			}
			request := <-requests
			wantTier := model.reasoningForRules(SummarizingReview, fixture.rules)
			if request.MaxTokens != fixture.wantCap || request.ReasoningEffort != wantTier ||
				len(request.Messages) != 2 || request.Messages[1].Content != input {
				t.Fatalf("实际首发额度 %d，期望 %d，实际档位 %s，期望 %s，证据载荷 %v",
					request.MaxTokens, fixture.wantCap, request.ReasoningEffort, wantTier, request.Messages[1].Content)
			}
		})
	}
}
