package aireview

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"grade-business/internal/cases"
)

const jobFields = `id::text,COALESCE(report_id,upload_id)::text,requested_by::text,attachment_id::text,file_name,
 source_sha256,source_bytes,material_revision,pages,mode,profile,COALESCE(parent_id::text,''),
 status,cancel_requested,failure_code,created_at,started_at,finished_at,(result IS NOT NULL)`

const (
	resultStoreTimeout = 30 * time.Second
	reviewLeaseTTL     = 60 * time.Second
)

var (
	errReviewRevoked   = errors.New("审核发起人已失去权限")
	errReviewLeaseLost = errors.New("审核任务租约已失效")
)

func scanJob(row pgx.Row, revision int64) (Job, error) {
	var j Job
	err := row.Scan(&j.ID, &j.ReportID, &j.RequestedBy, &j.AttachmentID, &j.FileName, &j.SourceSHA256, &j.SourceBytes, &j.MaterialRevision, &j.Pages, &j.Mode, &j.Profile, &j.ParentID, &j.Status, &j.CancelRequested, &j.FailureCode, &j.CreatedAt, &j.StartedAt, &j.FinishedAt, &j.hasResult)
	j.Stale = revision >= 0 && j.MaterialRevision != revision
	return j, err
}

func (s *Service) byKey(ctx context.Context, report, user, key string, revision int64) (Job, string, error) {
	var body string
	err := s.db.QueryRow(ctx, "SELECT request_sha256 FROM report_ai_review_runs WHERE COALESCE(report_id,upload_id)=$1 AND requested_by=$2 AND idempotency_key=$3", report, user, key).Scan(&body)
	if err != nil {
		return Job{}, "", err
	}
	j, err := scanJob(s.db.QueryRow(ctx, "SELECT "+jobFields+" FROM report_ai_review_runs WHERE COALESCE(report_id,upload_id)=$1 AND requested_by=$2 AND idempotency_key=$3", report, user, key), revision)
	if err == nil && s.engine != nil && j.Profile != s.engine.Profile() {
		j.Stale = true
	}
	return j, body, err
}

