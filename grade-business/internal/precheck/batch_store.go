package precheck

import (
	"context"

	"github.com/jackc/pgx/v5"
	"grade-business/internal/filingaudit"
	"grade-business/internal/filingpolicy"
)

const readBatchFields = `id,filing_id,revision,policy_version,check_profile,created_at,status,findings,
	check_results,check_source,fallback_reason,failure,progress_stage,material_reviews,material_review_total,
	unit_fingerprint,stage_durations_ms,audit_coverage,audit_issues,industry_type,cancelled_at,
	finished_at,resume_wait_duration_ms,result_sha256,authorized_by,authorized_at`

const archiveBatchFields = readBatchFields +
	`,materials,policy_rules,attempt,lease_until,claim_token,force_ai,visual_recheck,initial_review,
	ai_budget_calls,ai_budget_tokens,target_images_authorized`

const insertCurrentBatch = `INSERT INTO filing_prechecks AS current
	(filing_id,revision,materials,policy_version,policy_rules,check_profile,force_ai,initial_review,
	 authorized_by,authorized_at,unit_fingerprint,target_images_authorized)
	VALUES($1,$2,$3,$4,$5,$6,$7,$8,NULLIF($9::text,''),CASE WHEN $9::text<>'' THEN clock_timestamp() END,$10,$11)
	ON CONFLICT (filing_id,revision,policy_version) DO UPDATE SET force_ai=
		CASE WHEN current.status='queued' AND current.visual_recheck IS NULL THEN current.force_ai OR EXCLUDED.force_ai ELSE current.force_ai END,
		(initial_review,unit_fingerprint)=(SELECT
			CASE WHEN (current.status='queued' OR (current.status='running' AND current.unit_fingerprint=''))
				AND current.visual_recheck IS NULL AND current.materials=EXCLUDED.materials
				AND EXCLUDED.unit_fingerprint<>''
				THEN EXCLUDED.initial_review
				WHEN current.status IN ('queued','running') AND current.visual_recheck IS NULL
				THEN COALESCE(current.initial_review,EXCLUDED.initial_review) ELSE current.initial_review END,
			CASE WHEN (current.status='queued' OR (current.status='running' AND current.unit_fingerprint=''))
				AND current.visual_recheck IS NULL AND current.materials=EXCLUDED.materials
				AND EXCLUDED.unit_fingerprint<>''
				THEN EXCLUDED.unit_fingerprint ELSE current.unit_fingerprint END)
		WHERE current.status<>'running' OR current.unit_fingerprint='' OR EXCLUDED.unit_fingerprint=''
			OR current.unit_fingerprint=EXCLUDED.unit_fingerprint
	RETURNING id::text,status,findings,check_results,check_source,fallback_reason,failure,
		CASE WHEN (` + resumeWaitStartSQL + `) IS NULL THEN progress_stage ELSE '' END,
		material_reviews,material_review_total,stage_durations_ms,force_ai,
		CASE WHEN status='queued' THEN created_at
			WHEN status='running' AND (` + resumeWaitStartSQL + `) IS NULL THEN progress_started_at END,
		audit_coverage,created_at,COALESCE(finished_at,cancelled_at),clock_timestamp(),
		(` + resumeWaitStartSQL + `),resume_wait_duration_ms,COALESCE(authorized_by,''),authorized_at,
		CASE WHEN status IN ('queued','running') AND cancelled_at IS NULL THEN initial_review END`

