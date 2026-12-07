package filingaudit

import (
	"context"
	"log/slog"
	"sync"
)

type exactWorkResult[T any] struct {
	done  chan struct{}
	value T
	err   error
}

// exactReviewWork 在本批次内合并相同语义、范围及必读上下文的在途执行。
type exactReviewWork[T any] struct {
	mu      sync.Mutex
	running map[string]*exactWorkResult[T]
}

// run 用途 在取得模型并发位之前等待已开始的完全相同审核任务。
// 参数 ctx、role、scope 为批次上下文、审核职责及包含原件、规则和实际输入的摘要，execute 执行原流程。
// 返回值 审核结果和调用错误。等待者可取消，发起方在原流程结清后返回。
func (work *exactReviewWork[T]) run(ctx context.Context, role, scope string, execute func() (T, error)) (T, error) {
	if work == nil || scope == "" {
		return execute()
	}
	var zero T
	if err := ctx.Err(); err != nil {
		return zero, err
	}
	key, _ := fingerprint(role, scope)
	work.mu.Lock()
	if entry := work.running[key]; entry != nil {
		work.mu.Unlock()
		slog.DebugContext(ctx, "复用完全相同的在途审核", "role", role, "logicalTaskId", key)
		select {
		case <-ctx.Done():
			return zero, ctx.Err()
		case <-entry.done:
			return entry.value, entry.err
		}
	}
	if work.running == nil {
		work.running = make(map[string]*exactWorkResult[T])
	}
	entry := &exactWorkResult[T]{done: make(chan struct{})}
	work.running[key] = entry
	work.mu.Unlock()

	defer func() {
		work.mu.Lock()
		defer work.mu.Unlock()
		delete(work.running, key)
		close(entry.done)
	}()
	entry.value, entry.err = execute()
	return entry.value, entry.err
}
