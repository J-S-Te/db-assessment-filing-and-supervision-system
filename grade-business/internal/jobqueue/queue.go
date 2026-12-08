// Package jobqueue 提供本地 PostgreSQL 持久化任务共用的租约和后台轮询机制。
package jobqueue

import (
	"context"
	"fmt"
	"sync"
	"time"
)

const DefaultMaxAttempts = 3

// ActiveLeaseSQL 表示当前领取尚有效，调用方同时核对任务和领取令牌。
const ActiveLeaseSQL = `status='running' AND lease_until>clock_timestamp()`

// Table 描述持久化任务表，三个字段均由调用方以固定 SQL 标识符声明。
type Table struct {
	Name, Key, EnqueuedAt string
	Partition             string
	CandidatePredicate    string // 固定 SQL 条件，可引用 pending 及调用方补充参数。
}

// ClaimSQL 用途为生成原子领取一项待办或可重试的失效任务的 SQL。
// 参数 updates 为固定的业务字段赋值（以逗号开头），fields 为使用 j 别名的返回列。
// 返回值 $1 为尝试次数、$2 为租约秒数，分区表用 $3 指定领取范围并排除尚有有效租约的分区。
func (table Table) ClaimSQL(updates, fields string) string {
	var partition string
	if table.Partition != "" {
		partition = fmt.Sprintf(` AND %[1]s=$3 AND NOT EXISTS (
			SELECT 1 FROM %[2]s AS active WHERE active.%[1]s=$3 AND %[3]s
		)`, table.Partition, table.Name, ActiveLeaseSQL)
	}
	return fmt.Sprintf(`WITH target AS (
		SELECT %[2]s FROM %[1]s AS pending
		WHERE (status='queued' OR (status='running' AND attempt<$1 AND lease_until<=clock_timestamp()))%[6]s%[7]s
		ORDER BY %[3]s,%[2]s FOR UPDATE SKIP LOCKED LIMIT 1
	) UPDATE %[1]s j SET status='running', attempt=j.attempt+1, claim_token=gen_random_uuid(),
		lease_until=clock_timestamp()+$2::integer*interval '1 second'%[4]s
	FROM target WHERE j.%[2]s=target.%[2]s
	RETURNING %[5]s`, table.Name, table.Key, table.EnqueuedAt, updates, fields, partition, table.CandidatePredicate)
}

// ExpireSQL 用途为将已用尽尝试次数的过期任务标记失败并清除领取。
// 参数 updates 为固定失败字段赋值，分区表的业务参数从 $3 开始，普通表从 $2 开始。
// 返回值 $1 为尝试次数，分区表用 $2 指定检查范围的更新语句。
func (table Table) ExpireSQL(updates string) string {
	var partition string
	if table.Partition != "" {
		partition = fmt.Sprintf(" AND %s=$2", table.Partition)
	}
	return fmt.Sprintf(`UPDATE %s SET status='failed',claim_token=NULL,lease_until=NULL%s
		WHERE status='running' AND attempt>=$1 AND lease_until<=clock_timestamp()%s`, table.Name, updates, partition)
}

// Run 用途为运行指定数量的独立轮询，直到应用取消并等待在途任务退出。
// 参数 ctx 控制生命周期，workers 和 interval 为并发数和轮询间隔，process 处理一项任务，report 记录单轮错误。
// 返回值 无。
func Run(ctx context.Context, workers int, interval time.Duration,
	process func(context.Context) error, report func(error),
) {
	RunNotified(ctx, workers, interval, nil, process, report)
}

// RunNotified 用途 在通知到达或轮询到期时领取工作。
// 参数 ctx 为生命周期，workers、interval 为并发和兜底间隔，wake 为可能合并的通知，process、report 为处理和报错函数。
// 返回值 无，退出前等待在途工作。
func RunNotified(ctx context.Context, workers int, interval time.Duration, wake <-chan struct{},
	process func(context.Context) error, report func(error),
) {
	var group sync.WaitGroup
	for range workers {
		group.Go(func() { poll(ctx, interval, wake, process, report) })
	}
	group.Wait()
}

// poll 用途为立即处理一项任务，随后按独立间隔继续领取。
// 参数 ctx 为后台上下文，interval 为轮询间隔，wake 为额外唤醒信号，process 和 report 为处理与错误反馈。
// 返回值 无。
func poll(ctx context.Context, interval time.Duration, wake <-chan struct{},
	process func(context.Context) error, report func(error),
) {
	tick := time.NewTicker(interval)
	defer tick.Stop()
	for ctx.Err() == nil {
		if err := process(ctx); err != nil && ctx.Err() == nil {
			report(err)
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		case <-wake:
		}
	}
}
