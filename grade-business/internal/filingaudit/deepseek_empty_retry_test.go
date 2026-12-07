package filingaudit

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

// TestModelResponseCacheSuppressesSequentialEmptyAttempt 验证空正文首次尝试后不再原样重发，已标记重试仍可发送。
func TestModelResponseCacheSuppressesSequentialEmptyAttempt(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		_, _ = w.Write([]byte(visualCompletionFixture("")))
	}))
	defer server.Close()
	model := newDeepSeek(defaultDeepSeekConfig(), "fixture-key")
	model.endpoint = server.URL
	body := []byte(`{}`)
	validate := func(raw []byte) (bool, error) {
		if len(raw) == 0 {
			return false, modelIncomplete
		}
		return false, nil
	}
	if _, err := model.complete(context.Background(), body, validate); err == nil {
		t.Fatal("空回包应报错")
	}
	if _, err := model.complete(context.Background(), body, validate); err == nil {
		t.Fatal("相同空请求应快速失败")
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("空请求实际发送 %d 次，期望 1 次", got)
	}
	retryCtx := withUsageAttempt(context.Background(), nil, 2, "output_limit", 0)
	if _, err := model.complete(retryCtx, body, validate); err == nil {
		t.Fatal("重试仍应返回空回包错误")
	}
	if got := calls.Load(); got != 2 {
		t.Fatalf("已标记重试应允许发送，实际 %d 次", got)
	}
}
