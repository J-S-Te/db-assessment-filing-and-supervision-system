package filingaudit

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type parallelComparisonFixture struct {
	t       *testing.T
	first   chan string
	release chan struct{}
	active  atomic.Int32
	peak    atomic.Int32
	calls   atomic.Int32
	levels  atomic.Int32
	assets  atomic.Int32
	carried atomic.Int32
}

// TestCrossMaterialExpensiveGroupsRunTogether 用途 验证耗时的独立分组复用批内两个请求名额及结果。
// 参数 t 为带拓扑资产组、定级等级和原件双边证据的回环测试上下文。
// 返回值 无。
func TestCrossMaterialExpensiveGroupsRunTogether(t *testing.T) {
	fixture := &parallelComparisonFixture{t: t, first: make(chan string, 2), release: make(chan struct{})}
	server := httptest.NewServer(http.HandlerFunc(fixture.serve))
	t.Cleanup(server.Close)
	var once sync.Once
	release := func() { once.Do(func() { close(fixture.release) }) }
	defer release()
	config := defaultDeepSeekConfig()
	config.DocumentReasoningEffort, config.RetryMaxTokens = "max", 32768
	model := newDeepSeek(config, "fixture-key")
	model.endpoint = server.URL
	file, forms, prior := parallelComparisonInputs()
	store := memoryReviewCheckpoints{results: make(map[string]BatchResult)}
	var usage []Usage
	ctx := WithUsageObserver(t.Context(), func(_ context.Context, event Usage) {
		usage = append(usage, event)
	})
	done := make(chan error, 1)
	go func() {
		checks, err := model.continueGroups(ctx, file, forms, Unit{}, nil, ComparingMaterials, "并行取证", store, prior)
		if err == nil {
			err = validateParallelComparisonChecks(checks)
		}
		done <- err
	}()
	waitForParallelComparison(t, fixture.first, done)
	release()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if fixture.peak.Load() != 2 || fixture.calls.Load() != 5 || len(usage) != 5 {
		t.Fatalf("应两路并行且只发出五次实际请求，峰值 %d，请求 %d，用量 %d",
			fixture.peak.Load(), fixture.calls.Load(), len(usage))
	}
	checks, err := model.continueGroups(ctx, file, forms, Unit{}, nil, ComparingMaterials, "并行取证", store, prior)
	if err != nil || validateParallelComparisonChecks(checks) != nil || fixture.calls.Load() != 5 {
		t.Fatalf("续领应保留双方证据，且不再发出模型请求：%d 项，%d 次，%v", len(checks), fixture.calls.Load(), err)
	}
}

// TestParallelComparisonPreservesVerifiedSibling 用途 验证一组证据不足时仍保留另一组及已证实发现。
// 参数 t 为使用独立分组响应的测试上下文。
// 返回值 无。
func TestParallelComparisonPreservesVerifiedSibling(t *testing.T) {
	retained := make(map[string]Result)
	ctx := context.WithValue(t.Context(), followupFindingsKey{}, retained)
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	ready := make(chan struct{})
	var arrived atomic.Int32
	rules := slices.DeleteFunc(Rules(), func(rule Rule) bool {
		return rule.ID != "protection_level" && rule.ID != "assets"
	})
	model := &DeepSeek{}
	checks, err := model.assessGroups(ctx, nil, "独立双组", ComparingMaterials, rules, nil,
		func(groupCtx context.Context, _ ruleGroup, requested []Rule) ([]Result, error) {
			id := requested[0].ID
			if arrived.Add(1) == 2 {
				close(ready)
			}
			select {
			case <-ready:
			case <-groupCtx.Done():
				return nil, groupCtx.Err()
			}
			finding := Result{RuleID: id, Status: "fail", Message: "原件已证实单边问题",
				Evidence: []Evidence{{AttachmentID: id, Location: "第 3 段", Quote: "合成原文"}}}
			retainFollowupFinding(groupCtx, finding)
			if id == "protection_level" {
				return nil, modelIncomplete
			}
			return []Result{finding}, nil
		})
	if !errors.Is(err, modelIncomplete) || len(checks) != 1 || checks[0].RuleID != "assets" || len(retained) != 2 {
		t.Fatalf("应保留两组已证实发现，等级仍缺跨材料结论：结果 %v，保留 %v，错误 %v", checks, retained, err)
	}
}

