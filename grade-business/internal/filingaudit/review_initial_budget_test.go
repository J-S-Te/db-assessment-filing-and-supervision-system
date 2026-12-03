package filingaudit

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
)

// TestWholeReportInitialOutputBudget 用途 验证已验证收益的旧版报告首请求提额，同时尊重显式额度。
// 参数 t 为回环模型和合成原件的测试上下文。
// 返回值 无。
func TestWholeReportInitialOutputBudget(t *testing.T) {
	for _, scenario := range []struct {
		name, kind, file    string
		reportCap, retryCap int
		want                int
	}{
		{name: "旧版报告适度提额", kind: report, file: "合成件.DOC", want: 24576},
		{name: "新版报告沿用通用额度", kind: report, file: "合成件.docx", want: 16384},
		{name: "报告专用额度优先", kind: report, file: "合成件.doc", reportCap: 20480, want: 20480},
		{name: "受人工配置的重试额度限制", kind: report, file: "合成件.doc", retryCap: 22528, want: 22528},
		{name: "整件备案表沿用通用额度", kind: form, file: "合成件.doc", want: 16384},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			config := defaultDeepSeekConfig()
			config.ReportMaxTokens, config.RetryMaxTokens = scenario.reportCap, scenario.retryCap
			model := newDeepSeek(config, "fixture-key")
			var calls atomic.Int32
			server := newReviewBudgetFixture(t, &calls, scenario.want, len(Rules()), 0)
			defer server.Close()
			model.endpoint = server.URL
			doc := auditFixture(scenario.kind, scenario.file, "定级对象编号：BUDGET-001")
			result, err := model.reviewDocument(t.Context(), doc, Unit{}, false)
			if err != nil || len(result.Checks) != len(Rules()) || calls.Load() != 1 {
				t.Fatalf("首次逐件调用应返回完整结论：结果 %d，请求 %d，错误 %v", len(result.Checks), calls.Load(), err)
			}
		})
	}
}

// TestReviewWindowInitialOutputBudget 用途 验证仅宽窗口首发提额，并保留显式额度和已核验检查点。
// 参数 t 为分块、不同覆盖范围和旧检查点的测试上下文。
// 返回值 无。
func TestReviewWindowInitialOutputBudget(t *testing.T) {
	for _, scenario := range []struct {
		name, kind                     string
		covered, cached                bool
		commonCap, reportCap, retryCap int
		want, heavyWant                int
	}{
		{name: "报告全规则窗口", kind: report, want: 20480},
		{name: "备案表全规则窗口", kind: form, want: 20480, heavyWant: 24576},
		{name: "显式通用额度优先", kind: form, commonCap: 18000, want: 18000},
		{name: "显式报告额度优先", kind: report, reportCap: 17500, want: 17500},
		{name: "等于通用默认值的报告专用额度仍优先", kind: report, reportCap: 16384, want: 16384},
		{name: "受到重试额度限制", kind: report, retryCap: 19200, want: 19200},
		{name: "备案表五规则额外余量仍受重试上限限制", kind: form, retryCap: 22528, want: 20480, heavyWant: 22528},
		{name: "不得降低原通用额度", kind: report, retryCap: 14000, want: 16384},
		{name: "报告已缩小规则范围", kind: report, covered: true, want: 16384},
		{name: "保持旧报告窗口检查点", kind: report, cached: true, want: 16384},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			doc := auditFixture(scenario.kind, "合成窗口.docx", "定级对象编号：BUDGET-002")
			doc.AttachmentID, doc.Lines[0].Location = "budget-window", "第 1 段"
			meta := reviewWindow{Number: 1, Total: 2, First: "第 1 段", Last: "第 1 段"}
			rules := documentRules(doc.Kind)
			coverage := make(documentWindowCoverage)
			if scenario.covered {
				sources, _ := prepareAISources(doc)
				for _, source := range sources {
					key := source.windowCoverageKey()
					for _, rule := range rules[:len(rules)-(minRulesForParallelWindowReview-1)] {
						coverage[key] = append(coverage[key], rule.ID)
					}
				}
				rules = uncoveredWindowRules(coverage, sources, rules)
				if len(rules) != 7 {
					t.Fatalf("测试窗口应只剩 7 项：%d", len(rules))
				}
			}
			expectedCalls, rulesPerRequest := int32(1), len(rules)
			if !scenario.covered {
				expectedCalls, rulesPerRequest = 2, 0
			}
			var calls atomic.Int32
			server := newReviewBudgetFixture(t, &calls, scenario.want, rulesPerRequest, scenario.heavyWant)
			defer server.Close()
			config := defaultDeepSeekConfig()
			if scenario.commonCap != 0 {
				config.MaxTokens = scenario.commonCap
			}
			config.ReportMaxTokens, config.RetryMaxTokens = scenario.reportCap, scenario.retryCap
			model := newDeepSeek(config, "fixture-key")
			model.endpoint = server.URL
			store := memoryReviewCheckpoints{results: make(map[string]BatchResult)}
			if scenario.cached {
				saveLegacyBudgetWindow(t, model, doc, meta, store, rules)
				expectedCalls = 0
			}
			result, truncated, err := model.assessDocumentWindow(t.Context(), doc, doc.Lines, meta, Unit{}, store, coverage)
			if err != nil || truncated || len(result.Checks) != len(rules) || calls.Load() != expectedCalls {
				t.Fatalf("窗口结果 %d，请求 %d，截断 %t，错误 %v", len(result.Checks), calls.Load(), truncated, err)
			}
		})
	}
}

