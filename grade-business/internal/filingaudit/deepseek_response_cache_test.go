package filingaudit

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
)

// TestModelResponseCacheSingleFlight 验证并发相同请求只允许一个实际发送。
func TestModelResponseCacheSingleFlight(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		_, _ = w.Write([]byte(visualCompletionFixture(`{"items":[]}`)))
	}))
	defer server.Close()
	model := newDeepSeek(defaultDeepSeekConfig(), "fixture-key")
	model.endpoint = server.URL
	body := []byte(`{}`)
	validate := func([]byte) (bool, error) { return false, nil }
	var group sync.WaitGroup
	results := make([][]byte, 2)
	errs := make([]error, 2)
	for index := range results {
		group.Add(1)
		go func(index int) {
			defer group.Done()
			results[index], errs[index] = model.complete(context.Background(), body, validate)
		}(index)
	}
	group.Wait()
	if errs[0] != nil || errs[1] != nil {
		t.Fatalf("并发请求失败：%v %v", errs[0], errs[1])
	}
	if string(results[0]) != string(results[1]) {
		t.Fatal("并发请求未复用同一回包")
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("并发相同请求实际发送 %d 次，期望 1 次", got)
	}
}

// TestModelResponseCacheSingleFlightInvalid 验证并发相同请求共享无效结果且不重复发送。
func TestModelResponseCacheSingleFlightInvalid(t *testing.T) {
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
	var group sync.WaitGroup
	errs := make([]error, 2)
	for index := range errs {
		group.Add(1)
		go func(index int) {
			defer group.Done()
			_, errs[index] = model.complete(context.Background(), body, validate)
		}(index)
	}
	group.Wait()
	if errs[0] == nil || errs[1] == nil {
		t.Fatalf("空回包应报错：%v %v", errs[0], errs[1])
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("并发无效请求实际发送 %d 次，期望 1 次", got)
	}
}

// TestModelResponseCacheAllowsSequentialRetry 验证已完成的请求不会阻断后续需要重新取样的重试。
func TestModelResponseCacheAllowsSequentialRetry(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		_, _ = w.Write([]byte(visualCompletionFixture(`{"items":[]}`)))
	}))
	defer server.Close()
	model := newDeepSeek(defaultDeepSeekConfig(), "fixture-key")
	model.endpoint = server.URL
	body := []byte(`{}`)
	validate := func([]byte) (bool, error) { return false, nil }
	if _, err := model.complete(context.Background(), body, validate); err != nil {
		t.Fatal(err)
	}
	if _, err := model.complete(context.Background(), body, validate); err != nil {
		t.Fatal(err)
	}
	if got := calls.Load(); got != 2 {
		t.Fatalf("顺序重试实际发送 %d 次，期望 2 次", got)
	}
}
