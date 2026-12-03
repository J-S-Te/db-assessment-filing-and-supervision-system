package filingaudit

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
)

// TestPartialTopologyRefocusesOnce 验证局部拓扑图以相同档位定焦核证，并保存可靠结果。
// 参数 t 为回环图像接口、OCR 替身和单图检查点的测试上下文。
// 返回值 无。
func TestPartialTopologyRefocusesOnce(t *testing.T) {
	for _, first := range []string{
		`{"status":"partial","value":"边界可见两条连线"}`,
		`{"status":"unreadable","value":""}`,
	} {
		t.Run(first, func(t *testing.T) {
			const second = `{"status":"observed","value":"边界防火墙连到业务区核心交换机"}`
			fixture := newTopologyRefocusFixture(t, first, second, http.StatusOK)
			observation := fixture.observeAndReload(t)
			if observation.VisualStatus != topologyObserved || observation.Ref.Kind != "image" ||
				observation.Ref.Quote != "边界防火墙连到业务区核心交换机" {
				t.Fatalf("只接受第二次原图核验的完整观察：%+v", observation)
			}
		})
	}
}

// TestTopologyRefocusKeepsPartialEvidence 验证补取失败或只读到局部时，提示保留且不能当作图像证明。
// 参数 t 为回环服务、图像定位及部分观察检查点的测试上下文。
// 返回值 无。
func TestTopologyRefocusKeepsPartialEvidence(t *testing.T) {
	for _, scenario := range []struct {
		name, focused, want string
		status              int
	}{
		{"只有另一段局部内容", `{"status":"partial","value":"能辨认防火墙"}`, "能辨认防火墙", http.StatusOK},
		{"模型超时", "", "", http.StatusGatewayTimeout},
		{"格式错误", `{"status":"other","value":"不能作为证明"}`, "", http.StatusOK},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			const first = `{"status":"partial","value":"边界可见两条连线"}`
			fixture := newTopologyRefocusFixture(t, first, scenario.focused, scenario.status)
			observation := fixture.observeAndReload(t)
			if observation.VisualStatus != topologyPartial || observation.Ref.Kind != "image_location" ||
				!strings.Contains(observation.Ref.Quote, "边界可见两条连线") ||
				!strings.Contains(observation.Ref.Quote, "OCR 独有标签") ||
				!strings.Contains(observation.Ref.Quote, scenario.want) ||
				strings.Contains(observation.Ref.Quote, "不能作为证明") {
				t.Fatalf("已有原图局部和 OCR 只能保留为人工线索：%+v", observation)
			}
		})
	}
}

// TestTopologyRefocusReadsLegacyCheckpoint 验证历史的完整结论复用，旧局部结论仅补取一次原图。
// 参数 t 为回环请求、历史检查点以及原拓扑定位的测试上下文。
// 返回值 无。
func TestTopologyRefocusReadsLegacyCheckpoint(t *testing.T) {
	for _, scenario := range []struct {
		status, kind string
		wantCalls    int
	}{
		{topologyObserved, "image", 0},
		{topologyPartial, "image_location", 1},
	} {
		t.Run(scenario.status, func(t *testing.T) {
			const observed = `{"status":"observed","value":"看清核心交换机及连接"}`
			fixture := newTopologyRefocusFixture(t, observed, observed, http.StatusOK)
			doc, image := topologyRefocusInput()
			key, err := materialFingerprint(doc.ScopeID, checkpointProtocol, visualPrompt,
				fixture.model.config.Model, fixture.model.config.DocumentReasoningEffort,
				fixture.model.config.MaxTokens, doc.AttachmentID, doc.FileName, image)
			if err != nil {
				t.Fatal(err)
			}
			store := memoryReviewCheckpoints{results: map[string]BatchResult{key: {Checks: []Result{{
				RuleID: "assets", Status: "manual", TopologyStatus: scenario.status,
				Evidence: []Evidence{{Kind: scenario.kind, Quote: "历史观察"}},
			}}}}}
			for range 2 {
				result, err := fixture.model.observeImage(t.Context(), doc, image, 0, store)
				if err != nil || result == nil || result.VisualStatus != topologyObserved || result.Ref.Kind != "image" {
					t.Fatalf("历史结论复用或补取有误：%+v，%v", result, err)
				}
			}
			fixture.mu.Lock()
			defer fixture.mu.Unlock()
			if len(fixture.requests) != scenario.wantCalls || fixture.ocrCalls != 0 {
				t.Fatalf("历史 %s 不应重走全流程：视觉 %d，OCR %d", scenario.status, len(fixture.requests), fixture.ocrCalls)
			}
		})
	}
}

