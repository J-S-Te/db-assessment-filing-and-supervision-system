package precheck

import (
	"context"
	"net/http"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

var cancelBatchSQL = `WITH selected AS (
	SELECT filing_id, created_at AS cutoff_at, id AS cutoff_id FROM filing_prechecks
	WHERE filing_id=$1 AND id=$2 AND status IN ('queued','running') FOR UPDATE
)
UPDATE filing_prechecks AS batch
SET status='failed', cancelled_at=clock_timestamp(), finished_at=clock_timestamp(),
	failure='本次预审已手动结束', claim_token=NULL, lease_until=NULL,
	progress_stage='', progress_started_at=NULL, progress_observed_at=NULL, fallback_reason='',
	resume_wait_started_at=NULL, resume_wait_duration_ms=` + settledResumeWaitSQL + `,
	stage_durations_ms=` + stageDurationsThroughSQL(`CASE WHEN lease_until<=clock_timestamp()
		THEN progress_observed_at ELSE clock_timestamp() END`) + ` || ` + firstQueueDurationSQL + `
FROM selected
WHERE batch.filing_id=selected.filing_id AND batch.status IN ('queued','running')
	AND (batch.created_at,batch.id)<=(selected.cutoff_at,selected.cutoff_id)
RETURNING batch.id::text`

// cancelHTTP 用途 结束当前备案选中的预审批次并返回更新后的状态。
// 参数 w 为响应，r 提供已认证的请求及备案和批次标识。
// 返回值 无。
func (s *Service) cancelHTTP(w http.ResponseWriter, r *http.Request) {
	job, err := s.cancel(r.Context(), r.PathValue("id"), r.PathValue("jobId"))
	reply(w, http.StatusOK, job, err)
}

// cancel 用途 结束指定批次和本备案更早的在途批次，撤销保存资格并通知执行者。
// 参数 ctx 提供当前访问范围，filing 和 jobID 指定需要结束的备案和批次。
// 返回值 已结束的批次，或范围不符、任务已完成及数据库错误。
func (s *Service) cancel(ctx context.Context, filing, jobID string) (Job, error) {
	var parsed pgtype.UUID
	if len(jobID) != 36 || parsed.Scan(jobID) != nil || !parsed.Valid {
		return Job{}, ErrNotFound
	}
	if _, err := s.source(ctx, filing); err != nil {
		return Job{}, err
	}
	cancelled, err := s.cancelFilingBatches(ctx, filing, jobID)
	if err != nil {
		return Job{}, err
	}
	for _, id := range cancelled {
		if value, exists := s.cancellations.Load(id); exists {
			value.(*cancellationSignal).cancel()
		}
	}
	job, err := s.Get(ctx, filing, jobID)
	if err == nil && job.Status != "cancelled" {
		return Job{}, errPrecheckEnded
	}
	return job, err
}

// cancelFilingBatches 用途 串行处理同备案的领取和多批次结束，避免并发请求交叉持锁。
// 参数 ctx 控制数据库事务，filing 和 jobID 确定结束范围的备案和最晚批次。
// 返回值 已提交为结束的批次标识，或查询、更新及提交错误。
func (s *Service) cancelFilingBatches(ctx context.Context, filing, jobID string) ([]string, error) {
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(`+filingLockKey+`)`, filing); err != nil {
		return nil, err
	}
	rows, err := tx.Query(ctx, cancelBatchSQL, filing, jobID)
	if err != nil {
		return nil, err
	}
	cancelled, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, err
	}
	return cancelled, tx.Commit(ctx)
}
