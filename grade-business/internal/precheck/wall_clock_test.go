package precheck

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"grade-business/internal/filingaudit"
)

type wallClockResponse struct {
	CreatedAt          *time.Time `json:"createdAt"`
	FinishedAt         *time.Time `json:"finishedAt"`
	ObservedAt         *time.Time `json:"observedAt"`
	ResumeWaitStarted  *time.Time `json:"resumeWaitStartedAt"`
	ResumeWaitDuration *int64     `json:"resumeWaitDurationMs"`
}

// wallClockOf 用途 读取接口公开的批次计时信息，验证 JSON 字段及旧数据兼容性。
// 参数 t 为测试上下文，job 为已经从服务读取的批次。
// 返回值 响应中的计时字段。
func wallClockOf(t *testing.T, job Job) wallClockResponse {
	t.Helper()
	data, err := json.Marshal(job)
	if err != nil {
		t.Fatal(err)
	}
	var got wallClockResponse
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	return got
}

// TestWallClockSettlesAcrossReclaims 用途 验证退避和调度延迟均纳入自动续审等待及真实总用时。
// 参数 t 为使用隔离 PostgreSQL 的测试上下文。
// 返回值 无。
func TestWallClockSettlesAcrossReclaims(t *testing.T) {
	pool := isolatedPool(t)
	ctx := t.Context()
	const filing = "00000000-0000-4000-8000-000000000001"
	service := New(pool, func(context.Context, string) (Snapshot, error) {
		return Snapshot{Revision: 1}, nil
	})
	job, err := startAuthorized(t, service, filing)
	if err != nil {
		t.Fatal(err)
	}
	clock := wallClockOf(t, job)
	if clock.CreatedAt == nil || clock.ObservedAt == nil || clock.ObservedAt.Before(*clock.CreatedAt) ||
		clock.FinishedAt != nil || clock.ResumeWaitStarted != nil || clock.ResumeWaitDuration == nil ||
		*clock.ResumeWaitDuration != 0 {
		t.Fatalf("首次排队缺少有效计时：%+v", clock)
	}
	run, err := service.claimFiling(ctx, filing)
	if err != nil {
		t.Fatal(err)
	}
	firstQueue := run.durations["queued"]
	if err := service.scheduleReviewContinuation(ctx, &run.run, run.durations, errResumeTimedOutReview); err != nil {
		t.Fatal(err)
	}
	waiting, err := service.Get(ctx, filing, job.ID)
	if err != nil {
		t.Fatal(err)
	}
	clock = wallClockOf(t, waiting)
	if clock.ResumeWaitStarted == nil || clock.ObservedAt == nil || clock.ObservedAt.Before(*clock.ResumeWaitStarted) ||
		clock.ResumeWaitDuration == nil || *clock.ResumeWaitDuration != 0 || waiting.Stage != "" {
		t.Fatalf("主动移交应单独开始续审等待：%+v，阶段=%q", clock, waiting.Stage)
	}
	if _, err := pool.Exec(ctx, `UPDATE filing_prechecks SET
		created_at=clock_timestamp()-interval '40 seconds',
		resume_wait_started_at=clock_timestamp()-interval '25 seconds',
		lease_until=clock_timestamp()-interval '7 seconds' WHERE id=$1`, job.ID); err != nil {
		t.Fatal(err)
	}
	run, err = service.claimFiling(ctx, filing)
	if err != nil {
		t.Fatal(err)
	}
	if run.durations["queued"] != firstQueue {
		t.Fatalf("续审等待污染了首次排队耗时：%v", run.durations)
	}
	service.releaseStoppedReview(ctx, &run.run)
	if _, err := pool.Exec(ctx, `UPDATE filing_prechecks SET
		resume_wait_started_at=clock_timestamp()-interval '5 seconds',
		lease_until=clock_timestamp()-interval '5 seconds' WHERE id=$1`, job.ID); err != nil {
		t.Fatal(err)
	}
	run, err = service.claimFiling(ctx, filing)
	if err != nil {
		t.Fatal(err)
	}
	if err := service.completePrecheck(ctx, &run.run, []Finding{}, contentResult{checks: []filingaudit.Result{}}, run.durations); err != nil {
		t.Fatal(err)
	}
	finished, err := service.Get(ctx, filing, job.ID)
	if err != nil {
		t.Fatal(err)
	}
	clock = wallClockOf(t, finished)
	if finished.Status != "succeeded" || clock.FinishedAt == nil || clock.ResumeWaitStarted != nil ||
		clock.ResumeWaitDuration == nil || *clock.ResumeWaitDuration < 30000 || *clock.ResumeWaitDuration >= 35000 ||
		finished.CreatedAt == nil || clock.FinishedAt.Sub(*finished.CreatedAt).Milliseconds() < *clock.ResumeWaitDuration {
		t.Fatalf("终态应冻结并累计两次独立等待：%+v，状态=%s", clock, finished.Status)
	}
	if _, err := startAuthorized(t, service, filing); err != nil {
		t.Fatal(err)
	}
	history, err := service.Get(ctx, filing, job.ID)
	if err != nil {
		t.Fatal(err)
	}
	archived := wallClockOf(t, history)
	if archived.FinishedAt == nil || !archived.FinishedAt.Equal(*clock.FinishedAt) ||
		archived.ResumeWaitDuration == nil || *archived.ResumeWaitDuration != *clock.ResumeWaitDuration {
		t.Fatalf("归档后终态时刻和已累计等待必须相同：%+v", archived)
	}
}