// profileBlocked 复用正式 Reviewer 的封锁回执，重启后仍停止同配置的模型审核任务。
func (s *Service) profileBlocked(ctx context.Context, profile string) (bool, error) {
	var blocked bool
	err := s.db.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM report_ai_review_runs WHERE profile=$1 AND result @> '{"model_requests":[{"profile_blocked":true}]}'::jsonb)`, profile).Scan(&blocked)
	return blocked, err
}

// Get 用途：按原平台当前辖区读取指定报告中的任务。
// 参数：ctx 为原会话；report、id 为报告与任务标识。
// 返回值：含材料过期标识的任务，不存在与越权均返回 ErrNotFound。
func (s *Service) Get(ctx context.Context, report, id string) (Job, error) {
	if !validID(report) || !validID(id) {
		return Job{}, ErrNotFound
	}
	revision, _, err := s.reviewSource(ctx, report)
	if err != nil {
		return Job{}, sourceError(err)
	}
	j, err := scanJob(s.db.QueryRow(ctx, "SELECT "+jobFields+" FROM report_ai_review_runs WHERE COALESCE(report_id,upload_id)=$1 AND id=$2", report, id), revision)
	if s.engine != nil && err == nil && j.Profile != s.engine.Profile() {
		j.Stale = true
	}
	return j, sourceError(err)
}

type RunPage struct {
	Items            []Job `json:"items"`
	MaterialRevision int64 `json:"materialRevision"`
	HasMore          bool  `json:"hasMore"`
}

// List 用途：读取报告当前批次和材料版本。
// 参数：ctx 为原会话，report 为报告或独立上传标识。
// 返回值：至多一个批次及当前材料版本，越权或报告不存在返回 ErrNotFound。
func (s *Service) List(ctx context.Context, report string) (RunPage, error) {
	revision, _, err := s.reviewSource(ctx, report)
	if err != nil {
		return RunPage{}, sourceError(err)
	}
	job, err := scanJob(s.db.QueryRow(ctx, `SELECT `+jobFields+` FROM report_ai_review_runs
      WHERE COALESCE(report_id,upload_id)=$1
      ORDER BY created_at DESC,id DESC LIMIT 1`, report), revision)
	out := RunPage{Items: []Job{}, MaterialRevision: revision}
	if errors.Is(err, pgx.ErrNoRows) {
		return out, nil
	}
	if err != nil {
		return out, err
	}
	if s.engine != nil && job.Profile != s.engine.Profile() {
		job.Stale = true
	}
	out.Items = append(out.Items, job)
	return out, nil
}

// currentReview 用途：校验页面或导出请求绑定报告的当前审核批次。
// 参数：ctx 为原会话，report 为报告标识，id 为空时读取当前批次。
// 返回值：当前批次，未指定批次且无任务时返回空任务，指定的批次不匹配时返回 ErrNotFound。
func (s *Service) currentReview(ctx context.Context, report, id string) (Job, error) {
	page, err := s.List(ctx, report)
	if err != nil {
		return Job{}, err
	}
	var job Job
	if len(page.Items) > 0 {
		job = page.Items[0]
	}
	if id != "" && job.ID != id {
		return Job{}, ErrNotFound
	}
	return job, nil
}

// Cancel 用途：取消排队任务或向运行中的 CLI 请求取消，保留已有输入与回执。
// 参数：ctx 为原会话；report、id 为当前可访问的报告与任务。
// 返回值：取消后的当前任务；终态幂等返回，越权统一返回 ErrNotFound。
func (s *Service) Cancel(ctx context.Context, report, id string) (Job, error) {
	if _, err := s.Get(ctx, report, id); err != nil {
		return Job{}, err
	}
	_, err := s.db.Exec(ctx, `WITH changed AS (UPDATE report_ai_review_runs SET cancel_requested=true,
      status=CASE WHEN status='QUEUED' THEN 'CANCELLED' ELSE status END,
      finished_at=CASE WHEN status='QUEUED' THEN now() ELSE finished_at END
      WHERE COALESCE(report_id,upload_id)=$1 AND id=$2 AND status IN ('QUEUED','PARSING','REVIEWING','VALIDATING') RETURNING id,status)
      INSERT INTO report_ai_review_events(run_id,stage) SELECT id,status FROM changed WHERE status='CANCELLED'`, report, id)
	if err != nil {
		return Job{}, err
	}
	return s.Get(ctx, report, id)
}

// Run 用途：在应用生命周期内认领任务，租约失效的任务记为中断而不重放模型调用。
// 参数：ctx 为服务生命周期，取消时停止子进程并保存中断状态。
// 返回值：无；数据库故障只记录错误类型，重试查询有时间间隔。
func (s *Service) Run(ctx context.Context) {
	if s.engine == nil {
		return
	}
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for ctx.Err() == nil {
		_, err := s.db.Exec(ctx, `WITH changed AS (UPDATE report_ai_review_runs SET status='INTERRUPTED',failure_code='WORKER_LOST',finished_at=now()
          WHERE status IN ('PARSING','REVIEWING','VALIDATING') AND lease_until<now() RETURNING id,status) INSERT INTO report_ai_review_events(run_id,stage) SELECT id,status FROM changed`)
		if err == nil {
			var j Job
			token, randomErr := newID()
			if randomErr != nil {
				slog.Error("审核认领标识生成失败")
				return
			}
			j, err = scanJob(s.db.QueryRow(ctx, `UPDATE report_ai_review_runs SET status='PARSING',claim_token=$1,
              started_at=now(),lease_until=now()+interval '60 seconds'
              WHERE id=(SELECT id FROM report_ai_review_runs WHERE status='QUEUED' AND NOT cancel_requested ORDER BY created_at,id FOR UPDATE SKIP LOCKED LIMIT 1)
              RETURNING `+jobFields, token), -1)
			if err == nil {
				s.execute(ctx, j, token)
				continue
			}
		}
		if err != nil && !errors.Is(err, pgx.ErrNoRows) && ctx.Err() == nil {
			slog.Error("报告审核队列不可用", "error_type", fmt.Sprintf("%T", err))
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (s *Service) authorizedTask(ctx context.Context, j Job) (context.Context, error) {
	authenticated, err := s.accounts.ReviewTaskContext(ctx, j.RequestedBy)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ctx, errReviewRevoked
		}
		return ctx, err
	}
	_, _, err = s.reviewSource(authenticated, j.ReportID)
	if errors.Is(err, cases.ErrNotFound) || errors.Is(err, ErrNotFound) {
		return ctx, errReviewRevoked
	}
	return authenticated, err
}

// canRetryReviewLease 用途：判断数据库暂时故障是否允许在已确认租约内再次检查。
// 参数：err 为数据库或权限错误，now 为当前时刻，deadline 为最后确认的租约到期时刻。
// 返回值：仅可重试的数据库故障且租约仍有效时为真。
func canRetryReviewLease(err error, now, deadline time.Time) bool {
	return now.Before(deadline) && (errors.Is(err, context.DeadlineExceeded) || pgconn.Timeout(err) ||
		pgconn.SafeToRetry(err))
}

// execute 用途：重新鉴权、维持任务租约并原子保存实际终态和结果。
// 参数：parent 为进程生命周期；j 为已认领任务；token 为本次认领凭据。
// 返回值：无；撤权、取消或失去租约均停止后续阶段，持久化错误保留日志。
func (s *Service) execute(parent context.Context, j Job, token string) {
	ctx, cancel := context.WithCancelCause(parent)
	defer cancel(nil)
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		pulse := time.NewTicker(3 * time.Second)
		defer pulse.Stop()
		deadline := time.Now().Add(reviewLeaseTTL)
		if j.StartedAt != nil {
			deadline = j.StartedAt.Add(reviewLeaseTTL)
		}
		expiry := time.NewTimer(time.Until(deadline))
		defer expiry.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-expiry.C:
				cancel(errReviewLeaseLost)
				return
			case <-pulse.C:
				now := time.Now()
				checkDeadline := now.Add(2 * time.Second)
				if deadline.Before(checkDeadline) {
					checkDeadline = deadline
				}
				check, stop := context.WithDeadline(ctx, checkDeadline)
				_, err := s.authorizedTask(check, j)
				if err == nil {
					var tag interface{ RowsAffected() int64 }
					tag, err = s.db.Exec(check, `UPDATE report_ai_review_runs SET lease_until=now()+interval '60 seconds'
              WHERE id=$1 AND claim_token=$2 AND NOT cancel_requested AND lease_until>now()
              AND status IN ('PARSING','REVIEWING','VALIDATING')`, j.ID, token)
					if err == nil && tag.RowsAffected() != 1 {
						err = errReviewLeaseLost
					}
				}
				stop()
				if err != nil {
					if canRetryReviewLease(err, time.Now(), deadline) {
						continue
					}
					cancel(err)
					return
				}
				deadline = now.Add(reviewLeaseTTL)
				expiry.Reset(time.Until(deadline))
			}
		}
	}()
	var output Output
	failure := ""
	_, err := s.authorizedTask(ctx, j)
	if errors.Is(err, errReviewRevoked) {
		failure = "AUTHORIZATION_REVOKED"
	}
	if err == nil && j.Profile != s.engine.Profile() {
		err = ErrConflict
		failure = "CONFIG_CHANGED"
	}
	if err == nil && usesReviewModel(j.Mode) {
		var blocked bool
		blocked, err = s.profileBlocked(ctx, j.Profile)
		if blocked {
			err = ErrUnavailable
			failure = "MODEL_PROFILE_BLOCKED"
		}
	}
	if err == nil {
		input := Input{Job: j, Directory: s.directory(j.ID)}
		if j.ParentID != "" {
			input.ParentDirectory = s.directory(j.ParentID)
			err = s.db.QueryRow(ctx, "SELECT result_sha256 FROM report_ai_review_runs WHERE id=$1 AND COALESCE(report_id,upload_id)=$2 AND source_sha256=$3 AND result IS NOT NULL", j.ParentID, j.ReportID, j.SourceSHA256).Scan(&input.ParentSHA256)
		}
		if err == nil {
			output, err = s.engine.Execute(ctx, input, func(stage string) error {
				if stage != "PARSING" && stage != "REVIEWING" && stage != "VALIDATING" {
					return ErrInput
				}
				if _, err := s.authorizedTask(ctx, j); err != nil {
					if errors.Is(err, errReviewRevoked) {
						failure = "AUTHORIZATION_REVOKED"
					}
					return err
				}
				if usesReviewModel(j.Mode) {
					blocked, err := s.profileBlocked(ctx, j.Profile)
					if err != nil {
						return err
					}
					if blocked {
						failure = "MODEL_PROFILE_BLOCKED"
						return ErrUnavailable
					}
				}
				tx, err := s.db.Begin(ctx)
				if err != nil {
					return err
				}
				defer tx.Rollback(ctx)
				tag, err := tx.Exec(ctx, `UPDATE report_ai_review_runs SET status=$3,lease_until=now()+interval '60 seconds'
              WHERE id=$1 AND claim_token=$2 AND NOT cancel_requested AND lease_until>now()
              AND status IN ('PARSING','REVIEWING','VALIDATING')`, j.ID, token, stage)
				if err != nil {
					return err
				}
				if tag.RowsAffected() != 1 {
					return context.Canceled
				}
				if _, err = tx.Exec(ctx, "INSERT INTO report_ai_review_events(run_id,stage) VALUES($1,$2)", j.ID, stage); err != nil {
					return err
				}
				return tx.Commit(ctx)
			})
		}
	}
	var validatedStatus string
	if err == nil {
		validatedStatus, err = ValidateResult(output.Result, j, output.PublicationSHA256)
		if err != nil {
			failure = "RESULT_IDENTITY_INVALID"
		}
	}
	if err == nil {
		if _, authErr := s.authorizedTask(ctx, j); authErr != nil {
			err = authErr
			if errors.Is(authErr, errReviewRevoked) {
				failure = "AUTHORIZATION_REVOKED"
			}
		}
	}
	cancel(nil)
	<-stopped
	cause := context.Cause(ctx)
	if err == nil && cause != nil && !errors.Is(cause, context.Canceled) {
		err = cause
	}
	if errors.Is(cause, errReviewRevoked) {
		failure = "AUTHORIZATION_REVOKED"
	}
	if errors.Is(cause, errReviewLeaseLost) {
		failure = "WORKER_LOST"
	}
	status := "FAILED"
	if errors.Is(cause, errReviewLeaseLost) {
		status = "INTERRUPTED"
	}
	if err == nil {
		status = validatedStatus
	}
	if err != nil && failure == "" {
		failure = "ENGINE_FAILED"
	}
	if parent.Err() != nil {
		status = "INTERRUPTED"
		failure = "SERVICE_STOPPED"
	}
	if status != "COMPLETED" && status != "COMPLETED_WITH_GAPS" {
		output.Result = nil
	}
	var result any
	resultSHA256 := ""
	if len(output.Result) > 0 {
		result = output.Result
		resultSHA256 = output.archiveSHA256
		if resultSHA256 == "" {
			resultSHA256 = hashBytes(output.Result)
		}
	}
	cleanup, stop := context.WithTimeout(context.WithoutCancel(parent), resultStoreTimeout)
	defer stop()
	tag, saveErr := s.db.Exec(cleanup, `WITH changed AS (UPDATE report_ai_review_runs SET
      status=CASE WHEN cancel_requested THEN 'CANCELLED' ELSE $3 END,
      failure_code=CASE WHEN cancel_requested THEN '' ELSE $4 END,
      result=CASE WHEN cancel_requested THEN NULL ELSE $5::jsonb END,
      publication_sha256=NULLIF($6,''),result_sha256=CASE WHEN cancel_requested THEN NULL ELSE NULLIF($7,'') END,
      lease_until=NULL,finished_at=now()
      WHERE id=$1 AND claim_token=$2 AND status IN ('PARSING','REVIEWING','VALIDATING')
      AND ($3 NOT IN ('COMPLETED','COMPLETED_WITH_GAPS') OR lease_until>now() OR cancel_requested) RETURNING id,status)
      INSERT INTO report_ai_review_events(run_id,stage) SELECT id,status FROM changed`, j.ID, token, status, failure, result, output.PublicationSHA256, resultSHA256)
	if saveErr != nil {
		slog.Error("报告审核终态未持久化", "run_id", j.ID, "error_type", fmt.Sprintf("%T", saveErr))
	} else if tag.RowsAffected() != 1 {
		slog.Debug("报告审核任务已失去写入终态的租约", "run_id", j.ID)
	}
}

func (s *Service) resultReady(ctx context.Context, report, id string) (Job, error) {
	j, err := s.Get(ctx, report, id)
	if err != nil {
		return j, err
	}
	if j.Status != "COMPLETED" && j.Status != "COMPLETED_WITH_GAPS" || !j.hasResult {
		return j, ErrConflict
	}
	return j, nil
}

// Original 用途：打开本任务冻结且摘要匹配的原 PDF，不复用客户端文件路径。
// 参数：ctx 为当前会话；report、id 为报告和任务标识。
// 返回值：原件句柄及任务信息，归属、文件或摘要错误时拒绝。
func (s *Service) Original(ctx context.Context, report, id string) (*os.File, Job, error) {
	j, err := s.Get(ctx, report, id)
	if err != nil {
		return nil, j, err
	}
	if s.root == "" {
		return nil, j, ErrUnavailable
	}
	file, err := os.Open(filepath.Join(s.directory(j.ID), "original.pdf"))
	if err != nil {
		return nil, j, sourceError(err)
	}
	digest, err := hashReader(file)
	if err != nil || digest != j.SourceSHA256 {
		file.Close()
		return nil, j, ErrConflict
	}
	if _, err = file.Seek(0, 0); err != nil {
		file.Close()
		return nil, j, err
	}
	return file, j, nil
}
