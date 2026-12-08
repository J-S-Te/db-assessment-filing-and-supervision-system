package precheck

import (
	"context"
	"errors"
	"log/slog"
	"strconv"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"grade-business/internal/filingpolicy"
	"grade-business/internal/jobqueue"
)

const (
	pollInterval       = 250 * time.Millisecond // 已领取任务的取消和心跳检测。
	queuePollInterval  = 4 * time.Second
	reviewWorkers      = 4
	preparationWorkers = 2
)

const filingLockKey = `hashtextextended('filing-precheck:'||current_schema()||':'||$1::uuid::text, 0)`

const readyFilingsPredicate = `pending.cancelled_at IS NULL
	AND (pending.status='queued' OR (pending.status='running' AND pending.lease_until<=statement_timestamp()))
	AND NOT EXISTS (SELECT 1 FROM filing_prechecks AS active
		WHERE active.filing_id=pending.filing_id AND active.status='running' AND active.lease_until>statement_timestamp())`

// notifyReview 用途 补一枚可合并的主审调度信号，不阻塞提交方。
// 参数 无。
// 返回值 无；丢失的信号由定时扫表补偿。
func (s *Service) notifyReview() {
	select {
	case s.reviewWake <- struct{}{}:
	default:
	}
}

// NotifyPreparation 用途 在上传提交或同版特征领取后唤醒空闲预提取工人。
// 参数 无，持久化请求在唤醒前由发起方提交。
// 返回值 无；重复信号合并。
func (s *Service) NotifyPreparation() {
	if s.prepareContent == nil {
		return
	}
	for range cap(s.preparationWake) {
		select {
		case s.preparationWake <- struct{}{}:
		default:
			return
		}
	}
}

// 主动移交提供实际起点。非主动中断只有租约失效时刻可证实已公开供接管。
const resumeWaitStartSQL = `CASE WHEN status='running' THEN COALESCE(resume_wait_started_at,
	CASE WHEN lease_until<=clock_timestamp() THEN lease_until END) END`

const settledResumeWaitSQL = `CASE WHEN (` + resumeWaitStartSQL + `) IS NOT NULL THEN
	COALESCE(resume_wait_duration_ms,0) + GREATEST(0,
	(extract(epoch FROM (clock_timestamp()-(` + resumeWaitStartSQL + `)))*1000)::bigint)
	ELSE resume_wait_duration_ms END`

const firstQueueDurationSQL = `CASE WHEN status='queued' AND NOT (stage_durations_ms ? 'queued') THEN
	jsonb_build_object('queued', GREATEST(0, (extract(epoch FROM
		(clock_timestamp()-created_at))*1000)::bigint)) ELSE '{}'::jsonb END`

type filingClaim struct {
	run       aiExecution
	materials []Material
	rules     []filingpolicy.Rule
	durations map[string]int64
	visual    *visualRecheck
}

type cancellationSignal struct{ cancel context.CancelFunc }

// Run 用途 在服务生命周期内发现待办备案并分别启动审核，在关停时等待处理退出。
// 参数 ctx 控制发现循环、在途审核和数据库操作。
// 返回值 无。
func (s *Service) Run(ctx context.Context) {
	var active sync.Map
	var workers sync.WaitGroup
	initialDone, listenerDone := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(listenerDone)
		s.watchQueueNotifications(ctx, initialDone)
	}()
	select {
	case <-initialDone:
	case <-ctx.Done():
	}
	jobqueue.RunNotified(ctx, 1, queuePollInterval, s.reviewWake, func(ctx context.Context) error {
		return s.dispatchReadyFilings(ctx, &active, &workers)
	}, func(error) {
		slog.Warn("暂时无法读取待审核备案，将在下轮继续")
	})
	workers.Wait()
	<-listenerDone
}

// dispatchReadyFilings 用途 发现有可领取任务的备案，为每个备案独立启动一次处理。
// 参数 ctx 为服务上下文，active 记录本进程在途备案，workers 跟踪处理退出。
// 返回值 查询待办备案失败时返回数据库错误。
func (s *Service) dispatchReadyFilings(ctx context.Context, active *sync.Map, workers *sync.WaitGroup) error {
	numberActive := 0
	active.Range(func(_, _ any) bool { numberActive++; return true })
	if numberActive >= reviewWorkers {
		return nil
	}
	query := `SELECT pending.filing_id::text FROM filing_prechecks AS pending WHERE ` + readyFilingsPredicate
	var args []any
	if s.prepareContent != nil {
		query += preparedFilingsPredicate("$1", "$2")
		args = append(args, preparedContentProtocol, s.profile())
	}
	query += ` GROUP BY pending.filing_id ORDER BY min(pending.created_at),pending.filing_id LIMIT ` +
		strconv.Itoa(reviewWorkers)
	rows, err := s.pool.Query(ctx, query, args...)
	if err != nil {
		return err
	}
	filings, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	for _, filing := range filings {
		if numberActive >= reviewWorkers {
			break
		}
		if _, exists := active.LoadOrStore(filing, struct{}{}); exists {
			continue
		}
		numberActive++
		workers.Go(func() {
			claimed := false
			err := s.runOneWithClaimSignal(ctx, filing, func() { claimed = true })
			active.Delete(filing)
			if claimed {
				s.notifyReview()
			}
			if err != nil && !errors.Is(err, context.Canceled) && ctx.Err() == nil {
				slog.Warn("备案预审任务暂时无法处理，将在下轮继续", "filingId", filing)
			}
		})
	}
	return nil
}

