package operability

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

const queueReadTimeout = 500 * time.Millisecond

const queueSnapshot = `SELECT
	count(*) FILTER (WHERE status='queued'),
	count(*) FILTER (WHERE status='running'),
	count(*) FILTER (WHERE status='running' AND lease_until < statement_timestamp()),
	GREATEST(0, floor(extract(epoch FROM (statement_timestamp() -
		min(queued_at) FILTER (WHERE status='queued')))))::bigint
	FROM `
const queueFilter = ` WHERE status IN ('queued','running')`

type queueSource struct {
	name, query string
}

var queueSources = [...]queueSource{
	{"filing_prechecks", queueSnapshot +
		`(SELECT status,lease_until,created_at AS queued_at FROM filing_prechecks` + queueFilter + `) jobs`},
	{"report_extraction_jobs", queueSnapshot + `report_extraction_jobs` + queueFilter},
}

// logDatabase 采集进程内连接池计数和两个独立的任务队列快照。
// 参数 ctx 控制是否继续采集，pool 为业务数据库连接池。
// 返回值 无。
func (o *Observer) logDatabase(ctx context.Context, pool *pgxpool.Pool) {
	stats := pool.Stat()
	o.logger.Info("数据库连接池", "max_connections", stats.MaxConns(),
		"busy_connections", stats.AcquiredConns(), "idle_connections", stats.IdleConns(),
		"acquires_total", stats.AcquireCount(), "waited_acquires_total", stats.EmptyAcquireCount(),
		"wait_seconds_total", stats.EmptyAcquireWaitTime().Seconds(),
		"canceled_acquires_total", stats.CanceledAcquireCount())
	for _, queue := range queueSources {
		if ctx.Err() != nil {
			return
		}
		o.logQueue(ctx, pool, queue)
	}
}

// logQueue 记录单个任务队列的深度、最老等待时长和过期租约数。
// 参数 ctx 为采集生命周期，pool 为业务库，queue 为固定的任务表及只读查询。
// 返回值 无，单个队列采集失败通过不含业务内容的日志报告。
func (o *Observer) logQueue(ctx context.Context, pool *pgxpool.Pool, queue queueSource) {
	queryCtx, cancel := context.WithTimeout(ctx, queueReadTimeout)
	defer cancel()
	var queued, running, expired, oldest int64
	err := pool.QueryRow(queryCtx, queue.query).Scan(&queued, &running, &expired, &oldest)
	if err == nil {
		o.logger.Info("后台任务队列", "queue", queue.name, "queued", queued, "running", running,
			"expired_leases", expired, "oldest_queued_seconds", oldest)
		return
	}
	if ctx.Err() != nil {
		return
	}
	reason := "unavailable"
	var pgErr *pgconn.PgError
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		reason = "timeout"
	case errors.As(err, &pgErr):
		reason = pgErr.SQLState()
	}
	o.logger.Warn("后台任务队列观测失败", "queue", queue.name, "reason", reason)
}
