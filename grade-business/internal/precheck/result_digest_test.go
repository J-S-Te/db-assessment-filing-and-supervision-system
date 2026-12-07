package precheck

import (
	"context"
	"testing"

	"grade-business/internal/filingaudit"
)

// TestResultDigestIsStable 验证摘要对同一结论稳定、对变化敏感。
func TestResultDigestIsStable(t *testing.T) {
	checks := []filingaudit.Result{{RuleID: "object_number", Status: "pass"}}
	coverage := &filingaudit.Coverage{Status: "complete"}
	first := resultDigest(checks, coverage)
	if first == "" || len(first) != 64 {
		t.Fatalf("摘要格式异常：%q", first)
	}
	if resultDigest(checks, coverage) != first {
		t.Fatal("同一输入应产生相同摘要")
	}
	changed := []filingaudit.Result{{RuleID: "object_number", Status: "fail"}}
	if resultDigest(changed, coverage) == first {
		t.Fatal("结论变化后摘要应变化")
	}
	if resultDigest(checks, nil) == first {
		t.Fatal("覆盖变化后摘要应变化")
	}
}

// TestGetFlagsResultDigestMismatch 验证结论被改写后读取时报告摘要不一致。
func TestGetFlagsResultDigestMismatch(t *testing.T) {
	pool := isolatedPool(t)
	ctx := context.Background()
	const filing = "00000000-0000-4000-8000-0000000000e1"
	service := New(pool, func(context.Context, string) (Snapshot, error) {
		return Snapshot{Revision: 1}, nil
	})
	job, err := startAuthorized(t, service, filing)
	if err != nil {
		t.Fatalf("发起预审失败：%v", err)
	}
	rules := filingaudit.Rules()
	checks := make([]filingaudit.Result, 0, len(rules))
	executions := make([]filingaudit.RuleExecution, 0, len(rules))
	for _, rule := range rules {
		checks = append(checks, filingaudit.Result{RuleID: rule.ID, Status: "pass",
			Evidence: []filingaudit.Evidence{{Quote: "定级对象为示例系统", Kind: "text"}}})
		executions = append(executions, filingaudit.RuleExecution{RuleID: rule.ID, Title: rule.Title, Status: "checked"})
	}
	coverage := &filingaudit.Coverage{Status: "complete", RuleExecutions: executions}
	digest := resultDigest(checks, coverage)
	if _, err := pool.Exec(ctx, `UPDATE filing_prechecks SET status='succeeded',finished_at=clock_timestamp(),
		check_results=$1,check_source='local_rules',audit_coverage=$2,result_sha256=$3 WHERE id=$4`,
		checks, coverage, digest, job.ID); err != nil {
		t.Fatalf("准备终态批次失败：%v", err)
	}
	loaded, err := service.Get(ctx, filing, "")
	if err != nil {
		t.Fatalf("读取预审失败：%v", err)
	}
	for _, problem := range loaded.Integrity {
		if problem.Code == "result_digest_mismatch" {
			t.Fatal("未被改写时不应报摘要不一致")
		}
	}
	if _, err := pool.Exec(ctx, `UPDATE filing_prechecks
		SET check_results = jsonb_set(check_results, '{0,status}', '"fail"') WHERE id=$1`, job.ID); err != nil {
		t.Fatalf("改写结论失败：%v", err)
	}
	loaded, err = service.Get(ctx, filing, "")
	if err != nil {
		t.Fatalf("读取预审失败：%v", err)
	}
	found := false
	for _, problem := range loaded.Integrity {
		if problem.Code == "result_digest_mismatch" {
			found = true
		}
	}
	if !found {
		t.Fatalf("结论被改写后应报摘要不一致，实际 = %+v", loaded.Integrity)
	}
}
