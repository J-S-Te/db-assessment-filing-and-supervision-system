package filingaudit

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// TestDocumentGroupsUseIndependentConcurrency 用途 核对单件分组全部发出且第二次运行复用缓存。
// 参数 t 为受控模型服务的测试上下文。
// 返回值 无。
func TestDocumentGroupsUseIndependentConcurrency(t *testing.T) {
	var calls, inFlight, peak atomic.Int32
	second := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		active := inFlight.Add(1)
		defer inFlight.Add(-1)
		for current := peak.Load(); active > current && !peak.CompareAndSwap(current, active); current = peak.Load() {
		}
		switch calls.Add(1) {
		case 1:
			select {
			case <-second:
			case <-time.After(500 * time.Millisecond):
			}
		case 2:
			close(second)
		}
		raw, _ := io.ReadAll(req.Body)
		group, _ := readGroupFixture(t, raw)
		writeScopedFixture(w, group.Rules, false)
	}))
	t.Cleanup(server.Close)
	model := newDeepSeek(defaultDeepSeekConfig(), "fixture")
	model.endpoint = server.URL
	doc := auditFixture(report, "合成报告.docx", "定级对象名称：合成系统")
	store := memoryReviewCheckpoints{results: make(map[string]BatchResult)}
	for range 2 {
		ctx := withDocumentWindowCoverage(t.Context(), make(documentWindowCoverage))
		result, err := model.reviewDocumentGroups(ctx, doc, Unit{}, "document", store, BatchResult{}, nil)
		if err != nil || !reusableRuleChecks(result.Checks, Rules()) {
			t.Fatalf("应在续审中保留完整规则目录，实际结果 %d，错误 %v", len(result.Checks), err)
		}
	}
	if peak.Load() > 6 || calls.Load() != int32(len(auditRuleGroups)) {
		t.Fatalf("规则组应并行启动且缓存命中不得再发出，峰值 %d，调用 %d", peak.Load(), calls.Load())
	}
}

// TestComparisonRejectsUnchangedWireAcrossClaims 用途 验证同一批次确认拒绝的补审原请求和纠正请求不再出站。
// 参数 t 为拥有独立请求记录的模型测试上下文。
// 返回值 无。
func TestComparisonRejectsUnchangedWireAcrossClaims(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		writeScopedFixture(w, nil, true)
	}))
	t.Cleanup(server.Close)
	model := newDeepSeek(defaultDeepSeekConfig(), "fixture")
	model.endpoint = server.URL
	store := memoryReviewCheckpoints{results: make(map[string]BatchResult)}
	send := func(ctx context.Context, source string) error {
		payload, _ := json.Marshal(reviewFollowup{Rules: []Rule{{ID: "object_number"}},
			Stage: "cross_check", Sources: []promptSource{{ID: "S1", Text: source}}})
		wire, _ := json.Marshal(completionInput{Messages: []aiMessage{
			{"system", "核对原件"}, {"user", "{}"}, {"assistant", "{}"}, {"user", string(payload)},
		}})
		return model.runConversationRequest(ctx, ComparingMaterials, wire, store, func([]byte) (bool, error) {
			return true, nil
		})
	}
	job := WithSummaryOutputResumeJob(t.Context(), "case-1")
	send(withUsageScope(job, "first", ""), "原件甲")
	repeated := send(withUsageScope(job, "another-checkpoint", ""), "原件甲")
	incomplete := errors.Join(ErrSummaryIncomplete, repeated)
	if !errors.Is(repeated, errUnchangedComparisonEvidence) || IsRetryableReviewGap(incomplete) ||
		!IsRetryableReviewGap(errors.Join(incomplete, modelInvalid)) {
		t.Fatalf("应保留已耗尽的技术缺项并允许其他可恢复审核继续：%v", repeated)
	}
	if calls.Load() != 2 {
		t.Errorf("同一批次两个已拒绝负载只能各发一次，实际 %d", calls.Load())
	}
	send(job, "原件乙")
	send(WithSummaryOutputResumeJob(t.Context(), "case-2"), "原件甲")
	other := auditFixture(report, "另一份定级报告.docx", "同名对象不同原件")
	send(withComparisonAttemptMaterials(job, other, nil), "原件甲")
	if calls.Load() != 8 {
		t.Errorf("改变原文或进入另一批次应当继续取证，实际 %d", calls.Load())
	}
}