// claimFiling 用途 按备案短暂锁定领取事务，跨实例确保一个备案只有一个有效执行批次。
// 参数 ctx 控制数据库操作，filing 为独立调度的备案标识。
// 返回值 任务快照，或无可领取任务、数据库操作错误。
func (s *Service) claimFiling(ctx context.Context, filing string) (filingClaim, error) {
	claim := filingClaim{run: aiExecution{service: s, lease: 60 * time.Second}}
	if s.assessor != nil {
		claim.run.lease += s.assessor.Timeout()
	}
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return claim, err
	}
	defer tx.Rollback(ctx)
	var locked bool
	if err := tx.QueryRow(ctx, `SELECT pg_try_advisory_xact_lock(`+filingLockKey+`)`, filing).
		Scan(&locked); err != nil {
		return claim, err
	}
	if !locked {
		return claim, pgx.ErrNoRows
	}
	if _, err := tx.Exec(ctx, expirePrechecksSQL, maxPrecheckAttempts, filing); err != nil {
		return claim, err
	}
	run := &claim.run
	query := claimPrecheckSQL
	args := []any{maxPrecheckAttempts, int(run.lease.Seconds()), filing}
	if s.prepareContent != nil {
		query = claimPreparedPrecheckSQL
		args = append(args, preparedContentProtocol, s.profile())
	}
	err = tx.QueryRow(ctx, query, args...).
		Scan(&run.job, &run.filing, &run.revision, &run.claim, &claim.materials, &claim.rules,
			&run.policy, &run.force, &claim.durations, &run.aiTimeoutsWithoutProgress, &claim.visual,
			&run.unitKey, &run.attempt, &run.authorized, &run.targetImages)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return claim, err
	}
	if commitErr := tx.Commit(ctx); commitErr != nil {
		return claim, commitErr
	}
	return claim, err
}

// stageDurationsThroughSQL 用途 在移交租约时把可确认的本段时间结算至已用总量。
// 参数 observedAt 是可信的 SQL 时间表达式，来自最后观测或本次主动移交。
// 返回值 更新阶段耗时的 JSONB 表达式，无已知起止时间时保留原记录。
func stageDurationsThroughSQL(observedAt string) string {
	return `CASE WHEN progress_stage<>'' AND progress_started_at IS NOT NULL
		AND ` + observedAt + ` IS NOT NULL THEN stage_durations_ms || jsonb_build_object(
			progress_stage, COALESCE((stage_durations_ms->>progress_stage)::bigint,0) +
			GREATEST(0, (extract(epoch FROM (` + observedAt + `-progress_started_at))*1000)::bigint))
		ELSE stage_durations_ms END`
}

// releaseStoppedReview 用途 关停时在同一批次结算耗时并交回租约，供新进程立即续跑。
// 参数 ctx 为已结束的服务上下文，run 为本进程领取的任务和令牌。
// 返回值 无，数据库不可用时记录失败并由租约过期路径接管。
func (s *Service) releaseStoppedReview(ctx context.Context, run *aiExecution) {
	releaseCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	_, err := s.pool.Exec(releaseCtx, `UPDATE filing_prechecks SET attempt=GREATEST(0,attempt-1),
		claim_token=NULL,lease_until=statement_timestamp(),progress_stage='',progress_started_at=NULL,
		progress_observed_at=NULL,resume_wait_started_at=clock_timestamp(),
		fallback_reason='服务重启，等待自动续审',
		stage_durations_ms=`+stageDurationsThroughSQL("statement_timestamp()")+`
		`+currentPrecheckClaim,
		run.job, run.claim)
	if err != nil {
		slog.Warn("备案预审关停时暂未移交任务，等待租约到期续审", "jobId", run.job, "error", err)
	}
}

const observePrecheckClaimSQL = `WITH observation AS (
	UPDATE filing_prechecks SET progress_observed_at=statement_timestamp()
	` + currentPrecheckClaim + `
		AND (progress_observed_at IS NULL OR progress_observed_at<=statement_timestamp()-interval '1 second')
	RETURNING id
)
SELECT EXISTS (SELECT 1 FROM filing_prechecks ` + currentPrecheckClaim + `)`

// watchClaim 用途 检测结束或接管并撤销审核上下文，同时定期记录当前阶段的存活时间。
// 参数 ctx 为审核上下文，run 提供批次与租约，cancel 仅结束本次执行。
// 返回值 无。
func (s *Service) watchClaim(ctx context.Context, run *aiExecution, cancel context.CancelFunc) {
	ticker := time.NewTicker(pollInterval)
	defer ticker.Stop()
	for {
		var active bool
		err := s.pool.QueryRow(ctx, observePrecheckClaimSQL, run.job, run.claim).Scan(&active)
		if err == nil && !active {
			cancel()
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
