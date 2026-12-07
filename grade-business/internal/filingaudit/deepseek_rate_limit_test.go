package filingaudit

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

// TestCompleteRetriesRateLimit 验证 429 后按退避重试一次并返回成功回包。
func TestCompleteRetriesRateLimit(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if calls.Add(1) == 1 {
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		_, _ = w.Write([]byte(visualCompletionFixture(`{"items":[]}`)))
	}))
	defer server.Close()
	model := newDeepSeek(defaultDeepSeekConfig(), "fixture-key")
	model.endpoint = server.URL
	raw, err := model.complete(context.Background(), []byte(`{}`), nil)
	if err != nil {
		t.Fatalf("429 重试后仍失败：%v", err)
	}
	if string(raw) != `{"items":[]}` {
		t.Fatalf("回包不正确：%q", raw)
	}
	if got := calls.Load(); got != 2 {
		t.Fatalf("429 后应发送 2 次，实际 %d 次", got)
	}
}