// waitForParallelComparison 用途 验证两个昂贵组能在任一回包前到达模型。
// 参数 t、first、done 为测试上下文、首次请求组和审核完成信号。
// 返回值 无。
func waitForParallelComparison(t *testing.T, first <-chan string, done <-chan error) {
	t.Helper()
	seen := make(map[string]bool)
	timeout := time.NewTimer(2 * time.Second)
	defer timeout.Stop()
	for len(seen) < 2 {
		select {
		case group := <-first:
			seen[group] = true
		case err := <-done:
			t.Fatalf("两组并行前审核已返回：%v", err)
		case <-timeout.C:
			t.Fatalf("第一个请求仍在等待时，两组都应先发出，实际 %v", seen)
		}
	}
}

// parallelComparisonInputs 用途 构造仅待核等级、资产和数据的跨材料测试原件。
// 参数 无。
// 返回值 定级报告、备案表及其他已核规则。
func parallelComparisonInputs() (reviewedDocument, []reviewedDocument, []Result) {
	docs := checkpointDocuments()
	formLine := Line{Location: "第 3 段", Text: "实际填报：数据类型为合成业务记录"}
	reportLine := Line{Location: "第 3 段", Text: "实际填报：数据类型为合成日志数据"}
	docs[0].Lines = append(docs[0].Lines, formLine)
	docs[1].Lines = append(docs[1].Lines, reportLine)
	formCheck := Result{RuleID: "carried_data", Status: "pass", Message: "备案表已说明承载数据",
		Evidence: []Evidence{docs[0].evidenceAt(formLine.Location, formLine.Text)}}
	var prior []Result
	for _, rule := range Rules() {
		switch rule.ID {
		case "protection_level", "assets", "carried_data":
		default:
			prior = append(prior, Result{RuleID: rule.ID, Status: "manual", Message: "已记录当前核对范围"})
		}
	}
	return reviewedDocument{doc: docs[1]}, []reviewedDocument{{doc: docs[0], checks: []Result{formCheck}}}, prior
}

// validateParallelComparisonChecks 用途 检查待核组补齐后仍保留承载数据的双方真实出处。
// 参数 checks 为本轮归并并按目录排序的规则。
// 返回值 未完整核对或丢失双边证据时返回错误。
func validateParallelComparisonChecks(checks []Result) error {
	if len(checks) != len(Rules()) {
		return fmt.Errorf("跨材料规则只返回 %d 项", len(checks))
	}
	index := slices.IndexFunc(checks, func(check Result) bool { return check.RuleID == "carried_data" })
	if index < 0 || checks[index].Status != "fail" || !checks[index].CrossMaterial ||
		len(checks[index].Evidence) != 2 || !separateMaterialSources(checks[index].Evidence[0], checks[index].Evidence[1]) {
		return fmt.Errorf("有效证据纠正及双边冲突应保留：%+v", checks)
	}
	return nil
}

