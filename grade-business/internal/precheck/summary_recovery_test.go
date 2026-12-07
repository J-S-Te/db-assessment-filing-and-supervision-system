package precheck

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"grade-business/internal/filingaudit"
)

type summaryRestartProbe struct {
	checkpointAssessorProbe
	entered chan struct{}
	prior   time.Duration
	calls   int
}

// AssessWithCheckpoints 用途 模拟首个规则完成后关停及重启续审。
// 参数 ctx、progress、store 是本轮执行上下文、进度回调和真实检查点。
// 返回值 恢复的结论、模拟关停原因或持久化错误。
func (model *summaryRestartProbe) AssessWithCheckpoints(ctx context.Context,
	_ []filingaudit.Document, _ filingaudit.Unit, progress filingaudit.BatchProgress,
	store filingaudit.ReviewCheckpoints,
) (filingaudit.BatchResult, error) {
	model.prior = store.(*aiExecution).summaryElapsed
	const ruleID = "object_number"
	key := strings.Repeat("b", 64)
	result, hit, err := store.Load(ctx, key)
	if err != nil {
		return result, err
	}
	if err := progress(filingaudit.SummarizingReview, nil, 0); err != nil {
		return result, err
	}
	if hit {
		return result, nil
	}
	model.calls++
	result.Checks = []filingaudit.Result{{RuleID: ruleID, Status: "manual", Message: "已保留编号核验"}}
	if err := store.Save(ctx, key, result); err != nil {
		return result, err
	}
	close(model.entered)
	<-ctx.Done()
	return result, ctx.Err()
}

// TestWorkerShutdownResumesSummaryCheckpoint 用途 验证关停后保留同一任务、终审耗时及核验记录。
// 参数 t 提供隔离 PostgreSQL 与模拟终审。
// 返回值 无。
func TestWorkerShutdownResumesSummaryCheckpoint(t *testing.T) {
	pool := isolatedPool(t)
	var filing string
	if err := pool.QueryRow(t.Context(), `INSERT INTO business_cases
		(kind,number,system_name,organization_name,assessment_org,level)
		VALUES ('filing','AI-RESTART','测试系统','测试单位','测试机构','2')
		RETURNING id::text`).Scan(&filing); err != nil {
		t.Fatal(err)
	}
	source := func(context.Context, string) (Snapshot, error) { return Snapshot{Revision: 1}, nil }
	content := func(context.Context, string, []Material) ([]filingaudit.Document, filingaudit.Unit, error) {
		return []filingaudit.Document{{Kind: "filing_form"}}, filingaudit.Unit{}, nil
	}
	first := New(pool, source, content)
	probe := &summaryRestartProbe{entered: make(chan struct{})}
	first.WithAssessor(probe)
	job, err := startAuthorized(t, first, filing)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- first.runOne(ctx, filing) }()
	select {
	case <-probe.entered:
	case err := <-done:
		t.Fatal("任务没有进入终审：", err)
	case <-time.After(4 * time.Second):
		t.Fatal("任务未能进入终审")
	}
	observed := waitForSummaryObservation(t, first, job.ID)
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("关停应终止在途执行：%v", err)
		}
	case <-time.After(4 * time.Second):
		t.Fatal("关停后的预审执行未退出")
	}
	waiting, err := first.Get(t.Context(), filing, job.ID)
	prior := waiting.StageDurationsMS[filingaudit.SummarizingReview]
	if err != nil || waiting.Status != "running" || waiting.Fallback == "" || prior < observed {
		t.Fatalf("关停应在同一批次留下终审耗时并立即可领取：%+v，%v", waiting, err)
	}

	second := New(pool, source, content)
	recovered := &summaryRestartProbe{entered: make(chan struct{})}
	second.WithAssessor(recovered)
	if _, err := second.startWithAuthorization(t.Context(), filing, true, "test-actor"); !errors.Is(err, errPrecheckInProgress) {
		t.Fatalf("等待续审时须保留普通预审批次：%v", err)
	}
	if err := second.runOne(t.Context(), filing); err != nil {
		t.Fatal(err)
	}
	result, err := second.Get(t.Context(), filing, job.ID)
	var attempts int
	if scanErr := pool.QueryRow(t.Context(), "SELECT attempt FROM filing_prechecks WHERE id=$1",
		job.ID).Scan(&attempts); scanErr != nil {
		t.Fatal(scanErr)
	}
	if err != nil || result.Status != "succeeded" || recovered.calls != 0 || attempts != 1 ||
		recovered.prior != time.Duration(prior)*time.Millisecond ||
		result.StageDurationsMS[filingaudit.SummarizingReview] < prior {
		t.Fatalf("续审应复用检查点和累计计时：状态 %s，重做 %d，尝试 %d，原耗时 %s / %dms，%v",
			result.Status, recovered.calls, attempts, recovered.prior, prior, err)
	}
}

// waitForSummaryObservation 用途 验证终审运行期间能保存独立于阶段进度的存活观测。
// 参数 t 提供测试上下文，service 提供隔离数据库，job 是当前批次。
// 返回值 上一次已持久化观测相对于阶段开始的毫秒数。
func waitForSummaryObservation(t *testing.T, service *Service, job string) int64 {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	ticker := time.NewTicker(25 * time.Millisecond)
	defer ticker.Stop()
	for {
		var elapsed int64
		err := service.pool.QueryRow(ctx, `SELECT
			(extract(epoch FROM (progress_observed_at-progress_started_at))*1000)::bigint
			FROM filing_prechecks WHERE id=$1 AND progress_stage=$2`,
			job, filingaudit.SummarizingReview).Scan(&elapsed)
		if err != nil {
			t.Fatal(err)
		}
		if elapsed > 0 {
			return elapsed
		}
		select {
		case <-ctx.Done():
			t.Fatal("终审存活观测没有更新")
		case <-ticker.C:
		}
	}
}

// TestExpiredWorkerKeepsObservedSummaryDuration 用途 验证租约过期后按最后观测恢复终审耗时。
// 参数 t 提供隔离 PostgreSQL 和已过期的执行阶段。
// 返回值 无。
func TestExpiredWorkerKeepsObservedSummaryDuration(t *testing.T) {
	pool := isolatedPool(t)
	const filing = "00000000-0000-4000-8000-100000000091"
	service := New(pool, func(context.Context, string) (Snapshot, error) {
		return Snapshot{Revision: 1}, nil
	}, nil)
	const stage = filingaudit.SummarizingReview
	for _, attempt := range []int{1, maxPrecheckAttempts} {
		job, err := startAuthorized(t, service, filing)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(t.Context(), `UPDATE filing_prechecks SET status='running',
			claim_token=gen_random_uuid(), lease_until=now()-interval '1 minute',
			progress_stage=$2,progress_started_at=now()-interval '5 minutes',
			progress_observed_at=now()-interval '5 minutes'+interval '12 seconds',
			stage_durations_ms=jsonb_build_object($2::text,30000),attempt=$3 WHERE id=$1`,
			job.ID, stage, attempt); err != nil {
			t.Fatal(err)
		}

		if err := service.runOne(t.Context(), filing); err != nil {
			t.Fatal(err)
		}
		result, err := service.Get(t.Context(), filing, job.ID)
		wantStatus := "succeeded"
		if attempt == maxPrecheckAttempts {
			wantStatus = "failed"
		}
		if err != nil || result.Status != wantStatus || result.StageDurationsMS[stage] != 42000 {
			t.Fatalf("只应累计到最后观测时刻：状态 %s，终审耗时 %dms，%v",
				result.Status, result.StageDurationsMS[stage], err)
		}
	}
}
