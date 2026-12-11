package precheck

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	"grade-business/internal/filingaudit"
)

var errAIInputSuperseded = errors.New("备案预审输入版本已更新")
var errAILeaseLost = errors.New("备案预审任务租约已失效")

type checkpointedAssessor interface {
	AssessWithCheckpoints(context.Context, []filingaudit.Document, filingaudit.Unit,
		filingaudit.BatchProgress, filingaudit.ReviewCheckpoints) (filingaudit.BatchResult, error)
}

type aiExecution struct {
	service                   *Service
	job, filing, claim        string
	revision, policy          int64
	unit                      filingaudit.Unit
	unitKey                   string
	findings                  []Finding
	force                     bool
	lease                     time.Duration
	summaryElapsed            time.Duration
	checkpointRules           map[string]checkpointProgress
	savedRuleProgress         bool
	aiTimeoutsWithoutProgress int
	attempt                   int
	// authorized 表示本批次已在发起时确认过外部模型处理。
	authorized        bool
	targetImages      bool
	modelStoreTimings *[modelStoreOperationCount]modelStoreTiming
	err               error
}

type checkpointProgress struct {
	reusable int
	verified int
}

// Load 用途 读取同一备案和规则下已核验的输入结果。
// 参数 ctx 为当前执行上下文，key 为材料或批次指纹。
// 返回值 已保存的结论、是否命中及查询错误。
func (run *aiExecution) Load(ctx context.Context, key string) (filingaudit.BatchResult, bool, error) {
	var result filingaudit.BatchResult
	started := time.Now()
	err := run.service.pool.QueryRow(ctx, `SELECT result FROM filing_precheck_ai_checkpoints
		WHERE filing_id=$1 AND policy_version=$2 AND input_key=$3 AND (NOT $4 OR job_id=$5)`,
		run.filing, run.policy, key, run.force, run.job).Scan(&result)
	run.noteModelStoreTime(modelCheckpointRead, started)
	if errors.Is(err, pgx.ErrNoRows) {
		run.rememberCheckpointRules(key, checkpointProgress{})
		return result, false, nil
	}
	if err == nil {
		run.rememberCheckpointRules(key, measureCheckpointProgress(result))
		slog.Info("备案预审复用已保存进度", "jobId", run.job,
			"checkpoint", key, "rules", len(result.Checks))
	}
	run.err = err
	return result, err == nil, err
}

// Save 用途 在逐件进度写入前持久化核验后的结论，供任务租约恢复时复用。
// 参数 ctx、key、result 为执行上下文、输入指纹和核验结论。
// 返回值 写入失败或当前租约失效时的错误。
func (run *aiExecution) Save(ctx context.Context, key string, result filingaudit.BatchResult) error {
	current := measureCheckpointProgress(result)
	// 已完成的模型响应仍可在短暂的独立写入期保存，写入资格由数据库租约决定。
	saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	// 有的调用方直接写入，先确认历史数量，避免重启后把同一结果算作新进展。
	if _, known := run.checkpointRules[key]; !known && current.reusable > 0 {
		if _, _, err := run.Load(saveCtx, key); err != nil {
			return err
		}
	}
	previous := run.checkpointRules[key]
	hasNewProgress := current.reusable > previous.reusable || current.verified > previous.verified
	// 与检查点同时清零，避免写入后进程中断时，新进展丢失在超时计数中。
	var saved bool
	started := time.Now()
	err := run.service.pool.QueryRow(saveCtx, `WITH saved AS (
		INSERT INTO filing_precheck_ai_checkpoints (filing_id,policy_version,input_key,job_id,result)
		SELECT filing_id,policy_version,$3,id,$4 FROM filing_prechecks
		`+currentPrecheckClaim+` FOR UPDATE
		ON CONFLICT (filing_id,policy_version,input_key)
		DO UPDATE SET job_id=EXCLUDED.job_id,result=EXCLUDED.result RETURNING job_id
	), reset_timeout AS (
		UPDATE filing_prechecks SET ai_timeouts_without_progress=0
		WHERE id=(SELECT job_id FROM saved) AND $5::boolean AND ai_timeouts_without_progress>0
	) SELECT EXISTS (SELECT 1 FROM saved)`, run.job, run.claim, key, result, hasNewProgress).Scan(&saved)
	run.noteModelStoreTime(modelCheckpointWrite, started)
	if err == nil && !saved {
		err = errAILeaseLost
	}
	if err == nil {
		run.rememberCheckpointRules(key, current)
		if hasNewProgress {
			run.savedRuleProgress = true
			run.aiTimeoutsWithoutProgress = 0
		}
		slog.Info("备案预审保存进度", "jobId", run.job,
			"checkpoint", key, "rules", len(result.Checks), "committedUnixMs", time.Now().UnixMilli())
	} else {
		slog.Warn("备案预审进度保存失败", "jobId", run.job, "checkpoint", key)
	}
	run.err = err
	return err
}