// serve 用途 在回环模型中复现两个组和有用的截断与证据纠正。
// 参数 w、r 为模型响应及实际收到的跨材料请求。
// 返回值 无。
func (fixture *parallelComparisonFixture) serve(w http.ResponseWriter, r *http.Request) {
	active := fixture.active.Add(1)
	defer fixture.active.Add(-1)
	for peak := fixture.peak.Load(); active > peak && !fixture.peak.CompareAndSwap(peak, active); peak = fixture.peak.Load() {
	}
	fixture.calls.Add(1)
	var request completionInput
	if err := json.NewDecoder(r.Body).Decode(&request); err != nil || len(request.Messages) != 4 {
		fixture.t.Errorf("无效的跨材料请求：%v", err)
		return
	}
	var payload reviewFollowup
	body, _ := request.Messages[3].Content.(string)
	if err := json.Unmarshal([]byte(body), &payload); err != nil {
		fixture.t.Error(err)
		return
	}
	switch payload.RuleGroup {
	case "protection":
		fixture.protectionReply(w, r, request, payload)
	case "assets_data":
		if len(payload.Rules) == 2 {
			if fixture.assets.Add(1) == 1 {
				fixture.hold(r.Context(), payload.RuleGroup)
			}
			writeScopedFixture(w, slices.DeleteFunc(payload.Rules, func(rule Rule) bool {
				return rule.ID != "assets"
			}), true)
			return
		}
		fixture.carriedReply(w, request, payload)
	default:
		fixture.t.Errorf("已审规则不应再次发送：%s", payload.RuleGroup)
	}
}

// hold 用途 在释放屏障前保留模型请求的进行状态。
// 参数 ctx、group 为单个请求的上下文和规则组名称。
// 返回值 无。
func (fixture *parallelComparisonFixture) hold(ctx context.Context, group string) {
	fixture.first <- group
	select {
	case <-fixture.release:
	case <-ctx.Done():
	}
}

// protectionReply 用途 检验等级请求的推理档位和正常扩额分支。
// 参数 w、r、request、payload 为响应、请求、供应商配置及等级规则数据。
// 返回值 无。
func (fixture *parallelComparisonFixture) protectionReply(w http.ResponseWriter, r *http.Request,
	request completionInput, payload reviewFollowup,
) {
	first := fixture.levels.Add(1) == 1
	wantTokens := 32768
	if first {
		wantTokens = 16384
		fixture.hold(r.Context(), payload.RuleGroup)
	}
	if request.ReasoningEffort != "max" || request.MaxTokens != wantTokens {
		fixture.t.Errorf("安全保护等级档位或额度意外改变：%s/%d", request.ReasoningEffort, request.MaxTokens)
	}
	if first {
		fmt.Fprint(w, `{"choices":[{"finish_reason":"length","message":{"content":""}}],"usage":{"completion_tokens":16384,"completion_tokens_details":{"reasoning_tokens":16384}}}`)
		return
	}
	writeScopedFixture(w, payload.Rules, true)
}

// carriedReply 用途 让承载数据首轮引文核验失败，第二轮用真实双方原文确认冲突。
// 参数 w、request、payload 为响应、供应商设置和当前单项取证。
// 返回值 无。
func (fixture *parallelComparisonFixture) carriedReply(w http.ResponseWriter, request completionInput,
	payload reviewFollowup,
) {
	if request.ReasoningEffort != "high" || len(payload.Rules) != 1 || payload.Rules[0].ID != "carried_data" {
		fixture.t.Errorf("拆分后应只补承载数据并保持 high：%s/%+v", request.ReasoningEffort, payload.Rules)
	}
	check := aiItem{RuleID: "carried_data", Status: "manual", Message: "需核对完整数据口径"}
	compare := aiItem{RuleID: check.RuleID, Status: "conflict", Message: "两份原件的数据类型不同"}
	if fixture.carried.Add(1) > 1 {
		for _, expected := range []struct{ side, text string }{
			{form, "实际填报：数据类型为合成业务记录"},
			{report, "实际填报：数据类型为合成日志数据"},
		} {
			for _, source := range payload.Sources {
				if source.Category == expected.side && source.Text == expected.text {
					compare.Evidence = append(compare.Evidence, aiCitation{source.ID, source.Text})
					break
				}
			}
		}
		if len(compare.Evidence) != 2 {
			fixture.t.Error("纠正请求没有保留双方原文")
		}
	}
	raw, _ := json.Marshal(map[string][]aiItem{"items": {check}, "comparisons": {compare}})
	fmt.Fprintf(w, `{"choices":[{"finish_reason":"stop","message":{"content":%q}}]}`, raw)
}
