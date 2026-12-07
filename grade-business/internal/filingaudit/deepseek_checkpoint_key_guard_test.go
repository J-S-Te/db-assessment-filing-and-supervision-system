package filingaudit

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// TestReviewDocumentsToleratesMissingCheckpointKey 用途 验证材料指纹少于材料数时不越界中断批次。
// 参数 t 为回环模型测试上下文。
// 返回值 无。
func TestReviewDocumentsToleratesMissingCheckpointKey(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		raw, _ := io.ReadAll(req.Body)
		calls.Add(1)
		group := benchmarkGroupRequest(raw)
		writeScopedFixture(w, group.Rules, false)
	}))
	t.Cleanup(server.Close)
	config, err := readDeepSeekConfig(strings.NewReader(`{"global_model_concurrency":6}`))
	if err != nil {
		t.Fatal(err)
	}
	model := newDeepSeek(config.DeepSeekConfig, "fixture")
	model.endpoint = server.URL
	docs := []Document{
		auditFixture(form, "备案表.docx", benchmarkLines(120)...),
		auditFixture(report, "报告.docx", benchmarkLines(120)...),
	}
	store := memoryReviewCheckpoints{results: make(map[string]BatchResult)}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	reviewed, err := model.reviewDocuments(ctx, docs, Unit{},
		func(string, []MaterialReview, int) error { return nil },
		&BatchResult{}, store, []string{"only-one-key"})
	if err != nil {
		t.Fatalf("材料指纹不足时不应中断审核：%v", err)
	}
	if len(reviewed) != len(docs) || !reusableRuleChecks(reviewed[0].checks, Rules()) ||
		!reusableRuleChecks(reviewed[1].checks, Rules()) {
		t.Fatalf("两份材料都应形成完整规则回执，实际结果 %d", len(reviewed))
	}
	if calls.Load() == 0 {
		t.Fatal("应实际发出模型请求")
	}
}
