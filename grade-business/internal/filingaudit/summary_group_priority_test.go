package filingaudit

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// TestGroupedSummaryStartsMaxProtectionInFirstPair 用途 验证高耗时规则首批派发、独立失败和续领。
// 参数 t 为回环模型、真实请求结构与隔离检查点的测试上下文。
// 返回值 无。
func TestGroupedSummaryStartsMaxProtectionInFirstPair(t *testing.T) {
	rules := slices.DeleteFunc(Rules(), func(rule Rule) bool {
		return !slices.Contains([]string{
			"object_number", "business_description", "protection_level", "assets", "filing_certificate",
		}, rule.ID)
	})
	grade := preparedSource{Prompt: promptSource{ID: "grade", RuleID: "protection_level",
		Text: "业务信息安全保护等级实填第二级。"},
		Ref: Evidence{AttachmentID: "report", Location: "第 17 段"}}
	certificate := preparedSource{Prompt: promptSource{ID: "certificate", RuleID: "filing_certificate",
		Text: "采用公有云服务，已填写服务商名称。"},
		Ref: Evidence{AttachmentID: "form", Location: "第 21 段"}}
	sources := []preparedSource{grade, certificate}
	first := make(chan string, maxConcurrentModelRequests)
	release := make(chan struct{})
	var unblock sync.Once
	resume := func() { unblock.Do(func() { close(release) }) }
	defer resume()
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		servePrioritizedSummaryFixture(t, w, r, &calls, first, release)
	}))
	t.Cleanup(server.Close)

	config := defaultDeepSeekConfig()
	config.ReasoningEffort = "max"
	model := newDeepSeek(config, "fixture-key")
	model.endpoint = server.URL
	store := memoryReviewCheckpoints{results: make(map[string]BatchResult)}
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	type outcome struct {
		checks []Result
		err    error
	}
	completed := make(chan outcome, 1)
	go func() {
		checks, err := model.summarizeGroups(ctx, nil, sources, rules, nil, Unit{}, "priority", store)
		completed <- outcome{checks, err}
	}()

	early := make([]string, 0, maxConcurrentModelRequests)
	for range maxConcurrentModelRequests {
		select {
		case group := <-first:
			early = append(early, group)
		case <-ctx.Done():
			t.Fatal("终审首批两组应同时占用现有两个请求名额")
		}
	}
	resume()
	result := <-completed
	slices.Sort(early)
	if !slices.Equal(early, []string{"identity", "protection"}) {
		t.Fatalf("保护等级和目录中第一待核组应进入首批，实际 %v", early)
	}
	assertPrioritizedSummaryResults(t, result.checks, result.err, grade, certificate)
	if calls.Load() != 5 {
		t.Fatalf("各组首次最多请求一次，实际 %d 次", calls.Load())
	}

	checks, err := model.summarizeGroups(ctx, nil, sources, rules, nil, Unit{}, "priority", store)
	assertPrioritizedSummaryResults(t, checks, err, grade, certificate)
	if calls.Load() != 6 {
		t.Fatalf("续领只应补跑超时组，实际累计 %d 次请求", calls.Load())
	}
}

