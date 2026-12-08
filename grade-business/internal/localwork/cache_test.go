package localwork

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type observedWaitContext struct {
	context.Context
	waiting chan struct{}
}

// Done 用途 通知测试同步点已经进入等待共享任务结果。
// 参数 无，接收者持有等待通知通道和原上下文。
// 返回值 原上下文的取消信号。
func (ctx observedWaitContext) Done() <-chan struct{} {
	close(ctx.waiting)
	return ctx.Context.Done()
}

// TestCacheSharesInFlightAndRespectsWaiterCancellation 用途 验证同键合并和等待者独立取消。
// 参数 t 为可控发起任务和等待者并发测试上下文。
// 返回值 无；重复执行、取消发起方或丢失成功结果时失败。
func TestCacheSharesInFlightAndRespectsWaiterCancellation(t *testing.T) {
	cache := NewCache[string, int](100, 2, time.Minute)
	var count atomic.Int32
	started, release := make(chan struct{}), make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	defer unblock()
	work := func() (int, int, error) {
		if count.Add(1) == 1 {
			close(started)
			<-release
		}
		return 42, 80, nil
	}
	type result struct {
		value int
		err   error
	}
	launch := func(ctx context.Context) <-chan result {
		out := make(chan result, 1)
		go func() {
			value, err := cache.Compute(ctx, "same-digest", work)
			out <- result{value, err}
		}()
		return out
	}
	leader := launch(t.Context())
	<-started
	cancellable, cancel := context.WithCancel(t.Context())
	defer cancel()
	cancelWait := observedWaitContext{cancellable, make(chan struct{})}
	canceled := launch(cancelWait)
	select {
	case <-cancelWait.waiting:
	case outcome := <-canceled:
		t.Fatalf("同键等待者不应独立执行：%+v", outcome)
	}
	cancel()
	if outcome := <-canceled; !errors.Is(outcome.err, context.Canceled) {
		t.Fatalf("等待者应单独收到取消：%+v", outcome)
	}
	waiting := observedWaitContext{t.Context(), make(chan struct{})}
	follower := launch(waiting)
	select {
	case <-waiting.waiting:
	case outcome := <-follower:
		t.Fatalf("首个任务仍在运行，等待者提前结清：%+v", outcome)
	}
	unblock()
	for _, call := range []<-chan result{leader, follower, launch(t.Context())} {
		if outcome := <-call; outcome.value != 42 || outcome.err != nil {
			t.Fatalf("各调用应共享已结清结果：%+v", outcome)
		}
	}
	if count.Load() != 1 {
		t.Fatalf("同一输入实际执行了 %d 次", count.Load())
	}
}

// TestCacheEvictsOnByteLimitAndRetriesFailures 用途 验证缓存上限与失败重试。
// 参数 t 为本机缓存测试上下文。
// 返回值 无，过量缓存或临时错误被持久复用时失败。
func TestCacheEvictsOnByteLimitAndRetriesFailures(t *testing.T) {
	cache := NewCache[string, int](100, 2, time.Minute)
	calls := 0
	busy := errors.New("暂不可读")
	fixture := func() (int, int, error) {
		calls++
		if calls == 1 {
			return 0, 0, busy
		}
		return calls, 80, nil
	}
	ctx := t.Context()
	if _, err := cache.Compute(ctx, "a", fixture); !errors.Is(err, busy) {
		t.Fatalf("应向调用方返回临时错误：%v", err)
	}
	for _, key := range []string{"a", "b", "a"} {
		if _, err := cache.Compute(ctx, key, fixture); err != nil {
			t.Fatal(err)
		}
	}
	if calls != 4 {
		t.Fatalf("失败必须可重试，容量超限必须重新解析，实际执行 %d 次", calls)
	}
}