// TestTopologyRefocusResumeAfterCancellation 验证定焦调用中断后保留已有线索，续审不会重复外送。
// 参数 t 为回环模型、取消上下文和检查点的测试上下文。
// 返回值 无。
func TestTopologyRefocusResumeAfterCancellation(t *testing.T) {
	for _, scenario := range []struct {
		name, first, clue string
		initialCalls      int
	}{
		{"合法局部观察", `{"status":"partial","value":"边界可见两条连线"}`, "边界可见两条连线", 1},
		{"两次格式错误", `{"status":"wrong","value":"不可信"}`, "OCR 独有标签", 2},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			fixture := newTopologyRefocusFixture(t, scenario.first, "", http.StatusGatewayTimeout)
			fixture.initialCalls = scenario.initialCalls
			fixture.assertInterruptedFocus(t, scenario.clue)
		})
	}
}

// assertInterruptedFocus 验证定焦取消后保留先前线索，续审无需重新发送图像。
// 参数 t、clue 为测试上下文和预期保留的原图或 OCR 线索。
// 返回值 无。
func (fixture *topologyRefocusFixture) assertInterruptedFocus(t *testing.T, clue string) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	fixture.cancelFocused = cancel
	doc, image := topologyRefocusInput()
	store := memoryReviewCheckpoints{results: make(map[string]BatchResult)}
	_, err := fixture.model.observeImage(ctx, doc, image, 0, store)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("定焦中断应保留原任务取消语义：%v", err)
	}
	resumed, err := fixture.model.observeImage(t.Context(), doc, image, 0, store)
	if err != nil || resumed == nil || resumed.VisualStatus != topologyPartial ||
		resumed.Ref.Kind != "image_location" || !strings.Contains(resumed.Ref.Quote, clue) {
		t.Fatalf("续审应拿到初次需要人工的图像位置和线索：%+v，%v", resumed, err)
	}
	fixture.mu.Lock()
	defer fixture.mu.Unlock()
	if len(fixture.requests) != fixture.initialCalls+1 || fixture.ocrCalls != 1 {
		t.Fatalf("中断后续审不应重复外送：视觉 %d，OCR %d", len(fixture.requests), fixture.ocrCalls)
	}
}

type topologyRefocusFixture struct {
	model             *DeepSeek
	mu                sync.Mutex
	requests          []completionInput
	ocrCalls          int
	initialCalls      int
	first, focused    string
	focusedHTTPStatus int
	cancelFocused     context.CancelFunc
}

// newTopologyRefocusFixture 用途 模拟一次合法的初次观测、同图 OCR 与定焦的可选结果。
// 参数 t、first、focused、status 为测试上下文、前两次视觉正文及定焦 HTTP 状态。
// 返回值 带可检查请求记录的回环模型夹具。
func newTopologyRefocusFixture(t *testing.T, first, focused string, status int) *topologyRefocusFixture {
	t.Helper()
	fixture := &topologyRefocusFixture{model: newDeepSeek(defaultDeepSeekConfig(), "fixture-key"),
		first: first, focused: focused, focusedHTTPStatus: status, initialCalls: 1}
	server := httptest.NewServer(http.HandlerFunc(fixture.reply))
	t.Cleanup(server.Close)
	fixture.model.endpoint = server.URL + "/chat/completions"
	return fixture
}

// reply 用途 返回按调用次序选择的视觉正文和合成 OCR 标签。
// 参数 w、r 为回环请求的响应写入器和请求内容。
// 返回值 无。
func (fixture *topologyRefocusFixture) reply(w http.ResponseWriter, r *http.Request) {
	fixture.mu.Lock()
	defer fixture.mu.Unlock()
	if r.URL.Path == "/v1/tools/ocr" {
		fixture.ocrCalls++
		fmt.Fprint(w, `{"object":"ocr.result","page_count":1,"pages":[`+
			`{"index":0,"text":"OCR 独有标签","finish_reason":"stop"}]}`)
		return
	}
	var request completionInput
	if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	fixture.requests = append(fixture.requests, request)
	value := fixture.first
	if len(fixture.requests) > fixture.initialCalls {
		if fixture.cancelFocused != nil {
			fixture.cancelFocused()
		}
		w.WriteHeader(fixture.focusedHTTPStatus)
		value = fixture.focused
	}
	fmt.Fprintf(w, `{"choices":[{"finish_reason":"stop","message":{"content":%q}}]}`, value)
}