// servePrioritizedSummaryFixture 用途 模拟同批五个独立组的实发请求、双路阻塞和单组超时。
// 参数 t、w、r 为测试、回包和收到的请求，calls、first、release 为调用计数、首批组和释放信号。
// 返回值 无。
func servePrioritizedSummaryFixture(t *testing.T, w http.ResponseWriter, r *http.Request,
	calls *atomic.Int32, first chan<- string, release <-chan struct{},
) {
	var request completionInput
	if err := json.NewDecoder(r.Body).Decode(&request); err != nil || len(request.Messages) != 2 {
		t.Errorf("未收到可解析的模型请求：%v", err)
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	content, _ := request.Messages[1].Content.(string)
	var input summaryInput
	if err := json.Unmarshal([]byte(content), &input); err != nil {
		t.Errorf("无法读取终审请求范围：%v", err)
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	if calls.Add(1) <= maxConcurrentModelRequests {
		first <- input.Group
		select {
		case <-release:
		case <-r.Context().Done():
			return
		}
	}
	if input.Group == "identity" {
		w.WriteHeader(http.StatusGatewayTimeout)
		return
	}
	if input.Group == "protection" && request.ReasoningEffort != "max" {
		t.Errorf("保护等级档位应为 max，实际 %s", request.ReasoningEffort)
	}
	items := make([]aiItem, 0, len(input.Rules))
	for _, rule := range input.Rules {
		item := aiItem{RuleID: rule.ID, Status: "manual", Message: "已有实填依据，其他字段仍需复核。"}
		for _, source := range input.Sources {
			if source.RuleID == rule.ID {
				item.Evidence = append(item.Evidence, aiCitation{SourceID: source.ID, Quote: source.Text})
			}
		}
		items = append(items, item)
	}
	raw, _ := json.Marshal(map[string][]aiItem{"items": items})
	_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{
		"finish_reason": "stop", "message": map[string]string{"content": string(raw)},
	}}})
}

// assertPrioritizedSummaryResults 用途 核对超时邻组之外的结果、顺序和真实来源均已保留。
// 参数 t、checks、err 为测试上下文及实际审核结果，grade、certificate 为预期图文流程中的原文。
// 返回值 无。
func assertPrioritizedSummaryResults(t *testing.T, checks []Result, err error,
	grade, certificate preparedSource,
) {
	t.Helper()
	if !errors.Is(err, modelTimeout) || len(checks) != 4 || checks[0].RuleID != "protection_level" {
		t.Fatalf("单组超时时应按规则目录返回其余结果，实际 %v，%v", checks, err)
	}
	for _, expected := range []preparedSource{grade, certificate} {
		if !slices.ContainsFunc(checks, func(item Result) bool {
			return item.RuleID == expected.Prompt.RuleID && slices.ContainsFunc(item.Evidence, func(ref Evidence) bool {
				return ref.AttachmentID == expected.Ref.AttachmentID && ref.Location == expected.Ref.Location &&
					ref.Quote == expected.Prompt.Text
			})
		}) {
			t.Fatalf("邻组失败后丢失 %s 的原文证据：%+v", expected.Prompt.RuleID, checks)
		}
	}
}

type canceledSummaryStore struct {
	loads atomic.Int32
}

// Load 用途 统计取消后仍被调用的检查点读取。
// 参数 ctx 为审核上下文，第二个参数为测试中无需使用的检查点键。
// 返回值 空检查点，并返回当前上下文错误。
func (store *canceledSummaryStore) Load(ctx context.Context, _ string) (BatchResult, bool, error) {
	store.loads.Add(1)
	return BatchResult{}, false, ctx.Err()
}

// Save 用途 模拟可在独立写入期限内保存的分组路线。
// 参数 三个参数为上下文、检查点键和分组结果，本测试无需留存。
// 返回值 写入成功。
func (*canceledSummaryStore) Save(context.Context, string, BatchResult) error { return nil }

// BeforeRequest 用途 检查组执行时任务是否已取消。
// 参数 ctx 为当前审核上下文。
// 返回值 当前上下文取消错误。
func (*canceledSummaryStore) BeforeRequest(ctx context.Context) error { return ctx.Err() }

// TestGroupedSummaryDoesNotLoadWaitingGroupsAfterCancellation 用途 验证取消后不再启动待派发组。
// 参数 t 为可取消的测试任务。
// 返回值 无，任务取消错误保留且未派发组不访问检查点。
func TestGroupedSummaryDoesNotLoadWaitingGroupsAfterCancellation(t *testing.T) {
	config := defaultDeepSeekConfig()
	config.ReasoningEffort = "max"
	model := newDeepSeek(config, "fixture-only")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	store := &canceledSummaryStore{}
	_, err := model.summarizeGroups(ctx, nil, nil, Rules(), nil, Unit{}, t.Name(), store)
	if !errors.Is(err, context.Canceled) || store.loads.Load() != 0 {
		t.Fatalf("取消后仍读取了 %d 次未派发的组，错误 %v", store.loads.Load(), err)
	}
}
