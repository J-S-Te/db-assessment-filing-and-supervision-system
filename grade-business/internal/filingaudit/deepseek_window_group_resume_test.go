package filingaudit

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// TestDocumentWindowGroupResumesOnlyTimedOutGroup 验证重领时只发送超时的半组并保留已确认原文。
// 参数 t 为同一窗口、模型回环和同批检查点的测试上下文。
// 返回值 无。
func TestDocumentWindowGroupResumesOnlyTimedOutGroup(t *testing.T) {
	doc, meta := windowGroupResumeMaterial()
	store := memoryReviewCheckpoints{results: make(map[string]BatchResult)}
	var resumed atomic.Bool
	var arrivals atomic.Int32
	firstPairReady := make(chan struct{})
	firstClaim, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	var mu sync.Mutex
	var pending, afterResume [][]Rule
	server := newWindowGroupResumeServer(t, doc, meta, func(payload windowCoverageFixture) int {
		// 整个超时半组未产出结果，续领补发该半组仍使用其原有额度。
		return wantFullFormWindowTestBudget(payload.Rules)
	}, func(w http.ResponseWriter, payload windowCoverageFixture) {
		if !resumed.Load() {
			if arrivals.Add(1) == 2 {
				close(firstPairReady)
			}
			select {
			case <-firstPairReady:
			case <-firstClaim.Done():
				t.Error("两个半组应同时进入回环服务")
				w.WriteHeader(http.StatusGatewayTimeout)
				return
			}
		}
		containsBusiness := slices.ContainsFunc(payload.Rules, func(rule Rule) bool { return rule.ID == "business_description" })
		if !resumed.Load() && !containsBusiness {
			mu.Lock()
			pending = append(pending, payload.Rules)
			mu.Unlock()
			w.WriteHeader(http.StatusGatewayTimeout)
			return
		}
		if resumed.Load() {
			mu.Lock()
			afterResume = append(afterResume, payload.Rules)
			mu.Unlock()
		}
		writeWindowCoverageFixture(w, payload)
	})
	defer server.Close()
	model := newDeepSeek(defaultDeepSeekConfig(), "fixture-key")
	model.endpoint = server.URL
	before, incomplete, err := model.assessDocumentWindow(firstClaim, doc, doc.Lines, meta, Unit{}, store, make(documentWindowCoverage))
	if !incomplete || !IsReviewTimeout(err) || !slices.ContainsFunc(before.Checks, windowBusinessResultHasEvidence) {
		t.Fatalf("应保留成功半组及其原文引文，另一半等待续审：结果 %+v，未完 %t，错误 %v", before.Checks, incomplete, err)
	}
	checkpointJSON, err := json.Marshal(store.results)
	if err != nil {
		t.Fatal(err)
	}
	var restarted memoryReviewCheckpoints
	if err := json.Unmarshal(checkpointJSON, &restarted.results); err != nil {
		t.Fatal(err)
	}
	resumed.Store(true)
	model = newDeepSeek(defaultDeepSeekConfig(), "fixture-key")
	model.endpoint = server.URL
	result, incomplete, err := model.assessDocumentWindow(t.Context(), doc, doc.Lines, meta, Unit{}, restarted, make(documentWindowCoverage))
	if err != nil || incomplete || !reusableRuleChecks(result.Checks, Rules()) ||
		!slices.ContainsFunc(result.Checks, windowBusinessResultHasEvidence) {
		t.Fatalf("续领结果应完整并保留原有引文：结果 %+v，未完 %t，错误 %v", result.Checks, incomplete, err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(pending) != 1 || len(afterResume) != 1 || !slices.Equal(pending[0], afterResume[0]) {
		t.Fatalf("续领只应重送原超时半组：首次超时 %v，续领发送 %v", pending, afterResume)
	}
}

// TestDocumentWindowGroupRetriesOnlyMissingRule 验证子组返回可解析的缺项后只补该规则。
// 参数 t 为模拟模型首轮省略规则的测试上下文。
// 返回值 无。
func TestDocumentWindowGroupRetriesOnlyMissingRule(t *testing.T) {
	doc, meta := windowGroupResumeMaterial()
	const omitted = "object_number"
	var mu sync.Mutex
	counts := make(map[string]int)
	var scopes [][]Rule
	server := newWindowGroupResumeServer(t, doc, meta, func(payload windowCoverageFixture) int {
		if len(payload.Rules) == 1 {
			return 16384
		}
		return wantFullFormWindowTestBudget(payload.Rules)
	}, func(w http.ResponseWriter, payload windowCoverageFixture) {
		mu.Lock()
		scopes = append(scopes, payload.Rules)
		for _, rule := range payload.Rules {
			counts[rule.ID]++
		}
		mu.Unlock()
		if len(payload.Rules) > 1 {
			payload.Rules = slices.DeleteFunc(slices.Clone(payload.Rules), func(rule Rule) bool { return rule.ID == omitted })
		}
		writeWindowCoverageFixture(w, payload)
	})
	defer server.Close()
	model := newDeepSeek(defaultDeepSeekConfig(), "fixture-key")
	model.endpoint = server.URL
	store := memoryReviewCheckpoints{results: make(map[string]BatchResult)}
	result, incomplete, err := model.assessDocumentWindow(t.Context(), doc, doc.Lines, meta, Unit{}, store, make(documentWindowCoverage))
	if err != nil || incomplete || !reusableRuleChecks(result.Checks, Rules()) {
		t.Fatalf("合法缺项应在同窗补齐：结果 %+v，未完 %t，错误 %v", result.Checks, incomplete, err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(scopes) != 3 || !slices.ContainsFunc(scopes, func(rules []Rule) bool {
		return len(rules) == 1 && rules[0].ID == omitted
	}) {
		t.Errorf("预期两组首审及一条缺项请求：%v", scopes)
	}
	for _, rule := range Rules() {
		want := 1
		if rule.ID == omitted {
			want = 2
		}
		if counts[rule.ID] != want {
			t.Errorf("规则 %s 发送 %d 次，预期 %d 次", rule.ID, counts[rule.ID], want)
		}
	}
}

// TestDocumentWindowGroupKeepsCheckpointWhenCoverageChanges 验证规则集收窄后仍匹配原分组。
// 参数 t 为半组超时、覆盖范围变化及续领请求的测试上下文。
// 返回值 无。
func TestDocumentWindowGroupKeepsCheckpointWhenCoverageChanges(t *testing.T) {
	doc, meta := windowGroupResumeMaterial()
	meta.Table, meta.TableContext = 0, nil
	store := memoryReviewCheckpoints{results: make(map[string]BatchResult)}
	var claim atomic.Int32
	var mu sync.Mutex
	var requests [3][][]Rule
	var retained, timedOut []Rule
	server := newWindowGroupResumeServer(t, doc, meta, func(payload windowCoverageFixture) int {
		if claim.Load() == 0 {
			return wantFullFormWindowTestBudget(payload.Rules)
		}
		return 16384
	}, func(w http.ResponseWriter, payload windowCoverageFixture) {
		attempt := claim.Load()
		complete := slices.ContainsFunc(payload.Rules, func(rule Rule) bool { return rule.ID == "business_description" })
		mu.Lock()
		requests[attempt] = append(requests[attempt], payload.Rules)
		if attempt == 0 {
			if complete {
				retained = payload.Rules
			} else {
				timedOut = payload.Rules
			}
		}
		mu.Unlock()
		if attempt == 0 && !complete {
			w.WriteHeader(http.StatusGatewayTimeout)
			return
		}
		writeWindowCoverageFixture(w, payload)
	})
	defer server.Close()
	model := newDeepSeek(defaultDeepSeekConfig(), "fixture-key")
	model.endpoint = server.URL
	_, incomplete, err := model.assessDocumentWindow(t.Context(), doc, doc.Lines, meta, Unit{}, store, make(documentWindowCoverage))
	mu.Lock()
	firstRequests := len(requests[0])
	retainedRules, timedOutRules := slices.Clone(retained), slices.Clone(timedOut)
	mu.Unlock()
	if !incomplete || !IsReviewTimeout(err) || firstRequests != 2 || len(retainedRules) < 3 || len(timedOutRules) < 3 {
		t.Fatalf("需要一组已确认、一组超时作为起点：保留 %v，超时 %v，错误 %v", retainedRules, timedOutRules, err)
	}

	previouslyCovered := []string{retainedRules[0].ID, retainedRules[1].ID, retainedRules[2].ID,
		timedOutRules[0].ID, timedOutRules[1].ID}
	coverage := make(documentWindowCoverage)
	sources, _ := prepareAISources(doc)
	for _, source := range sources {
		coverage[source.windowCoverageKey()] = slices.Clone(previouslyCovered)
	}
	wantRules := slices.DeleteFunc(Rules(), func(rule Rule) bool { return slices.Contains(previouslyCovered, rule.ID) })
	claim.Store(1)
	result, incomplete, err := model.assessDocumentWindow(t.Context(), doc, doc.Lines, meta, Unit{}, store, coverage)
	if err != nil || incomplete || !reusableRuleChecks(result.Checks, wantRules) {
		t.Fatalf("已覆盖五项后应补齐七项：结果 %+v，未完 %t，错误 %v", result.Checks, incomplete, err)
	}
	mu.Lock()
	narrowRequests := slices.Clone(requests[1])
	mu.Unlock()
	if len(narrowRequests) != 1 || !slices.Equal(narrowRequests[0], timedOutRules[2:]) {
		t.Fatalf("收窄低于并行门槛后只应发送原超时半组仍缺项：请求 %v，期望 %v", narrowRequests, timedOutRules[2:])
	}

	claim.Store(2)
	result, incomplete, err = model.assessDocumentWindow(t.Context(), doc, doc.Lines, meta, Unit{}, store, make(documentWindowCoverage))
	if err != nil || incomplete || !reusableRuleChecks(result.Checks, Rules()) || !slices.ContainsFunc(result.Checks, windowBusinessResultHasEvidence) {
		t.Fatalf("恢复全范围应保留原检查点及引文：结果 %+v，未完 %t，错误 %v", result.Checks, incomplete, err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(requests[2]) != 1 || !slices.Equal(requests[2][0], timedOutRules[:2]) {
		t.Fatalf("恢复全范围只应补之前因覆盖范围而尚未请求的原超时规则：请求 %v，期望 %v", requests[2], timedOutRules[:2])
	}
}

// TestDocumentWindowGroupReusesLegacyCompleteCheckpoint 验证历史整窗已完成时直接复用。
// 参数 t 为旧指纹检查点和零模型请求的测试上下文。
// 返回值 无。
func TestDocumentWindowGroupReusesLegacyCompleteCheckpoint(t *testing.T) {
	doc, meta := windowGroupResumeMaterial()
	store := memoryReviewCheckpoints{results: make(map[string]BatchResult)}
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer server.Close()
	model := newDeepSeek(defaultDeepSeekConfig(), "fixture-key")
	model.endpoint = server.URL
	saveLegacyBudgetWindow(t, model, doc, meta, store, Rules())
	result, incomplete, err := model.assessDocumentWindow(t.Context(), doc, doc.Lines, meta, Unit{}, store, make(documentWindowCoverage))
	if err != nil || incomplete || calls.Load() != 0 || !reusableRuleChecks(result.Checks, Rules()) {
		t.Fatalf("旧整窗命中应使用原检查点：调用 %d 次，结果 %+v，未完 %t，错误 %v", calls.Load(), result.Checks, incomplete, err)
	}
}

// windowGroupResumeMaterial 返回只含合成内容的完整旧版备案表窗口。
// 参数 无。
// 返回值 唯一材料标识、两处原文及不可引用为当前填写值的表头语境。
func windowGroupResumeMaterial() (Document, reviewWindow) {
	doc := Document{AttachmentID: "window-group-form", ScopeID: "窗口范围", FileName: "合成备案表.doc", Kind: form,
		Lines: []Line{{Location: "第 2 段", Text: "承载业务：电子档案管理"},
			{Location: "第 3 段", Text: "定级对象编号：25003"}}}
	meta := reviewWindow{Number: 2, Total: 2, First: "第 2 段", Last: "第 3 段", Table: 1,
		TableContext: []tableContextCell{{Column: 1, Text: "字段"}, {Column: 2, Text: "填报值"}}}
	return doc, meta
}

// wantFullFormWindowTestBudget 用途 验证完整备案表窗口两组的已知首发额度。
// 参数 rules 为回环服务收到的一组规则，业务描述只出现在五规则组。
// 返回值 用例期望的首发 token 上限。
func wantFullFormWindowTestBudget(rules []Rule) int {
	if slices.ContainsFunc(rules, func(rule Rule) bool { return rule.ID == "business_description" }) {
		return 24576
	}
	return 20480
}

// newWindowGroupResumeServer 验证半组复用相同原文和档位，并按分组是否已补部分规则检查额度。
// 参数 t、doc、meta 为测试、合成窗口原文和原定位。
// 参数 wantBudget、respond 为按规则范围确定额度及返回逐条结论的回调。
// 返回值 回环模型服务。
func newWindowGroupResumeServer(t *testing.T, doc Document, meta reviewWindow,
	wantBudget func(windowCoverageFixture) int, respond func(http.ResponseWriter, windowCoverageFixture),
) *httptest.Server {
	t.Helper()
	sources, _ := prepareAISources(doc)
	wantSources := sourcePrompts(sources)
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			Tokens   int    `json:"max_tokens"`
			Effort   string `json:"reasoning_effort"`
			Messages []struct{ Content json.RawMessage }
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil || len(request.Messages) != 2 {
			t.Errorf("无法读取分段请求：%v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		payload := readWindowCoverageFixture(t, request.Messages[1].Content)
		if request.Effort != "high" || request.Tokens != wantBudget(payload) || !reflect.DeepEqual(payload.Window, &meta) ||
			!reflect.DeepEqual(payload.Sources, wantSources) {
			t.Errorf("分组应匹配预期额度并保留档位、原文和表头：档位 %s，额度 %d，窗口 %+v，原文 %+v",
				request.Effort, request.Tokens, payload.Window, payload.Sources)
		}
		if len(payload.Rules) >= 8 {
			_, _ = fmt.Fprint(w, `{"choices":[{"finish_reason":"length","message":{"content":""}}]}`)
			return
		}
		respond(w, payload)
	}))
}

// windowBusinessResultHasEvidence 识别本夹具中已核验的原文引文和定位。
// 参数 result 是从审核链路返回的一个规则结果。
// 返回值 业务规则原文仍能核对时为真。
func windowBusinessResultHasEvidence(result Result) bool {
	return result.RuleID == "business_description" && result.Status == "pass" &&
		slices.ContainsFunc(result.Evidence, func(evidence Evidence) bool {
			return evidence.Location == "第 2 段" && evidence.Quote == "电子档案管理"
		})
}