// TestSummaryGroupReusesUnchangedRuleInput 用途 验证其他组的续审只重算实际变化的终审规则组。
// 参数 t 为独立组检查点的测试上下文。
// 返回值 无。
func TestSummaryGroupReusesUnchangedRuleInput(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		calls.Add(1)
		raw, _ := io.ReadAll(req.Body)
		group, _ := readGroupFixture(t, raw)
		writeScopedFixture(w, group.Rules, false)
	}))
	t.Cleanup(server.Close)
	model := newDeepSeek(defaultDeepSeekConfig(), "fixture")
	model.endpoint = server.URL
	store := memoryReviewCheckpoints{results: make(map[string]BatchResult)}
	rules := selectedAuditRuleGroups([]Rule{{ID: "business_description"}})[0].selectedRules()
	for _, entry := range []struct {
		whole, quote string
		renumber     bool
	}{
		{"first", "本报告明确服务内部人员", false}, {"other-group-changed", "本报告明确服务内部人员", true},
		{"source-changed", "本报告明确服务公众", false},
	} {
		doc := auditFixture(report, "报告.docx", "第1段"+entry.quote)
		file := reviewedDocument{doc: doc, checks: []Result{{RuleID: rules[0].ID, Status: "manual",
			Message: "需核对服务对象", Evidence: []Evidence{doc.evidenceAt(doc.Lines[0].Location, entry.quote)}}}}
		reviews, sources := summarySources([]reviewedDocument{file})
		if entry.renumber {
			for i := range sources {
				sources[i].Prompt.ID = "new-" + sources[i].Prompt.ID
			}
			for i := range reviews[0].Checks[0].Evidence {
				ref := &reviews[0].Checks[0].Evidence[i]
				ref.SourceID = "new-" + ref.SourceID
			}
		}
		checks, err := model.summarizeGroups(t.Context(), reviews, sources, rules, nil, Unit{}, entry.whole, store)
		if err != nil || !reusableRuleChecks(checks, rules) {
			t.Fatalf("结论数 %d，错误 %v", len(checks), err)
		}
	}
	if calls.Load() != 2 {
		t.Fatalf("只允许首发和来源真正改变时出站，实际 %d", calls.Load())
	}
}

// TestDenseWordReviewSplitsBeforeFirstCall 用途 验证实际整件请求高风险时直接分组并完成全部规则。
// 参数 t 为短原文、密集证据和模拟服务环境。
// 返回值 无。
func TestDenseWordReviewSplitsBeforeFirstCall(t *testing.T) {
	var whole atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		raw, _ := io.ReadAll(req.Body)
		group, grouped := readGroupFixture(t, raw)
		if !grouped {
			whole.Add(1)
		}
		writeScopedFixture(w, group.Rules, false)
	}))
	t.Cleanup(server.Close)
	model := newDeepSeek(defaultDeepSeekConfig(), "fixture")
	model.endpoint = server.URL
	lines := make([]string, 64)
	for i := range lines {
		lines[i] = strings.Repeat("系统业务证据及资产范围", 6)
	}
	doc := auditFixture(report, "密集原件.docx", lines...)
	result := model.reviewOneDocument(t.Context(), 0, doc, Unit{}, false, "dense", nil,
		make(chan documentReviewEvent, 30))
	if result.err != nil || !reusableRuleChecks(result.checks, Rules()) || whole.Load() != 0 {
		t.Fatalf("短原件的高风险负载应直接分组，整件 %d 次、回执 %d、错误 %v", whole.Load(), len(result.checks), result.err)
	}
}

// TestComparisonTransportFailureCanRetry 用途 保留同一轮模型暂态故障后的补审能力。
// 参数 t 为首次拒绝连接后恢复的回环模型测试上下文。
// 返回值 无。
func TestComparisonTransportFailureCanRetry(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if calls.Add(1) == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		writeScopedFixture(w, nil, true)
	}))
	t.Cleanup(server.Close)
	model := newDeepSeek(defaultDeepSeekConfig(), "fixture")
	model.endpoint = server.URL
	store := memoryReviewCheckpoints{results: make(map[string]BatchResult)}
	job := WithSummaryOutputResumeJob(t.Context(), "case-interrupted")
	payload, _ := json.Marshal(reviewFollowup{Rules: []Rule{{ID: "object_number"}}, Stage: "cross_check"})
	wire, _ := json.Marshal(completionInput{Messages: []aiMessage{
		{"system", "核对原件"}, {"user", "{}"}, {"assistant", "{}"}, {"user", string(payload)},
	}})
	validate := func([]byte) (bool, error) { return false, nil }
	if first := model.runConversationRequest(job, ComparingMaterials, wire, store, validate); !errors.Is(first, modelUnavailable) {
		t.Fatalf("首次应报告暂态错误：%v", first)
	}
	if second := model.runConversationRequest(job, ComparingMaterials, wire, store, validate); second != nil || calls.Load() != 2 {
		t.Fatalf("恢复后应发出一次请求并核验，实际 %d 次、%v", calls.Load(), second)
	}
}