// observeAndReload 用途 从合成报告核验同一张图并重读检查点，验证不会再次外送。
// 参数 t 为测试上下文。
// 返回值 第一次核验保留下来的视觉或人工线索。
func (fixture *topologyRefocusFixture) observeAndReload(t *testing.T) *preparedSource {
	t.Helper()
	doc, image := topologyRefocusInput()
	store := memoryReviewCheckpoints{results: make(map[string]BatchResult)}
	first, err := fixture.model.observeImage(t.Context(), doc, image, 0, store)
	if err != nil || first == nil || first.Ref.Location != image.Location {
		t.Fatalf("图像观察应绑定原件位置：%+v，错误 %v", first, err)
	}
	cached, err := fixture.model.observeImage(t.Context(), doc, image, 0, store)
	if err != nil || !reflect.DeepEqual(first, cached) {
		t.Fatalf("重读同一检查点须保留结果：初次 %+v，再次 %+v，错误 %v", first, cached, err)
	}
	fixture.mu.Lock()
	defer fixture.mu.Unlock()
	if len(fixture.requests) != 2 || fixture.ocrCalls != 1 {
		t.Fatalf("局部证据只应定焦补取一次：视觉 %d，OCR %d", len(fixture.requests), fixture.ocrCalls)
	}
	baseline, focused := fixture.requests[0], fixture.requests[1]
	if !reflect.DeepEqual(baseline.Messages[1], focused.Messages[1]) ||
		baseline.ReasoningEffort != "high" || baseline.ReasoningEffort != focused.ReasoningEffort ||
		baseline.Model != focused.Model || baseline.MaxTokens != focused.MaxTokens ||
		!strings.Contains(baseline.Messages[0].Content.(string), "资产名称") ||
		!strings.Contains(focused.Messages[0].Content.(string), "资产名称") {
		t.Fatal("定焦应核对同一原图的可见资产名称，且使用原有模型、档位和输出上限")
	}
	return first
}

// topologyRefocusInput 用途 为定焦核证用例提供只有合成字节的批准拓扑原件。
// 参数 无。
// 返回值 归属报告和图像证据输入。
func topologyRefocusInput() (Document, Image) {
	doc := Document{Kind: report, AttachmentID: "synthetic-report", FileName: "报告.docx"}
	image := Image{Approved: true, RuleID: "assets", Topology: true,
		Question: "核对网络拓扑图", Location: "第 11 段", MIME: "image/png", Data: []byte("synthetic-image")}
	return doc, image
}

// TestTopologyRefocusResumesBeforeRequest 验证实际发出定焦前中断时，续审从保存的局部观察继续。
// 参数 t 为回环图像接口、请求检查和 JSON 持久化夹具的测试上下文。
// 返回值 无。
func TestTopologyRefocusResumesBeforeRequest(t *testing.T) {
	for _, scenario := range []struct {
		name, first string
		initial     int
	}{
		{"局部图像", `{"status":"partial","value":"局部连线"}`, 1},
		{"格式纠正后使用 OCR", `{"status":"wrong","value":"无效内容"}`, 2},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			const focused = `{"status":"observed","value":"核心交换机连接到业务区"}`
			fixture := newTopologyRefocusFixture(t, scenario.first, focused, http.StatusOK)
			fixture.initialCalls = scenario.initial
			store := &beforeFocusInterruptedStore{memoryReviewCheckpoints: memoryReviewCheckpoints{
				results: make(map[string]BatchResult)}, interruptAt: scenario.initial + 2}
			doc, image := topologyRefocusInput()
			_, err := fixture.model.observeImage(t.Context(), doc, image, 0, store)
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("定焦发出前的中断应传回：%v", err)
			}
			result, err := fixture.model.observeImage(t.Context(), doc, image, 0, store)
			if err != nil || result == nil || result.Ref.Kind != "image" {
				t.Fatalf("应发出尚未开始的定焦，通过持久化的初次观察续审：%+v，%v", result, err)
			}
			fixture.mu.Lock()
			defer fixture.mu.Unlock()
			if len(fixture.requests) != scenario.initial+1 || fixture.ocrCalls != 1 {
				t.Fatalf("续审仅能补尚未发出的定焦请求：视觉 %d，OCR %d", len(fixture.requests), fixture.ocrCalls)
			}
			focusPrompt := fixture.requests[scenario.initial].Messages[0].Content.(string)
			if got := focusPrompt == topologyFormatRefocusPrompt; got != (scenario.initial == 2) {
				t.Fatalf("续审定焦须保留此前响应格式失败上下文：%q", focusPrompt)
			}
		})
	}
}

