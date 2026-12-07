package precheck

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"grade-business/internal/filingaudit"
)

type schedulingModel struct {
	assessmentStub
	block   map[string]bool
	started chan string
	stopped chan string
}

// Timeout 用途 让阻塞批次在观测窗口内继续占用各自的执行名额。
// 参数 无。
// 返回值 大于测试观测时间的审核超时。
func (m *schedulingModel) Timeout() time.Duration { return 10 * time.Second }

// Assess 用途 模拟慢批次与可完成的批次，观察归属和取消传播。
// 参数 ctx、docs、unit 为模型上下文、仅属于当前备案的材料及其单位。
// 返回值 当前输入的标识，或该批次的取消错误。
func (m *schedulingModel) Assess(ctx context.Context, docs []filingaudit.Document,
	_ filingaudit.Unit,
) ([]filingaudit.Result, error) {
	id := docs[0].FileName
	m.started <- id
	if m.block[id] {
		<-ctx.Done()
		m.stopped <- id
		return nil, ctx.Err()
	}
	return []filingaudit.Result{{RuleID: "object_number", Message: id}}, nil
}

// TestPrecheckBlockedFilingsDoNotHoldOtherJobs 用途 验证两个长任务占用旧并发上限后其他备案仍可完成。
// 参数 t 为隔离 PostgreSQL 和合成模型上下文。
// 返回值 无。
func TestPrecheckBlockedFilingsDoNotHoldOtherJobs(t *testing.T) {
	const first = "00000000-0000-4000-8000-000000000011"
	const second = "00000000-0000-4000-8000-000000000012"
	const other = "00000000-0000-4000-8000-000000000013"
	model := &schedulingModel{
		block: map[string]bool{first: true, second: true}, started: make(chan string, 8), stopped: make(chan string, 8),
	}
	service, _ := schedulerFixture(t, model)
	job1, job2 := startSchedulerJob(t, service, first), startSchedulerJob(t, service, second)
	for range 2 {
		select {
		case <-model.started:
		case <-time.After(2 * time.Second):
			t.Fatal("旧两个并发名额应先进入慢任务")
		}
	}
	job3 := startSchedulerJob(t, service, other)
	waitSchedulerStatus(t, service, other, job3.ID, "succeeded")
	waitSchedulerStatus(t, service, first, job1.ID, "running")
	waitSchedulerStatus(t, service, second, job2.ID, "running")
}

// TestPrecheckCancelStopsOnlyOneFiling 用途 验证中断已领取的任务，并让同备案的新版本继续执行。
// 参数 t 为隔离数据库、两份有效备案与纯本地模型上下文。
// 返回值 无。
func TestPrecheckCancelStopsOnlyOneFiling(t *testing.T) {
	const first = "00000000-0000-4000-8000-000000000021"
	const other = "00000000-0000-4000-8000-000000000022"
	model := &schedulingModel{
		block: map[string]bool{first: true, other: true}, started: make(chan string, 8), stopped: make(chan string, 8),
	}
	service, revision := schedulerFixture(t, model)
	job := startSchedulerJob(t, service, first)
	otherJob := startSchedulerJob(t, service, other)
	for range 2 {
		select {
		case <-model.started:
		case <-time.After(2 * time.Second):
			t.Fatal("两条备案都应在运行")
		}
	}
	mux := http.NewServeMux()
	service.Register(mux)
	cancelSchedulerJob(t, mux, other, job.ID, http.StatusNotFound)
	revision.Store(2)
	waiting := startSchedulerJob(t, service, first)
	waitSchedulerStatus(t, service, first, waiting.ID, "queued")
	cancelSchedulerJob(t, mux, first, waiting.ID, http.StatusOK)
	select {
	case stopped := <-model.stopped:
		if stopped != first {
			t.Fatalf("停止了其他备案：%s", stopped)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("结束请求未传递给正在运行的模型")
	}
	waitSchedulerStatus(t, service, other, otherJob.ID, "running")
	waitSchedulerStatus(t, service, first, job.ID, "cancelled")
	cancelSchedulerJob(t, mux, first, waiting.ID, http.StatusOK)
	cancelSchedulerJob(t, mux, first, job.ID, http.StatusOK)
	next := startSchedulerJob(t, service, first)
	if next.ID == waiting.ID || next.ID == job.ID {
		t.Fatal("结束后应允许新批次")
	}
	waitSchedulerStatus(t, service, first, next.ID, "running")
}

// TestPrecheckCancellationUsesFilingLock 用途 验证同备案结束与领取串行，另一备案仍能结束。
// 参数 t 为隔离数据库和端到端事务上下文。
// 返回值 无。
func TestPrecheckCancellationUsesFilingLock(t *testing.T) {
	const first = "00000000-0000-4000-8000-0000000000a1"
	const upper = "00000000-0000-4000-8000-0000000000A1"
	const other = "00000000-0000-4000-8000-0000000000b2"
	pool := isolatedPool(t)
	service := New(pool, func(context.Context, string) (Snapshot, error) {
		return Snapshot{Revision: 1}, nil
	})
	job, otherJob := startSchedulerJob(t, service, first), startSchedulerJob(t, service, other)
	tx, err := pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(t.Context())
	if _, err := tx.Exec(t.Context(), `SELECT pg_advisory_xact_lock(`+filingLockKey+`)`, first); err != nil {
		t.Fatal(err)
	}
	limited, stop := context.WithTimeout(t.Context(), 250*time.Millisecond)
	defer stop()
	if _, err := service.cancel(limited, upper, job.ID); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("同备案结束应等待正在持锁的操作：%v", err)
	}
	if stopped, err := service.cancel(t.Context(), other, otherJob.ID); err != nil || stopped.Status != "cancelled" {
		t.Fatalf("另一备案执行应独立：%s，%v", stopped.Status, err)
	}
	if err := tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	if stopped, err := service.cancel(t.Context(), first, job.ID); err != nil || stopped.Status != "cancelled" {
		t.Fatalf("领取事务释放后可结束本备案：%s，%v", stopped.Status, err)
	}
}

