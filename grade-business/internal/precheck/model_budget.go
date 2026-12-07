package precheck

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"grade-business/internal/filingaudit"
)

// reserveModelBudget 用途 以当前任务租约原子预留一次模型调用及其保守 token 估算。
// 参数 ctx、limits、tokens 分别为请求上下文、整案上限和本次预留量。
// 返回值 预算耗尽、租约失效或数据库错误，成功时为空。
func (run *aiExecution) reserveModelBudget(ctx context.Context, limits filingaudit.ModelBatchLimits, tokens int64) error {
	defer run.noteModelStoreTime(modelBudgetReserve, time.Now())
	tag, err := run.service.pool.Exec(ctx, `UPDATE filing_prechecks
		SET ai_budget_calls=ai_budget_calls+1, ai_budget_tokens=ai_budget_tokens+$5
		`+currentPrecheckClaim+` AND ($3::bigint=0 OR ai_budget_calls<$3)
		AND ($4::bigint=0 OR ai_budget_tokens<=$4-$5)`, run.job, run.claim, limits.Calls, limits.Tokens, tokens)
	if err != nil {
		return errors.Join(filingaudit.ErrReviewCheckpoint, err)
	}
	if tag.RowsAffected() == 1 {
		return nil
	}
	var usedCalls int64
	err = run.service.pool.QueryRow(ctx, `SELECT ai_budget_calls FROM filing_prechecks `+currentPrecheckClaim,
		run.job, run.claim).Scan(&usedCalls)
	if errors.Is(err, pgx.ErrNoRows) {
		return errors.Join(filingaudit.ErrReviewCheckpoint, errAILeaseLost)
	}
	if err != nil {
		return errors.Join(filingaudit.ErrReviewCheckpoint, err)
	}
	if limits.Calls > 0 && usedCalls >= limits.Calls {
		return filingaudit.ErrModelCallBudget
	}
	return filingaudit.ErrModelTokenBudget
}

// modelBudgetDelta 用途 计算可信回执与预留的差额，供写入用量的事务一起结算。
// 参数 ctx 为携带模型请求预留的上下文，usage 为真实供应商回执。
// 返回值 需要加到任务已用预算的差额。无回执时保留原预留。
func modelBudgetDelta(ctx context.Context, usage filingaudit.Usage) int64 {
	reserved, ok := filingaudit.ModelRequestReservation(ctx)
	if !ok || !usage.Reported {
		return 0
	}
	return usage.PromptTokens + usage.CompletionTokens - reserved
}
