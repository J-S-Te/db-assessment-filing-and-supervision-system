package reportextract

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"grade-business/internal/cases"
	"grade-business/internal/jobqueue"
)

const jobLease = 2 * time.Minute

var extractionQueue = jobqueue.Table{
	Name: "report_extraction_jobs", Key: "attachment_id", EnqueuedAt: "queued_at",
}

var expireExtractionsSQL = extractionQueue.ExpireSQL(",failure=$2")

var claimExtractionSQL = extractionQueue.ClaimSQL("", "j.report_id::text,j.attachment_id::text,j.claim_token::text")

var errJobMissing = errors.New("extraction job not found")

type jobStatus struct {
	Status  string      `json:"status"`
	Failure *jobFailure `json:"failure,omitempty"`
}

type jobFailure struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

type jobClaim struct {
	report, attachment, token string
}

// enqueue 保存可恢复的提取请求，已提取的附件直接返回已有结果。
// 参数 ctx 为请求上下文，id 和 attachment 为经过权限网关的报告和附件标识。
// 返回值 已有结果或者待处理任务，以及格式、归属和数据库错误。
func (s *Service) enqueue(ctx context.Context, id, attachment string) (result, *jobStatus, error) {
	out, err := s.read(ctx, id, attachment)
	if !errors.Is(err, errMissing) {
		return out, nil, err
	}
	file, _, err := s.cases.OpenReportSource(ctx, id, attachment)
	if err != nil {
		return result{}, nil, err
	}
	file.Close()
	return s.queueJob(ctx, id, attachment)
}

// queueJob 并发提交时复用同一附件的任务，允许终态失败后重新排队。
// 参数 ctx 为请求上下文，id 和 attachment 为已验证的报告和附件标识。
// 返回值 排队数据或并发保存的结果，以及数据库或归属错误。
func (s *Service) queueJob(ctx context.Context, id, attachment string) (result, *jobStatus, error) {
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return result{}, nil, err
	}
	defer tx.Rollback(ctx)
	if err := lockReportSource(ctx, tx, id, attachment); err != nil {
		return result{}, nil, err
	}
	_, err = tx.Exec(ctx, `INSERT INTO report_extraction_jobs AS j (attachment_id, report_id, status)
		VALUES ($2, $1, 'queued') ON CONFLICT (attachment_id) DO UPDATE SET
		status='queued', attempt=0, failure=NULL, queued_at=clock_timestamp()
		WHERE j.status='failed' AND j.report_id=$1`, id, attachment)
	if err != nil {
		return result{}, nil, err
	}
	out, err := readResult(ctx, tx.QueryRow(ctx, liveExtraction, id, attachment))
	if !errors.Is(err, errMissing) {
		if err != nil {
			return result{}, nil, err
		}
		return out, nil, tx.Commit(ctx)
	}
	state, err := readJob(tx.QueryRow(ctx, `SELECT status, failure FROM report_extraction_jobs
		WHERE report_id=$1 AND attachment_id=$2`, id, attachment))
	if err != nil {
		return result{}, nil, err
	}
	return result{}, &state, tx.Commit(ctx)
}

// lockReportSource 在保存任务或证据时锁定仍属于当前报告的正文附件。
// 参数 ctx 控制查询，tx 是保存事务，id 和 attachment 是报告和附件标识。
// 返回值 归属已变化或数据库错误，存在时锁持有到事务结束。
func lockReportSource(ctx context.Context, tx pgx.Tx, id, attachment string) error {
	var found int
	err := tx.QueryRow(ctx, `SELECT 1 `+liveReportSource+reportSourceScope+` FOR SHARE OF c,a`,
		id, attachment).Scan(&found)
	if errors.Is(err, pgx.ErrNoRows) {
		return cases.ErrNotFound
	}
	return err
}

// readJob 解码当前运行状态与供用户查看的失败原因。
// 参数 row 为包含状态和失败原因的数据库记录。
// 返回值 公开任务状态，或任务不存在及读取错误。
func readJob(row pgx.Row) (jobStatus, error) {
	var state jobStatus
	err := row.Scan(&state.Status, &state.Failure)
	if errors.Is(err, pgx.ErrNoRows) {
		return state, errJobMissing
	}
	return state, err
}

// getJob 按原报告和正文附件读取状态，忽略不再属于当前报告的任务。
// 参数 ctx 为请求上下文，id 和 attachment 为报告和附件标识。
// 返回值 可轮询的状态以及任务不存在或数据库错误。
func (s *Service) getJob(ctx context.Context, id, attachment string) (jobStatus, error) {
	return readJob(s.db.QueryRow(ctx, `SELECT j.status,j.failure `+liveReportSource+
		` JOIN report_extraction_jobs j ON a.id=j.attachment_id AND j.report_id=c.id`+reportSourceScope,
		id, attachment))
}

// claimJob 回收过期任务并原子领取一项可运行任务。
// 参数 ctx 为数据库操作上下文。
// 返回值 本轮任务及租约凭据，或空任务与数据库错误。
func (s *Service) claimJob(ctx context.Context) (jobClaim, error) {
	failure := jobFailure{"report_extraction_interrupted", "提取多次中断，请重新发起提取"}
	_, err := s.db.Exec(ctx, expireExtractionsSQL, jobqueue.DefaultMaxAttempts, failure)
	if err != nil {
		return jobClaim{}, err
	}
	var claim jobClaim
	err = s.db.QueryRow(ctx, claimExtractionSQL,
		jobqueue.DefaultMaxAttempts, int(jobLease.Seconds())).Scan(&claim.report, &claim.attachment, &claim.token)
	if errors.Is(err, pgx.ErrNoRows) {
		return jobClaim{}, nil
	}
	return claim, err
}

const currentClaim = ` WHERE report_id=$1 AND attachment_id=$2 AND claim_token=$3 AND ` + jobqueue.ActiveLeaseSQL

// failJob 持久化当前领取者的对外错误摘要，允许稍后重新提交。
// 参数 ctx 为数据库操作上下文，claim 标识当前领取，failure 为公开原因。
// 返回值 任务更新错误，租约失效时跳过更新。
func (s *Service) failJob(ctx context.Context, claim jobClaim, failure jobFailure) error {
	_, err := s.db.Exec(ctx, `UPDATE report_extraction_jobs SET status='failed',
		failure=$4, claim_token=NULL, lease_until=NULL`+currentClaim,
		claim.report, claim.attachment, claim.token, failure)
	return err
}

// completeJob 在同一事务下确认当前租约和报告归属，再保存初稿并标记完成。
// 参数 ctx 为数据库操作上下文，claim 为完整的任务身份，fields 为解析结果。
// 返回值 报告归属、字段保护或数据库错误，失效租约不提交结果。
func (s *Service) completeJob(ctx context.Context, claim jobClaim, fields []field) error {
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if err := lockReportSource(ctx, tx, claim.report, claim.attachment); err != nil {
		return err
	}
	tag, err := tx.Exec(ctx, `UPDATE report_extraction_jobs SET status='succeeded',
		claim_token=NULL, lease_until=NULL`+currentClaim,
		claim.report, claim.attachment, claim.token)
	if err != nil || tag.RowsAffected() == 0 {
		return err
	}
	if err := sealFields(ctx, fields); err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO report_extractions(attachment_id,fields)
		VALUES($1,$2) ON CONFLICT(attachment_id) DO NOTHING`, claim.attachment, fields)
	if err != nil {
		return err
	}
	return tx.Commit(ctx)
}