// schedulerFixture 用途 启动两个服务循环验证跨进程等价的数据库领取协调。
// 参数 t 为测试生命周期，model 为可观察的合成审核器。
// 返回值 提供请求的实例及可改变的材料版本。
func schedulerFixture(t *testing.T, model Assessor) (*Service, *atomic.Int64) {
	t.Helper()
	pool := isolatedPool(t)
	revision := new(atomic.Int64)
	revision.Store(1)
	source := func(context.Context, string) (Snapshot, error) {
		return Snapshot{Revision: revision.Load()}, nil
	}
	content := func(_ context.Context, id string, _ []Material) ([]filingaudit.Document, filingaudit.Unit, error) {
		return []filingaudit.Document{{FileName: id}}, filingaudit.Unit{}, nil
	}
	api := New(pool, source, content)
	worker := New(pool, source, content)
	worker.WithAssessor(model)
	api.WithAssessor(model)
	ctx, stop := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		worker.Run(ctx)
	}()
	t.Cleanup(func() { stop(); <-done })
	return api, revision
}

// startSchedulerJob 用途 提交测试备案以观察真实持久队列。
// 参数 t、service 和 filing 分别为测试上下文、业务服务与备案编号。
// 返回值 新入队或正在处理的该备案批次。
func startSchedulerJob(t *testing.T, service *Service, filing string) Job {
	t.Helper()
	job, err := startAuthorized(t, service, filing)
	if err != nil {
		t.Fatal(err)
	}
	return job
}

// waitSchedulerStatus 用途 等待读取到指定备案和批次的持久化状态。
// 参数 t、service、filing、job、status 分别为测试上下文、服务、备案、批次与预期状态。
// 返回值 无。
func waitSchedulerStatus(t *testing.T, service *Service, filing, job, status string) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	var current Job
	for time.Now().Before(deadline) {
		result, err := service.Get(t.Context(), filing, job)
		if err != nil {
			t.Fatal(err)
		}
		if result.Status == status {
			return
		}
		current = result
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("批次需要到达 %s，实际 %s", status, current.Status)
}

// cancelSchedulerJob 用途 从另一服务实例发送精确到备案和批次的结束请求。
// 参数 t、mux、filing、job、status 为测试、路由、备案、批次与预期 HTTP 状态。
// 返回值 无。
func cancelSchedulerJob(t *testing.T, mux http.Handler, filing, job string, status int) {
	t.Helper()
	response := httptest.NewRecorder()
	mux.ServeHTTP(response, httptest.NewRequest(http.MethodPost,
		"/api/v1/filings/"+filing+"/prechecks/"+job+"/cancel", nil))
	if response.Code != status {
		t.Fatalf("结束预审返回 HTTP %d，预期 %d", response.Code, status)
	}
	if status == http.StatusOK {
		var result Job
		if err := json.NewDecoder(response.Body).Decode(&result); err != nil || result.Status != "cancelled" {
			t.Fatalf("应返回已结束状态，实际 %s，解码错误 %v", result.Status, err)
		}
	}
}
