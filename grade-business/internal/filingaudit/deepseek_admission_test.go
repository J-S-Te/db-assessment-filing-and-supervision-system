package filingaudit

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// TestGlobalAuditAdmissionLimitsModelRequests 用途 确认共享客户端的实际出站请求服从全局名额。
// 参数 t 为控制供应商响应时序的回环测试上下文。
// 返回值 无。
func TestGlobalAuditAdmissionLimitsModelRequests(t *testing.T) {
	arrivals := make(chan struct{}, 2)
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		arrivals <- struct{}{}
		select {
		case <-release:
			_, _ = w.Write([]byte(visualCompletionFixture("{}")))
		case <-r.Context().Done():
		}
	}))
	defer server.Close()
	defer close(release)
	config := defaultDeepSeekConfig()
	if err := json.Unmarshal([]byte(`{"global_model_concurrency":1}`), &config); err != nil {
		t.Fatal(err)
	}
	model := newDeepSeek(config, "fixture-key")
	model.endpoint = server.URL
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	done := make(chan error, 2)
	run := func() {
		_, err := model.complete(ctx, []byte("{}"), nil)
		done <- err
	}
	go run()
	select {
	case <-arrivals:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	go run()
	select {
	case <-arrivals:
		t.Fatal("第一条请求未结算时，第二条已占用唯一全局名额")
	case <-time.After(40 * time.Millisecond):
	}
	release <- struct{}{}
	select {
	case <-arrivals:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	release <- struct{}{}
	for range 2 {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
}

// TestGlobalAdmissionRecordsActualReleaseAndCancelledWait 用途 验证发出请求及取消前排队具有各自实际时点。
// 参数 t 为单名额的本地模型回环和两份独立案件。
// 返回值 无。
func TestGlobalAdmissionRecordsActualReleaseAndCancelledWait(t *testing.T) {
	arrived := make(chan struct{}, 2)
	finish := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		arrived <- struct{}{}
		select {
		case <-finish:
			_, _ = w.Write([]byte(visualCompletionFixture("{}")))
		case <-r.Context().Done():
		}
	}))
	defer server.Close()
	config := defaultDeepSeekConfig()
	config.GlobalModelConcurrency = 1
	model := newDeepSeek(config, "fixture-key")
	model.endpoint = server.URL
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	events := make(chan ModelAdmissionEvent, 2)
	usage := make(chan Usage, 2)
	ctx = WithModelAdmissionObserver(WithUsageObserver(ctx, func(_ context.Context, row Usage) {
		usage <- row
	}), func(event ModelAdmissionEvent) { events <- event })
	done := make(chan error, 2)
	go func() {
		_, err := model.complete(withUsageStage(ctx, ReviewingMaterials), []byte("{}"), nil)
		done <- err
	}()
	select {
	case <-arrived:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	waiting, stopWaiting := context.WithCancel(ctx)
	defer stopWaiting()
	go func() {
		_, err := model.complete(withUsageStage(waiting, ComparingMaterials), []byte("{}"), nil)
		done <- err
	}()
	for {
		model.provider.mu.Lock()
		waitingCount := len(model.provider.pending)
		model.provider.mu.Unlock()
		if waitingCount == 1 {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("第二案件未在共享名额前排队")
		case <-time.After(time.Millisecond):
		}
	}
	stopWaiting()
	cancelled := <-events
	if cancelled.QueueEndedMS < cancelled.QueuedMS || cancelled.AcquiredMS != 0 || cancelled.ReleasedMS != 0 ||
		cancelled.Outcome != "cancelled_before_request" || cancelled.Stage != ComparingMaterials {
		t.Fatalf("取消前等待不可伪装为供应商请求：%+v", cancelled)
	}
	close(finish)
	returned, metered := <-events, <-usage
	if returned.ID == "" || metered.Trace.GlobalAdmissionID != returned.ID ||
		returned.AcquiredMS < returned.QueuedMS || returned.ReleasedMS < metered.Trace.ResponseEndedUnixMS ||
		returned.QueueEndedMS != returned.AcquiredMS {
		t.Fatalf("实际发包应能连接到归还名额的时点：%+v，%+v", returned, metered.Trace)
	}
	if err := <-done; err != context.Canceled {
		t.Fatalf("等待取消应保留原错误，实际 %v", err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}