// TestWallClockTerminalPaths 用途 验证失败、取消和历史未知时刻的接口契约。
// 参数 t 为使用隔离 PostgreSQL 的测试上下文。
// 返回值 无。
func TestWallClockTerminalPaths(t *testing.T) {
	pool := isolatedPool(t)
	ctx := t.Context()
	const filing = "00000000-0000-4000-8000-000000000002"
	service := New(pool, func(context.Context, string) (Snapshot, error) {
		return Snapshot{Revision: 1}, nil
	})
	for _, state := range []string{"cancelled", "failed", "expired", "legacy"} {
		job, err := startAuthorized(t, service, filing)
		if err != nil {
			t.Fatal(err)
		}
		run, err := service.claimFiling(ctx, filing)
		if err != nil {
			t.Fatal(err)
		}
		switch state {
		case "cancelled":
			if err := service.scheduleReviewContinuation(ctx, &run.run, run.durations, errResumeTimedOutReview); err != nil {
				t.Fatal(err)
			}
			_, err = pool.Exec(ctx, `UPDATE filing_prechecks SET
				resume_wait_started_at=clock_timestamp()-interval '4 seconds' WHERE id=$1`, job.ID)
			if err == nil {
				_, err = service.cancel(ctx, filing, job.ID)
			}
		case "failed":
			err = service.completePrecheck(ctx, &run.run, []Finding{}, contentResult{checks: []filingaudit.Result{}, failure: "材料无法读取"}, run.durations)
		case "expired":
			_, err = pool.Exec(ctx, `UPDATE filing_prechecks SET
				lease_until=clock_timestamp()-interval '3 seconds',attempt=$2 WHERE id=$1`, job.ID, maxPrecheckAttempts)
			if err == nil {
				err = service.runOne(ctx, filing)
			}
		case "legacy":
			_, err = pool.Exec(ctx, `UPDATE filing_prechecks SET status='succeeded',
				resume_wait_duration_ms=NULL WHERE id=$1`, job.ID)
		}
		if err != nil {
			t.Fatalf("%s：%v", state, err)
		}
		finished, err := service.Get(ctx, filing, job.ID)
		if err != nil {
			t.Fatal(err)
		}
		clock := wallClockOf(t, finished)
		if clock.CreatedAt == nil || clock.ObservedAt == nil || clock.ResumeWaitStarted != nil {
			t.Fatalf("%s 计时缺失或仍在续审等待：%+v", state, clock)
		}
		if state == "legacy" {
			if clock.FinishedAt != nil || clock.ResumeWaitDuration != nil {
				t.Fatalf("历史缺失的字段必须为空：%+v", clock)
			}
			continue
		}
		if clock.FinishedAt == nil || clock.FinishedAt.Before(*clock.CreatedAt) || clock.ObservedAt.Before(*clock.FinishedAt) {
			t.Fatalf("%s 结束时间未在有效区间内：%+v", state, clock)
		}
		minimum := map[string]int64{"cancelled": 4000, "expired": 3000}[state]
		if clock.ResumeWaitDuration == nil || *clock.ResumeWaitDuration < minimum {
			t.Fatalf("%s 应计入实际等待时间：%+v", state, clock)
		}
	}
}