// measureCheckpointProgress 用途 统计可续用结果及已有确证的内容或图像。
// 参数 result 为本次读取或写入的审核结果。
// 返回值 可续用结果数量和已核验结果数量，用于区分新增项及证据升级。
func measureCheckpointProgress(result filingaudit.BatchResult) checkpointProgress {
	var progress checkpointProgress
	for _, check := range result.Checks {
		if check.RuleID == "" || filingaudit.IsIncompleteRuleMessage(check.Message) ||
			(check.Status != "manual" && len(check.Evidence) == 0) {
			continue
		}
		progress.reusable++
		if check.Status != "manual" || slices.ContainsFunc(check.Evidence, func(ref filingaudit.Evidence) bool {
			return ref.Kind == "image" && ref.Quote != ""
		}) {
			progress.verified++
		}
	}
	return progress
}

// rememberCheckpointRules 用途 记录检查点已有的核验量，供同次领取识别新增结果。
// 参数 key 为检查点指纹，progress 为已保存的审核进度。
// 返回值 无。
func (run *aiExecution) rememberCheckpointRules(key string, progress checkpointProgress) {
	if run.checkpointRules == nil {
		run.checkpointRules = make(map[string]checkpointProgress)
	}
	run.checkpointRules[key] = progress
}

// BeforeRequest 用途 在复用批次和发出付费请求前核对材料版本、规则版本与执行租约。
// 参数 ctx 为当前执行上下文。
// 返回值 已过期、租约失效或查询错误。
func (run *aiExecution) BeforeRequest(ctx context.Context) error {
	defer run.noteModelStoreTime(modelInputCheck, time.Now())
	snapshot, err := run.service.source(ctx, run.filing)
	if errors.Is(err, ErrNotFound) || (err == nil && snapshot.Revision != run.revision) {
		run.err = errAIInputSuperseded
		return run.err
	}
	if err != nil {
		run.err = err
		return err
	}
	if run.service.unit != nil {
		currentUnit, err := run.service.unit(ctx, run.filing)
		if errors.Is(err, pgx.ErrNoRows) || (err == nil && currentUnit != run.unit) {
			err = errAIInputSuperseded
		}
		if err != nil {
			run.err = err
			return err
		}
	}
	run.err = run.renewRequestLease(ctx)
	return run.err
}

// unitFingerprint 用途 为预审结果标记参与模型或本地规则判断的单位名录事实。
// 参数 unit 为已读取的单位名、信用代码和行政区划。
// 返回值 名录事实的 SHA-256 指纹。
func unitFingerprint(unit filingaudit.Unit) string {
	raw, _ := json.Marshal(unit)
	digest := sha256.Sum256(raw)
	return hex.EncodeToString(digest[:])
}

// renewRequestLease 用途 在获得模型并发配额后校验规则版本并延长请求所需租期。
// 参数 ctx 为本次检查上下文。
// 返回值 查询失败、规则更新或租约失效错误。
func (run *aiExecution) renewRequestLease(ctx context.Context) error {
	var leaseValid, policyValid bool
	err := run.service.pool.QueryRow(ctx, `WITH policy AS (
		SELECT 1 FROM filing_material_policy WHERE singleton AND version=$3
	), renewed AS (
		UPDATE filing_prechecks SET lease_until=GREATEST(lease_until, clock_timestamp()+$4::integer*interval '1 second')
		`+currentPrecheckClaim+`
			AND EXISTS (SELECT 1 FROM policy)
		RETURNING id
	)
	SELECT EXISTS (SELECT 1 FROM renewed), EXISTS (SELECT 1 FROM policy)`,
		run.job, run.claim, run.policy, int(run.lease.Seconds())).Scan(&leaseValid, &policyValid)
	if err != nil {
		return err
	}
	if !policyValid {
		return errAIInputSuperseded
	}
	if !leaseValid {
		return errAILeaseLost
	}
	return nil
}

