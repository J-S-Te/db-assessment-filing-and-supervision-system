package filingaudit

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// TestCaseModelConcurrencyValidation 用途 核对单案名额取值范围且不改变检查点复用条件。
func TestCaseModelConcurrencyValidation(t *testing.T) {
	for _, input := range []string{`{"case_model_concurrency":-1}`, `{"case_model_concurrency":5}`} {
		if _, err := readDeepSeekConfig(strings.NewReader(input)); err == nil {
			t.Errorf("单案并发配置超出范围：%s", input)
		}
	}
	config, err := readDeepSeekConfig(strings.NewReader(`{"case_model_concurrency":2}`))
	if err != nil {
		t.Fatal(err)
	}
	limited := newDeepSeek(config.DeepSeekConfig, "fixture")
	plain := newDeepSeek(defaultDeepSeekConfig(), "fixture")
	if limited.Profile() != plain.Profile() {
		t.Error("单案调度配置不得改变已核验结果的复用条件")
	}
	if plain.provider == nil || plain.provider.caseLimit != 0 {
		t.Error("未配置单案名额时应保持原有全局调度")
	}
}

// TestCaseModelConcurrencyCapsOneCase 用途 验证单案名额独立于独审分组数限制实际出站并发。
func TestCaseModelConcurrencyCapsOneCase(t *testing.T) {
	for _, input := range []string{
		`{"case_model_concurrency":2}`,
		`{"case_model_concurrency":2,"independent_review_concurrency":4}`,
		`{"case_model_concurrency":1}`,
	} {
		t.Run(input, func(t *testing.T) {
			limit := int32(2)
			if strings.Contains(input, `"case_model_concurrency":1`) {
				limit = 1
			}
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
				lines[index] = strings.Repeat("单案名额与原审核证据", 8)
			}
			doc := auditFixture(report, "合成定级报告.docx", lines...)
			docs, keys := []Document{doc}, []string{"document-case-limit"}
			store := memoryReviewCheckpoints{results: make(map[string]BatchResult)}
			ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
			defer cancel()
			progress := func(string, []MaterialReview, int) error { return nil }
			result, err := model.reviewDocuments(ctx, docs, Unit{}, progress, &BatchResult{}, store, keys)
			if err != nil || len(result) != 1 || !reusableRuleChecks(result[0].checks, Rules()) {
				t.Fatalf("单案名额下应形成完整规则回执，结果数 %d，错误 %v", len(result), err)
			}
			if peak.Load() != limit || calls.Load() != int32(len(auditRuleGroups)) {
				t.Fatalf("单案在途峰值 %d，请求 %d，期望峰值 %d", peak.Load(), calls.Load(), limit)
			}
		})
	}
}

// TestCaseModelConcurrencySharedAcrossCases 用途 验证单案名额与全局名额叠加后各自生效。
func TestCaseModelConcurrencySharedAcrossCases(t *testing.T) {
	queue := newProviderAdmissionForCase(3, 2)
	if queue == nil {
		t.Fatal("启用单案名额后应建立共享准入")
	}
	var mu sync.Mutex
	activeByJob := map[uint64]int{}
	var total, totalPeak, perJobPeak int32
	var workers sync.WaitGroup
	for _, job := range []uint64{1, 2} {
		for range 3 {
			workers.Go(func() {
				ticket, err := queue.acquire(t.Context(), job)
				if err != nil {
					return
				}
				mu.Lock()
				activeByJob[job]++
				current := int32(activeByJob[job])
				if current > perJobPeak {
					perJobPeak = current
				}
				now := atomic.AddInt32(&total, 1)
				for old := atomic.LoadInt32(&totalPeak); now > old && !atomic.CompareAndSwapInt32(&totalPeak, old, now); old = atomic.LoadInt32(&totalPeak) {
				}
				mu.Unlock()
				time.Sleep(10 * time.Millisecond)
				mu.Lock()
				activeByJob[job]--
				atomic.AddInt32(&total, -1)
				mu.Unlock()
				queue.release(ticket)
			})
		}
	}
	workers.Wait()
	if perJobPeak > 2 || totalPeak > 3 {
		t.Fatalf("单案峰值 %d，全局峰值 %d", perJobPeak, totalPeak)
	}
	if perJobPeak != 2 {
		t.Fatalf("两个案件应各自取得两路并行，实际单案峰值 %d", perJobPeak)
	}
}

// TestConfiguredStageLimitPreservesGlobalCap 用途 验证独审名额叠加在共享名额上，不再为每案复制独立名额。
func TestConfiguredStageLimitPreservesGlobalCap(t *testing.T) {
	config, err := readDeepSeekConfig(strings.NewReader(
		`{"global_model_concurrency":3,"independent_review_concurrency":2}`))
	if err != nil {
		t.Fatal(err)
	}
	var calls, inFlight, peak atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		raw, _ := io.ReadAll(req.Body)
		group := benchmarkGroupRequest(raw)
		active := inFlight.Add(1)
		defer inFlight.Add(-1)
		for old := peak.Load(); active > old && !peak.CompareAndSwap(old, active); old = peak.Load() {
		}
		calls.Add(1)
		time.Sleep(30 * time.Millisecond)
		writeScopedFixture(w, group.Rules, false)
	}))
	t.Cleanup(server.Close)
	model := newDeepSeek(config.DeepSeekConfig, "fixture")
	model.endpoint = server.URL
	run := func(name string) error {
		doc := auditFixture(report, name, benchmarkLines(200)...)
		store := memoryReviewCheckpoints{results: make(map[string]BatchResult)}
		ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
		defer cancel()
		_, err := model.reviewDocuments(ctx, []Document{doc}, Unit{},
			func(string, []MaterialReview, int) error { return nil }, &BatchResult{}, store, []string{"k-" + name})
		return err
	}
	start := make(chan struct{})
	var wg sync.WaitGroup
	errs := make([]error, 2)
	for index, name := range []string{"甲案例.docx", "乙案例.docx"} {
		wg.Go(func() {
			<-start
			errs[index] = run(name)
		})
	}
	close(start)
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			t.Fatalf("并发审核失败：%v", err)
		}
	}
	if peak.Load() > 3 {
		t.Fatalf("两个案件合计在途峰值 %d，超过全局名额 3", peak.Load())
	}
	if calls.Load() != int32(2*len(auditRuleGroups)) {
		t.Fatalf("两个案件应各发 %d 次请求，实际 %d", len(auditRuleGroups), calls.Load())
	}
}