// startBatch 锁定当前版本的批次，完成或失败后原子归档并创建新批次。
// 参数 ctx、filing、snapshot、policy 为请求上下文、备案、材料快照与规则版本。
// 参数 force 表示显式重审，authorizedBy 为本次操作确认外部处理的会话账号。
// 返回值 本版本进行中的批次、刚创建的批次，或数据库错误。
func (s *Service) startBatch(ctx context.Context, filing string, snapshot Snapshot,
	policy filingpolicy.Policy, force bool, authorizedBy string,
) (Job, error) {
	rules := policy.For(filingpolicy.Initial)
	initial, unitKey := s.queuedReviewForSnapshot(ctx, filing, snapshot, evaluateWithPolicy(snapshot.Materials, rules))
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Job{}, err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(`+filingLockKey+`)`, filing); err != nil {
		return Job{}, err
	}
	if s.prepareContent != nil {
		var current int64
		err := tx.QueryRow(ctx, `SELECT material_revision FROM business_cases
			WHERE id=$1 AND discarded_at IS NULL FOR SHARE`, filing).Scan(&current)
		if err == pgx.ErrNoRows || err == nil && current != snapshot.Revision {
			return Job{}, errAIInputSuperseded
		}
		if err != nil {
			return Job{}, err
		}
	}
	args := []any{filing, snapshot.Revision, snapshot.Materials, policy.Version,
		rules, s.profile(), force, initial, authorizedBy, unitKey,
		authorizedBy != "" && filingaudit.TargetImagesAuthorized(ctx)}
	job, activeForce, err := scanBatch(tx.QueryRow(ctx, insertCurrentBatch, args...))
	if err == pgx.ErrNoRows {
		// 当前运行批次仍绑定上一版单位事实，不返回它的首版。
		return Job{}, errAIInputSuperseded
	}
	if err != nil {
		return Job{}, err
	}
	if job.Status == "succeeded" || job.Status == "failed" {
		if err := archiveBatch(ctx, tx, job.ID); err != nil {
			return Job{}, err
		}
		job, activeForce, err = scanBatch(tx.QueryRow(ctx, insertCurrentBatch, args...))
		if err != nil {
			return Job{}, err
		}
	}
	if (job.Status == "running" || job.Status == "queued") && force && !activeForce {
		return Job{}, errPrecheckInProgress
	}
	if err := s.setPreparationStatus(ctx, tx.QueryRow, &job); err != nil {
		return Job{}, err
	}
	if job.Status == "queued" {
		stage := "review"
		if job.PreparingMaterials {
			stage = "preparation"
		}
		if err := notifyQueueOnCommit(ctx, tx, stage); err != nil {
			return Job{}, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return Job{}, err
	}
	if job.PreparingMaterials {
		s.NotifyPreparation()
	} else if job.Status == "queued" {
		s.notifyReview()
	}
	return job, nil
}

// archiveBatch 在事务内把已锁定的旧批次移动到只读历史表。
// 参数 ctx、tx、id 为事务上下文、已持有行锁的事务和批次号。
// 返回值 归档完整审核结果时的写入错误，事务由发起方统一提交。
func archiveBatch(ctx context.Context, tx pgx.Tx, id string) error {
	_, err := tx.Exec(ctx, `WITH moved AS (
		DELETE FROM filing_prechecks WHERE id=$1 RETURNING `+archiveBatchFields+`
	) INSERT INTO filing_precheck_history (`+archiveBatchFields+`) SELECT * FROM moved`, id)
	return err
}

// scanBatch 用途 读取提交审核接口返回的批次状态和数据库计时。
// 参数 row 为已执行的批次提交查询。
// 返回值 批次的状态、是否为强制重审，或数据库扫描错误。
func scanBatch(row pgx.Row) (Job, bool, error) {
	var job Job
	var force bool
	err := row.Scan(&job.ID, &job.Status, &job.Findings, &job.Checks, &job.Source, &job.Fallback,
		&job.Failure, &job.Stage, &job.MaterialReviews, &job.MaterialReviewTotal, &job.StageDurationsMS, &force,
		&job.StageStartedAt, &job.Coverage, &job.CreatedAt, &job.FinishedAt, &job.ObservedAt,
		&job.ResumeWaitStartedAt, &job.ResumeWaitDurationMS, &job.AuthorizedBy, &job.AuthorizedAt, &job.InitialReview)
	return job, force, err
}