// TestConfiguredIndependentReviewScheduler 用途 验证独审分组实际使用配置名额且保留已完成检查点。
// 参数 t 为隔离的本机模拟模型服务测试上下文。
// 返回值 无。
func TestConfiguredIndependentReviewScheduler(t *testing.T) {
	for _, scenario := range []struct {
		name, input string
		limit       int32
		documents   int
	}{
		{"默认全部组", `{}`, 5, 1},
		{"显式三路", `{"independent_review_concurrency":3}`, 3, 1},
		{"显式四路", `{"independent_review_concurrency":4}`, 4, 10},
		{"固定一路", `{"independent_review_concurrency":1}`, 1, 10},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			verifyIndependentReviewPeak(t, scenario.input, scenario.limit, scenario.documents)
		})
	}
}

// verifyIndependentReviewPeak 用途 在实际 HTTP 出站边界观察独审并发和续跑复用。
// 参数 t、input、limit 为测试上下文、JSON 参数和预期最高请求并发，documents 为同批材料份数。
// 返回值 无。
func verifyIndependentReviewPeak(t *testing.T, input string, limit int32, documents int) {
	t.Helper()
	config, err := readDeepSeekConfig(strings.NewReader(input))
	if err != nil {
		t.Fatal(err)
	}
	var calls, inFlight, peak atomic.Int32
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		raw, _ := io.ReadAll(req.Body)
		group, _ := readGroupFixture(t, raw)
		active := inFlight.Add(1)
		defer inFlight.Add(-1)
		for old := peak.Load(); active > old && !peak.CompareAndSwap(old, active); old = peak.Load() {
		}
		call := calls.Add(1)
		if call == limit {
			close(release)
		}
		if call <= limit {
			select {
			case <-release:
			case <-req.Context().Done():
				return
			}
		}
		writeScopedFixture(w, group.Rules, false)
	}))
	t.Cleanup(server.Close)
	model := newDeepSeek(config.DeepSeekConfig, "fixture")
	model.endpoint = server.URL
	lines := make([]string, 64)
	for index := range lines {
		lines[index] = strings.Repeat("系统范围和独审证据", 8)
	}
	docs, keys := make([]Document, documents), make([]string, documents)
	for index := range docs {
		docs[index] = auditFixture(report, "合成定级报告-"+strconv.Itoa(index)+".docx", lines...)
		keys[index] = "document-" + strconv.Itoa(index)
	}
	store := memoryReviewCheckpoints{results: make(map[string]BatchResult)}
	// race 检测下串行回环请求会放大耗时，deadline 留出足够余量。
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	progress := func(string, []MaterialReview, int) error { return nil }
	for range 2 {
		result, err := model.reviewDocuments(ctx, docs, Unit{}, progress, &BatchResult{}, store, keys)
		if err != nil || len(result) != documents || !reusableRuleChecks(result[0].checks, Rules()) {
			t.Fatalf("独审未形成完整规则回执，结果数 %d，错误 %v", len(result), err)
		}
	}
	if peak.Load() != limit || calls.Load() != int32(documents*len(auditRuleGroups)) {
		t.Fatalf("独审峰值 %d，请求 %d", peak.Load(), calls.Load())
	}
}

// TestIndependentReviewConcurrencyValidation 用途 核对配置范围和证据缓存兼容性。
// 参数 t 为本地配置测试上下文。
// 返回值 无。
func TestIndependentReviewConcurrencyValidation(t *testing.T) {
	for _, input := range []string{`{"independent_review_concurrency":-1}`, `{"independent_review_concurrency":5}`} {
		if _, err := readDeepSeekConfig(strings.NewReader(input)); err == nil {
			t.Errorf("并发配置超出范围：%s", input)
		}
	}
	config, err := readDeepSeekConfig(strings.NewReader(`{"independent_review_concurrency":4}`))
	if err != nil {
		t.Fatal(err)
	}
	four := newDeepSeek(config.DeepSeekConfig, "fixture")
	config.IndependentReviewConcurrency = 0
	defaultModel := newDeepSeek(config.DeepSeekConfig, "fixture")
	if four.independentReviewLimit() != 4 || defaultModel.independentReviewLimit() != 0 ||
		four.Profile() != defaultModel.Profile() {
		t.Fatal("调度配置应生效且不改变已核验结果的复用条件")
	}
}