type beforeFocusInterruptedStore struct {
	memoryReviewCheckpoints
	before, interruptAt int
}

// BeforeRequest 用途 在定焦外送前模拟租约检查中断。
// 参数 ctx 为本次审核任务。
// 返回值 达到指定请求次数时模拟取消，其余使用真实任务状态。
func (store *beforeFocusInterruptedStore) BeforeRequest(ctx context.Context) error {
	store.before++
	if store.before == store.interruptAt {
		return context.Canceled
	}
	return ctx.Err()
}

// Save 用途 让测试检查点按生产 JSON 契约保存及恢复。
// 参数 ctx、key、result 为本次任务、检查点键和原始内容。
// 返回值 检查点序列化、恢复或保存错误。
func (store *beforeFocusInterruptedStore) Save(ctx context.Context, key string, result BatchResult) error {
	encoded, err := json.Marshal(result)
	if err != nil {
		return err
	}
	var stored BatchResult
	if err := json.Unmarshal(encoded, &stored); err != nil {
		return err
	}
	return store.memoryReviewCheckpoints.Save(ctx, key, stored)
}

// TestTopologyRefocusDoesNotRetryUnmarkedCurrentCheckpoint 验证旧版当前键的无标记局部结果不会二次外送。
// 参数 t 为回环图像 API 和原定焦版本检查点的测试上下文。
// 返回值 无。
func TestTopologyRefocusDoesNotRetryUnmarkedCurrentCheckpoint(t *testing.T) {
	fixture := newTopologyRefocusFixture(t, "", "", http.StatusGatewayTimeout)
	doc, image := topologyRefocusInput()
	store := memoryReviewCheckpoints{results: make(map[string]BatchResult)}
	key, _, err := fixture.model.visualCheckpoint(t.Context(), store, doc, image, true)
	if err != nil {
		t.Fatal(err)
	}
	store.results[key] = BatchResult{Checks: []Result{{RuleID: "assets", Status: "manual",
		TopologyStatus: topologyPartial, Evidence: []Evidence{{Kind: "image_location", Quote: "历史局部线索"}}}}}

	result, err := fixture.model.observeImage(t.Context(), doc, image, 0, store)
	if err != nil || result == nil || result.Ref.Kind != "image_location" || result.Ref.Quote != "历史局部线索" {
		t.Fatalf("无法确定定焦是否已外送时应保留历史局部线索：%+v，%v", result, err)
	}
	fixture.mu.Lock()
	defer fixture.mu.Unlock()
	if len(fixture.requests) != 0 || fixture.ocrCalls != 0 {
		t.Fatalf("旧版当前键的无标记检查点不允许重发：视觉 %d，OCR %d", len(fixture.requests), fixture.ocrCalls)
	}
}

// TestTopologyVisionTraceKeepsScopeForOCRAndRefocus 验证三次实拍调用保有同一裁切范围及调用用途。
// 参数 t 为回环视觉、OCR 和定焦供应商接口的测试上下文。
// 返回值 无。
func TestTopologyVisionTraceKeepsScopeForOCRAndRefocus(t *testing.T) {
	const first = `{"status":"partial","value":"边界可见一条连线"}`
	const focused = `{"status":"observed","value":"核心交换机连接到业务区"}`
	fixture := newTopologyRefocusFixture(t, first, focused, http.StatusOK)
	doc, image := topologyRefocusInput()
	var calls []Usage
	ctx := WithUsageObserver(t.Context(), func(_ context.Context, usage Usage) { calls = append(calls, usage) })
	if _, err := fixture.model.observeImage(ctx, doc, image, 0, nil); err != nil {
		t.Fatal(err)
	}
	if len(calls) != 3 || calls[0].Trace == nil || calls[1].Trace == nil || calls[2].Trace == nil {
		t.Fatalf("首次视觉、OCR 和定焦的实发调用都应可追踪：%+v", calls)
	}
	vision, ocr, refocus := calls[0].Trace, calls[1].Trace, calls[2].Trace
	if vision.ScopeKey == "" || vision.ScopeKey != ocr.ScopeKey || vision.ScopeKey != refocus.ScopeKey ||
		vision.RuleGroup != "topology-vision" || ocr.RuleGroup != "topology-ocr" ||
		refocus.RetryReason != "visual_refocus" || vision.CallID == ocr.CallID || vision.CallID == refocus.CallID {
		t.Fatalf("三个独立请求应关联同一个原图并保留阶段用途：视觉 %+v，OCR %+v，定焦 %+v", vision, ocr, refocus)
	}
}
