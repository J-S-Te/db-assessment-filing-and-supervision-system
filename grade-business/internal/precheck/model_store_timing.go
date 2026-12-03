package precheck

import (
	"context"
	"log/slog"
	"sync/atomic"
	"time"
)

const (
	modelInputCheck = iota
	modelCheckpointRead
	modelCheckpointWrite
	modelBudgetReserve
	modelUsageWrite
	modelStoreOperationCount
)

type modelStoreTiming struct {
	calls, elapsedNS atomic.Int64
}

// noteModelStoreTime 用途 累计本次领取的数据库相关操作开销，包含连接等待。
// 参数 operation 为已有存储操作，started 为调用开始时刻。
// 返回值 无。操作耗时可重叠，日志统计各次开销之和。
func (run *aiExecution) noteModelStoreTime(operation int, started time.Time) {
	if run.modelStoreTimings == nil {
		return
	}
	timing := &run.modelStoreTimings[operation]
	timing.calls.Add(1)
	timing.elapsedNS.Add(time.Since(started).Nanoseconds())
}

// logModelStoreTiming 用途 单独记录一次模型任务领取中数据库调用的数量和耗时。
// 参数 ctx 为任务上下文，入日志只使用任务标识和计数。
// 返回值 无。不限于正常完成的领取。
func (run *aiExecution) logModelStoreTiming(ctx context.Context) {
	names := [...]string{"input_and_lease", "checkpoint_read", "checkpoint_write", "budget_reserve", "usage_write"}
	attributes := make([]any, 0, 2+len(names))
	attributes = append(attributes, "jobId", run.job)
	for index, name := range names {
		timing := &run.modelStoreTimings[index]
		if calls := timing.calls.Load(); calls != 0 {
			attributes = append(attributes, slog.Group(name,
				slog.Int64("calls", calls), slog.Int64("elapsed_ms", time.Duration(timing.elapsedNS.Load()).Milliseconds())))
		}
	}
	if len(attributes) > 2 {
		slog.InfoContext(ctx, "备案预审存储操作耗时", attributes...)
	}
}