// withModelObservations 用途 给同一领取中的请求关联模型用量和客户端名额观测。
// 参数 ctx 为当前审核执行上下文。
// 返回值 将实际归还的名额事件与本批物理调用关联的上下文。
func (run *aiExecution) withModelObservations(ctx context.Context) context.Context {
	ctx = filingaudit.WithUsageObserver(ctx, run.recordUsage)
	return filingaudit.WithModelAdmissionObserver(ctx, func(event filingaudit.ModelAdmissionEvent) {
		slog.Info("备案预审共享模型名额", "jobId", run.job, "attempt", run.attempt, "admission", event)
	})
}

// recordUsage 用途 独立保存本次模型请求的计量结果，包括模型未返回用量的调用。
// 参数 ctx 为请求上下文，usage 为供应商返回的计数及已归类的请求结果。
// 返回值 无，写入失败记录运营日志。
func (run *aiExecution) recordUsage(ctx context.Context, usage filingaudit.Usage) {
	run.saveProviderUsage(ctx, usage, modelBudgetDelta(ctx, usage))
}

// saveProviderUsage 用途 记录供应商真实回执并在同一语句结算整案预算。
// 参数 ctx、usage、budgetDelta 为回执上下文、报告用量及相对于预留应调整的 token 数。
// 返回值 无。数据库写入失败保留原预算并记录运营日志。
func (run *aiExecution) saveProviderUsage(ctx context.Context, usage filingaudit.Usage, budgetDelta int64) {
	recordCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()
	started := time.Now()
	_, err := run.service.pool.Exec(recordCtx, `WITH recorded AS (
		INSERT INTO filing_precheck_ai_usage
		(filing_id,job_id,claim_token,stage,model,provider_request_id,outcome,usage_reported,cache_reported,
		 prompt_tokens,prompt_cache_hit_tokens,prompt_cache_miss_tokens,completion_tokens,reasoning_tokens,
		 duration_ms,http_status,finish_reason,validation_status,reasoning_effort,call_trace,call_content,
		 pruned_rules_count,saved_tokens_est)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,NULLIF($16,0),$17,$18,$19,COALESCE($20::jsonb,'{}'::jsonb),$22,$23,$24)
		RETURNING job_id)
		UPDATE filing_prechecks SET ai_budget_tokens=ai_budget_tokens+$21
		WHERE id=$2 AND $21::bigint<>0 AND EXISTS (SELECT 1 FROM recorded)`,
		run.filing, run.job, run.claim, usage.Stage, usage.Model, usage.RequestID, usage.Outcome,
		usage.Reported, usage.CacheReported, usage.PromptTokens, usage.CacheHitTokens,
		usage.CacheMissTokens, usage.CompletionTokens, usage.ReasoningTokens,
		usage.DurationMS, usage.HTTPStatus, usage.FinishReason, usage.Validation,
		usage.ReasoningEffort, usage.Trace, budgetDelta, usage.Content,
		usage.PrunedRulesCount, usage.SavedTokensEst)
	run.noteModelStoreTime(modelUsageWrite, started)
	if err != nil {
		slog.Warn("备案预审模型用量暂时无法写入", "jobId", run.job,
			"stage", usage.Stage, "model", usage.Model, "outcome", usage.Outcome,
			"usageReported", usage.Reported, "cacheReported", usage.CacheReported,
			"promptTokens", usage.PromptTokens, "cacheHitTokens", usage.CacheHitTokens,
			"cacheMissTokens", usage.CacheMissTokens, "completionTokens", usage.CompletionTokens,
			"reasoningTokens", usage.ReasoningTokens, "durationMs", usage.DurationMS,
			"prunedRulesCount", usage.PrunedRulesCount, "savedTokensEst", usage.SavedTokensEst,
			"httpStatus", usage.HTTPStatus, "finishReason", usage.FinishReason,
			"validationStatus", usage.Validation, "reasoningEffort", usage.ReasoningEffort,
			"callTrace", usage.Trace)
	}
}
