package filingaudit

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestCheckpointReusesUnchangedObjectOnly 用途 验证多对象材料只重发变化对象的规则组，未变对象不再重审。
// 参数 t 为回环模型与共享检查点测试上下文。
// 返回值 无。
func TestCheckpointReusesUnchangedObjectOnly(t *testing.T) {
	var mu sync.Mutex
	var bodies []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		raw, _ := io.ReadAll(req.Body)
		mu.Lock()
		bodies = append(bodies, string(raw))
		mu.Unlock()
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
	store := memoryReviewCheckpoints{results: make(map[string]BatchResult)}
	reportA := auditFixture(report, "甲业务系统定级报告.docx", benchmarkLines(200)...)
	reportB := auditFixture(report, "乙业务系统定级报告.docx", benchmarkLines(200)...)
	keys := []string{"key-甲", "key-乙"}
	run := func(docs []Document, keys []string) {
		ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
		defer cancel()
		if _, err := model.reviewDocuments(ctx, docs, Unit{},
			func(string, []MaterialReview, int) error { return nil },
			&BatchResult{}, store, keys); err != nil {
			t.Fatalf("独立审核失败：%v", err)
		}
	}
	run([]Document{reportA, reportB}, keys)
	first := len(bodies)
	if first != 2*len(auditRuleGroups) {
		t.Fatalf("首轮应各发 %d 组，实际 %d", len(auditRuleGroups), first)
	}

	// 同材料同 job 重领：两份材料都应命中检查点，不再发出模型请求。
	run([]Document{reportA, reportB}, keys)
	if got := len(bodies) - first; got != 0 {
		t.Fatalf("相同材料不应重审，实际新增 %d 次请求", got)
	}

	// 仅乙报告材料版本变化：只重算乙，甲不得重审。
	changedB := reportB
	changedB.FileName = "乙业务系统定级报告-修订.docx"
	before := len(bodies)
	run([]Document{reportA, changedB}, []string{"key-甲", "key-乙-修订"})
	additions := bodies[before:]
	if len(additions) != len(auditRuleGroups) {
		t.Fatalf("只应重算变化的乙报告 %d 组，实际 %d", len(auditRuleGroups), len(additions))
	}
	for _, body := range additions {
		if strings.Contains(body, "甲业务系统") {
			t.Fatalf("甲对象未变化却再次送审：%s", body[:min(len(body), 200)])
		}
	}
}
