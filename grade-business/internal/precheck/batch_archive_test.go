package precheck

import (
	"context"
	"testing"
)

// TestArchiveKeepsModelBudget 验证归档批次保留模型调用与 token 用量。
// 参数 t 为隔离 PostgreSQL 验证上下文。
// 返回值 无。
func TestArchiveKeepsModelBudget(t *testing.T) {
	pool := isolatedPool(t)
	ctx := context.Background()
	const filing = "00000000-0000-4000-8000-0000000000f1"
	service := New(pool, func(context.Context, string) (Snapshot, error) {
		return Snapshot{Revision: 1}, nil
	})
	first, err := startAuthorized(t, service, filing)
	if err != nil {
		t.Fatalf("首次发起预审失败：%v", err)
	}
	if _, err := pool.Exec(ctx, `UPDATE filing_prechecks
		SET status='succeeded',finished_at=clock_timestamp(),ai_budget_calls=7,ai_budget_tokens=1234
		WHERE id=$1`, first.ID); err != nil {
		t.Fatalf("准备终态批次失败：%v", err)
	}
	if _, err := startAuthorized(t, service, filing); err != nil {
		t.Fatalf("重审发起失败：%v", err)
	}
	var calls, tokens int64
	if err := pool.QueryRow(ctx, `SELECT ai_budget_calls, ai_budget_tokens
		FROM filing_precheck_history WHERE id=$1`, first.ID).Scan(&calls, &tokens); err != nil {
		t.Fatalf("历史批次缺少用量列或记录：%v", err)
	}
	if calls != 7 || tokens != 1234 {
		t.Fatalf("归档后用量 = %d/%d，期望 7/1234", calls, tokens)
	}
}
