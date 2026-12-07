package filingaudit

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

// TestNarrowBoundedSummaryOutputBudget 用途 核验低风险单项首发精简及截断恢复的实际模型请求。
// 参数 t 提供合成证据、本地模型替身和不同的输出额度配置。
// 返回值 无。
func TestNarrowBoundedSummaryOutputBudget(t *testing.T) {
	source := promptSource{ID: "R1", Text: "本次对象编号 2026-001，定级日期 2026-11-09"}
	for _, fixture := range []struct {
		name, config, tier string
		ids                []string
		initial, retry     int
		concise            bool
	}{
		{"对象编号", `{}`, "low", []string{"object_number"}, 8192, 0, true},
		{"日期截断后使用重试额度", `{"retry_max_tokens":24576}`, "low",
			[]string{"classification_date"}, 8192, 24576, true},
		{"同角色名称及名录", `{}`, "low", []string{UnitInformationRuleID}, 12288, 0, true},
		{"图文资产", `{}`, "high", []string{"assets"}, 16384, 0, false},
		{"主管人员和签字图像", `{}`, "low", []string{"responsible_person"}, 16384, 0, false},
		{"身份组多个规则", `{}`, "low", []string{"object_number", "classification_date"}, 16384, 0, false},
		{"显式通用额度等于默认", `{"max_tokens":16384}`, "low",
			[]string{"classification_date"}, 16384, 0, true},
		{"重试额度低于原首发", `{"retry_max_tokens":12288}`, "low",
			[]string{"classification_date"}, 16384, 0, true},
		{"显式终审额度和推理上限", `{"summary_max_tokens":24576,"reasoning_effort":"none"}`, "none",
			[]string{"object_number"}, 24576, 0, true},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			group := ruleGroup{rules: fixture.ids}
			rules := group.selectedRules()
			body, err := json.Marshal(summaryInput{Rules: rules, Sources: []promptSource{source}})
			if err != nil {
				t.Fatal(err)
			}
			config, err := readDeepSeekConfig(strings.NewReader(fixture.config))
			if err != nil {
				t.Fatal(err)
			}
			var calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var request completionInput
				if err := json.NewDecoder(r.Body).Decode(&request); err != nil || len(request.Messages) != 2 {
					t.Errorf("无法读取终审请求和证据：%v", err)
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				call := calls.Add(1)
				want := fixture.initial
				if call > 1 && fixture.retry != 0 {
					want = fixture.retry
				}
				prompt, _ := request.Messages[0].Content.(string)
				promptCount := strings.Count(prompt, conciseOutputPrompt)
				if request.MaxTokens != want || request.ReasoningEffort != fixture.tier ||
					request.Messages[1].Content != string(body) || (promptCount == 1) != fixture.concise || promptCount > 1 {
					t.Errorf("第 %d 次终审实际额度 %d、档位 %s、精简 %t，期望额度 %d、档位 %s、精简 %t，证据 %v",
						call, request.MaxTokens, request.ReasoningEffort, promptCount == 1,
						want, fixture.tier, fixture.concise, request.Messages[1].Content)
				}
				if call == 1 && fixture.retry != 0 {
					_, _ = io.WriteString(w, `{"choices":[{"finish_reason":"length","message":{"content":""}}]}`)
					return
				}
				writeScopedFixture(w, rules, false)
			}))
			defer server.Close()
			model := newDeepSeek(config.DeepSeekConfig, "fixture-only")
			model.endpoint = server.URL
			checks, err := model.requestBoundedSummaryGroup(t.Context(), body, nil, rules, t.Name(), nil)
			wantCalls := int32(1)
			if fixture.retry != 0 {
				wantCalls++
			}
			if err != nil || calls.Load() != wantCalls || len(checks) != len(rules) {
				t.Fatalf("终审请求 %d、应为 %d，结果 %+v，错误 %v", calls.Load(), wantCalls, checks, err)
			}
		})
	}
}

// TestNarrowComparisonOutputBudget 用途 核验跨材料分组只精简当前实际待核的单项请求。
// 参数 t 提供合成报告及跨材料续审载荷。
// 返回值 无。
func TestNarrowComparisonOutputBudget(t *testing.T) {
	const body = `{"sources":[{"id":"C1","text":"本次对象编号 2026-001"}]}`
	for _, fixture := range []struct {
		name      string
		ids       []string
		grouped   bool
		reportCap int
		want      int
		concise   bool
	}{
		{"已收敛到对象编号", []string{"object_number"}, true, 0, 8192, true},
		{"报告专用额度等于默认", []string{"object_number"}, true, 16384, 16384, true},
		{"未分组跨材料", []string{"object_number"}, false, 0, 16384, false},
		{"两个实际待查项", []string{"object_number", UnitInformationRuleID}, true, 0, 16384, false},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			group := ruleGroup{id: "identity", rules: fixture.ids}
			var scope *ruleGroup
			if fixture.grouped {
				scope = &group
			}
			config := defaultDeepSeekConfig()
			config.ReportMaxTokens = fixture.reportCap
			model := newDeepSeek(config, "fixture-only")
			file := reviewedDocument{doc: Document{Kind: report, FileName: "合成报告.docx"}}
			wire, err := model.followupWire(t.Context(), file, scope, group.selectedRules(), Unit{}, nil, false,
				[]byte(body), ComparingMaterials)
			if err != nil {
				t.Fatal(err)
			}
			var request completionInput
			if err := json.Unmarshal(wire, &request); err != nil || len(request.Messages) != 4 {
				t.Fatalf("跨材料请求应保留完整的四条会话消息：%v", err)
			}
			prompt, _ := request.Messages[0].Content.(string)
			if request.MaxTokens != fixture.want || request.ReasoningEffort != "low" ||
				request.Messages[3].Content != body || strings.Contains(prompt, conciseOutputPrompt) != fixture.concise {
				t.Fatalf("实际跨材料额度 %d、档位 %s、精简 %t，证据 %v",
					request.MaxTokens, request.ReasoningEffort, strings.Contains(prompt, conciseOutputPrompt),
					request.Messages[3].Content)
			}
		})
	}
}