// newReviewBudgetFixture 用途 记录实际送出的推理与额度，然后返回本轮声明的完整规则项。
// 参数 t、calls、wantBudget、wantRules 为测试上下文、调用计数、首次额度及每次规则数。
// 参数 wantHeavyBudget 为备案表五规则组的首发额度，零时沿用 wantBudget。
// 返回值 回环模型服务。
func newReviewBudgetFixture(t *testing.T, calls *atomic.Int32, wantBudget, wantRules, wantHeavyBudget int) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			MaxTokens int    `json:"max_tokens"`
			Effort    string `json:"reasoning_effort"`
			Messages  []struct{ Content json.RawMessage }
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil || len(request.Messages) != 2 {
			t.Errorf("无法读取首次审核请求：%v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		calls.Add(1)
		payload := readWindowCoverageFixture(t, request.Messages[1].Content)
		expectedBudget := wantBudget
		if wantHeavyBudget != 0 && slices.ContainsFunc(payload.Rules, func(rule Rule) bool {
			return rule.ID == "business_description"
		}) {
			expectedBudget = wantHeavyBudget
		}
		if request.MaxTokens != expectedBudget || request.Effort != "high" ||
			wantRules > 0 && len(payload.Rules) != wantRules {
			t.Errorf("实际额度 %d，档位 %s，规则 %d；期望额度 %d、档位 high、规则 %d",
				request.MaxTokens, request.Effort, len(payload.Rules), expectedBudget, wantRules)
		}
		if strings.Count(string(request.Messages[0].Content), "重试输出：") > 1 {
			t.Error("首请求不应重复附加精简输出指令")
		}
		writeScopedFixture(w, payload.Rules, false)
	}))
}

// saveLegacyBudgetWindow 用途 模拟提额前按原请求计算的成功窗口检查点。
// 参数 t、model、doc、meta、store、rules 为测试上下文、模型、原件、窗口、存储及规则。
// 返回值 无。
func saveLegacyBudgetWindow(t *testing.T, model *DeepSeek, doc Document, meta reviewWindow,
	store memoryReviewCheckpoints, rules []Rule,
) {
	t.Helper()
	sources, _ := prepareAISources(doc)
	wire, err := model.requestBodyWithWindow(sources, Unit{}, doc.Kind, true, &meta, rules)
	if err != nil {
		t.Fatal(err)
	}
	key, err := materialFingerprint(doc.ScopeID, checkpointProtocol, "document-window",
		doc.AttachmentID, doc.FileName, Unit{}, wire)
	if err != nil {
		t.Fatal(err)
	}
	checks := make([]Result, 0, len(rules))
	for _, rule := range rules {
		checks = append(checks, Result{RuleID: rule.ID, Status: "manual", Message: "待核对原件"})
	}
	if err := store.Save(t.Context(), key, BatchResult{Checks: checks}); err != nil {
		t.Fatal(err)
	}
}
