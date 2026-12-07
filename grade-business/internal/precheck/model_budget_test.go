package precheck

import (
	"context"
	"errors"
	"testing"

	"grade-business/internal/filingaudit"
)

// TestModelBudgetIsAtomicAndSurvivesReclaim 用途 核对并发预留和跨租约续审共用同一整案额度。
// 参数 t 为一次性 PostgreSQL 库和两次任务领取的测试上下文。
// 返回值 无。重复领取不重置预算，失效租约不能继续预留。
func TestModelBudgetIsAtomicAndSurvivesReclaim(t *testing.T) {
	pool := isolatedPool(t)
	var filing string
	if err := pool.QueryRow(t.Context(), `INSERT INTO business_cases
		(kind,number,system_name,organization_name,assessment_org,level)
		VALUES('filing','AI-BUDGET','测试系统','测试单位','测试机构','2') RETURNING id::text`).Scan(&filing); err != nil {
		t.Fatal(err)
	}
	service := New(pool, func(context.Context, string) (Snapshot, error) {
		return Snapshot{Revision: 1}, nil
	})
	job, err := service.startWithAuthorization(t.Context(), filing, false, "test-actor")
	if err != nil {
		t.Fatal(err)
	}
	claim, err := service.claimFiling(t.Context(), filing)
	if err != nil || claim.run.job != job.ID {
		t.Fatalf("领取失败：%v", err)
	}
	limits := filingaudit.ModelBatchLimits{Calls: 3, Tokens: 80}
	outcomes := make(chan error, 4)
	for range 4 {
		go func() { outcomes <- claim.run.reserveModelBudget(t.Context(), limits, 40) }()
	}
	granted := 0
	for range 4 {
		switch err := <-outcomes; {
		case err == nil:
			granted++
		case errors.Is(err, filingaudit.ErrModelTokenBudget):
		default:
			t.Fatal(err)
		}
	}
	if granted != 2 {
		t.Fatalf("并发调用越过 80 token 的任务预算：%d", granted)
	}
	service.releaseStoppedReview(t.Context(), &claim.run)
	resumed, err := service.claimFiling(t.Context(), filing)
	if err != nil || resumed.run.job != job.ID || resumed.run.claim == claim.run.claim {
		t.Fatalf("续审未在原任务上取得新租约：%v", err)
	}
	if err := resumed.run.reserveModelBudget(t.Context(), limits, 1); !errors.Is(err, filingaudit.ErrModelTokenBudget) {
		t.Fatalf("续审丢失已用 token 预算：%v", err)
	}
	// 旧领取的真实回执晚到时，额度仍结算到同一任务。另一条无回执的预留保留。
	claim.run.saveProviderUsage(t.Context(), filingaudit.Usage{Stage: "deepseek", Reported: true,
		PromptTokens: 7, CompletionTokens: 4}, 11-40)
	if err := resumed.run.reserveModelBudget(t.Context(), limits, 29); err != nil {
		t.Fatalf("新领取不能使用真实回执释放的额度：%v", err)
	}
	if err := resumed.run.reserveModelBudget(t.Context(), limits, 0); !errors.Is(err, filingaudit.ErrModelCallBudget) {
		t.Fatalf("续审丢失整案请求次数预算：%v", err)
	}
	if err := claim.run.reserveModelBudget(t.Context(), limits, 0); !errors.Is(err, errAILeaseLost) {
		t.Fatalf("旧领取不应继续消耗任务额度：%v", err)
	}
	var calls, tokens, receipts int
	err = pool.QueryRow(t.Context(), `SELECT ai_budget_calls,ai_budget_tokens,
		(SELECT count(*) FROM filing_precheck_ai_usage WHERE job_id=$1 AND claim_token=$2)
		FROM filing_prechecks WHERE id=$1`, job.ID, claim.run.claim).Scan(&calls, &tokens, &receipts)
	if err != nil || calls != 3 || tokens != 80 || receipts != 1 {
		t.Fatalf("已用预算或旧租约回执不正确：%d，%d，%d，%v", calls, tokens, receipts, err)
	}
}
