package precheck

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"

	"grade-business/internal/filingaudit"
)

type checkpointAssessorProbe struct {
	assessmentStub
	calls         int
	stages        []string
	stopAfterSave context.CancelFunc
	afterSave     func()
}

// AssessBatch 用途 为不支持检查点的旧入口返回错误，避免测试误走该路径。
// 参数 ctx、docs、unit、progress 为旧接口的执行参数。
// 返回值 明确指出调用路径错误的结果。
func (model *checkpointAssessorProbe) AssessBatch(context.Context, []filingaudit.Document,
	filingaudit.Unit, filingaudit.BatchProgress,
) (filingaudit.BatchResult, error) {
	return filingaudit.BatchResult{}, errors.New("测试应使用可恢复审核")
}

// AssessWithCheckpoints 用途 模拟模型完成一次请求，并通过实际 worker 保存检查点与用量。
// 参数 ctx、docs、unit、progress、store 为执行上下文、合成材料、名录、进度和持久化接口。
// 返回值 当前素材的核验结果或持久化错误。
func (model *checkpointAssessorProbe) AssessWithCheckpoints(ctx context.Context,
	docs []filingaudit.Document, _ filingaudit.Unit, progress filingaudit.BatchProgress,
	store filingaudit.ReviewCheckpoints,
) (filingaudit.BatchResult, error) {
	key := strings.Repeat("a", 64)
	result, hit, err := store.Load(ctx, key)
	if err != nil {
		return result, err
	}
	if !hit {
		if err := store.BeforeRequest(ctx); err != nil {
			return result, err
		}
		model.calls++
		run := store.(*aiExecution)
		stages := model.stages
		if len(stages) == 0 {
			stages = []string{filingaudit.ReviewingMaterials}
		}
		for _, stage := range stages {
			run.recordUsage(ctx, filingaudit.Usage{Model: "deepseek-flash", Stage: stage,
				Outcome: "success", Reported: true, CacheReported: true, PromptTokens: 420,
				CacheHitTokens: 100, CacheMissTokens: 320, CompletionTokens: 140, ReasoningTokens: 50,
				DurationMS: 124, HTTPStatus: 200, FinishReason: "stop", Validation: "valid", ReasoningEffort: "low"})
		}
		result.Checks = []filingaudit.Result{{RuleID: "object_number", Status: "manual",
			Message: docs[0].FileName}}
		result.Materials = []filingaudit.MaterialReview{{FileName: docs[0].FileName, Status: "reviewed"}}
		if err := store.Save(ctx, key, result); err != nil {
			return result, err
		}
		if model.stopAfterSave != nil {
			model.stopAfterSave()
			return result, ctx.Err()
		}
		if model.afterSave != nil {
			model.afterSave()
		}
	}
	return result, progress(filingaudit.ReviewingMaterials, result.Materials, len(docs))
}

// TestPrecheckAIStoreIntegration 用途 验证同案复用、旧批次可查、显式重审和付费用量持久化。
// 参数 t 提供隔离的 PostgreSQL schema 和合成备案。
// 返回值 无。
func TestPrecheckAIStoreIntegration(t *testing.T) {
	pool := isolatedPool(t)
	var filing, other string
	for index, id := range []*string{&filing, &other} {
		err := pool.QueryRow(t.Context(), `INSERT INTO business_cases
			(kind,number,system_name,organization_name,assessment_org,level)
			VALUES('filing',$1,'测试系统','测试单位','测试机构','2') RETURNING id::text`,
			[]string{"AI-TEST-001", "AI-TEST-002"}[index]).Scan(id)
		if err != nil {
			t.Fatal(err)
		}
	}
	currentUnit := filingaudit.Unit{Name: "合成单位甲"}
	service := New(pool, func(context.Context, string) (Snapshot, error) {
		return Snapshot{Revision: 1}, nil
	}, func(_ context.Context, id string, _ []Material) ([]filingaudit.Document, filingaudit.Unit, error) {
		return []filingaudit.Document{{FileName: id}}, currentUnit, nil
	})
	service.WithUnitSource(func(context.Context, string) (filingaudit.Unit, error) { return currentUnit, nil })
	model := &checkpointAssessorProbe{}
	service.WithAssessor(model)
	run := func(id string, force bool) Job {
		job, err := service.startWithAuthorization(t.Context(), id, force, "test-actor")
		if err != nil {
			t.Fatal(err)
		}
		if err := service.runOne(t.Context(), id); err != nil {
			t.Fatal(err)
		}
		job, err = service.Get(t.Context(), id, job.ID)
		if err != nil || job.Stale || job.Status != "succeeded" || job.Source != "deepseek" ||
			len(job.Checks) != len(filingaudit.Rules()) || job.Checks[0].Message != id {
			t.Fatalf("工作进程写入的结论不正确：%+v，%v", job, err)
		}
		return job
	}
	first := run(filing, false)
	repeated := run(filing, false)
	if model.calls != 1 || repeated.ID == first.ID || !reflect.DeepEqual(first.Checks, repeated.Checks) {
		t.Fatal("重复发起应复用已核验结论并保留独立批次")
	}
	archived, err := service.Get(t.Context(), filing, first.ID)
	if err != nil || !reflect.DeepEqual(archived.StageDurationsMS, first.StageDurationsMS) {
		t.Fatalf("历史批次应保留阶段耗时：%+v，%v", archived, err)
	}
	if _, err := service.Get(t.Context(), other, first.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("其他备案不应读到同案缓存或批次：%v", err)
	}
	run(other, false)
	forced := run(filing, true)
	var records int
	var allOutput int64
	err = pool.QueryRow(t.Context(), `SELECT count(*),sum(completion_tokens)
		FROM filing_precheck_ai_usage WHERE usage_reported AND cache_reported`).Scan(&records, &allOutput)
	if err != nil || model.calls != 3 || records != 3 || allOutput != 420 {
		t.Fatalf("只应记录真实请求并按备案隔离，调用 %d，记录 %d，输出 %d，错误 %v",
			model.calls, records, allOutput, err)
	}
	err = pool.QueryRow(t.Context(), `SELECT count(*) FROM filing_precheck_ai_usage
		WHERE job_id=$1 AND stage='deepseek' AND reasoning_tokens=50 AND duration_ms=124 AND http_status=200
		AND finish_reason='stop' AND validation_status='valid' AND reasoning_effort='low'`, forced.ID).Scan(&records)
	if err != nil || records != 1 {
		t.Fatalf("强制重审的新调用应单独计量，记录 %d，错误 %v", records, err)
	}
	model.stages = []string{filingaudit.ComparingMaterials, filingaudit.ObservingImages}
	followup := run(filing, true)
	err = pool.QueryRow(t.Context(), `SELECT count(DISTINCT stage) FROM filing_precheck_ai_usage
		WHERE job_id=$1 AND stage IN ('deepseek_compare','deepseek_vision')`, followup.ID).Scan(&records)
	if err != nil || records != 2 {
		t.Fatalf("续审和视觉核验都应独立计量：%d，%v", records, err)
	}
	model.stages = nil
	resumeAfterWorkerStop(t, service, model, filing)
	assertDirectoryChange(t, service, model, filing, &currentUnit)
}

// assertDirectoryChange 用途 验证模型处理期间名录发生变化时原结论标记过时。
// 参数 t、service、model、filing、current 为隔离测试、预审服务、模拟模型、备案和可修改名录。
// 返回值 无。
func assertDirectoryChange(t *testing.T, service *Service, model *checkpointAssessorProbe,
	filing string, current *filingaudit.Unit,
) {
	t.Helper()
	job, err := service.startWithAuthorization(t.Context(), filing, true, "test-actor")
	if err != nil {
		t.Fatal(err)
	}
	model.afterSave = func() { current.Name = "合成单位乙" }
	if err := service.runOne(t.Context(), filing); err != nil {
		t.Fatal(err)
	}
	model.afterSave = nil
	result, err := service.Get(t.Context(), filing, job.ID)
	if err != nil || !result.Stale || result.Source != "deepseek" {
		t.Fatalf("模型运行期间变化的名录应使旧结论过时：%+v，%v", result, err)
	}
}

// resumeAfterWorkerStop 用途 验证强制重审任务换领后只继续缺失步骤。
// 参数 t、service、model、filing 为测试环境、队列服务、模拟模型和备案标识。
// 返回值 无。
func resumeAfterWorkerStop(t *testing.T, service *Service, model *checkpointAssessorProbe, filing string) {
	t.Helper()
	job, err := service.startWithAuthorization(t.Context(), filing, true, "test-actor")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	model.stopAfterSave = cancel
	if err := service.runOne(ctx, filing); !errors.Is(err, context.Canceled) {
		t.Fatalf("第一个 worker 应在保存检查点后退出：%v", err)
	}
	model.stopAfterSave = nil
	result, err := service.Get(t.Context(), filing, job.ID)
	if err != nil || result.Status != "running" {
		t.Fatalf("中断任务应保持等待恢复：%+v，%v", result, err)
	}
	if _, err := service.pool.Exec(t.Context(), `UPDATE filing_prechecks
		SET lease_until=now()-interval '1 second' WHERE id=$1`, job.ID); err != nil {
		t.Fatal(err)
	}
	calls := model.calls
	if err := service.runOne(t.Context(), filing); err != nil {
		t.Fatal(err)
	}
	result, err = service.Get(t.Context(), filing, job.ID)
	if err != nil || result.Status != "succeeded" || calls != model.calls {
		t.Fatalf("重新领取应复用同任务已保存的结论：%+v，%v，新增调用 %d",
			result, err, model.calls-calls)
	}
}

// TestPrecheckRejectsInvalidForce 用途 验证明示重审只接受唯一的布尔值。
// 参数 t 提供 HTTP 路由测试上下文。
// 返回值 无。
func TestPrecheckRejectsInvalidForce(t *testing.T) {
	mux := http.NewServeMux()
	New(nil, nil).Register(mux)
	for _, query := range []string{"?force=", "?force=1", "?force=false&force=true"} {
		response := httptest.NewRecorder()
		mux.ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/api/v1/filings/fixture/prechecks"+query, nil))
		if response.Code != http.StatusBadRequest {
			t.Fatalf("非法重审参数 %q 得到状态 %d", query, response.Code)
		}
	}
}

// TestForcePrecheckClaimConflict 用途 验证普通任务可在领取前升级为强制，但运行后返回冲突。
// 参数 t 提供隔离 PostgreSQL 与 HTTP 路由。
// 返回值 无。
func TestForcePrecheckClaimConflict(t *testing.T) {
	pool := isolatedPool(t)
	service := New(pool, func(context.Context, string) (Snapshot, error) { return Snapshot{Revision: 1}, nil })
	const queued = "00000000-0000-4000-8000-100000000001"
	const running = "00000000-0000-4000-8000-100000000002"
	first, err := startAuthorized(t, service, queued)
	if err != nil {
		t.Fatal(err)
	}
	same, err := service.startWithAuthorization(t.Context(), queued, true, "test-actor")
	if err != nil || same.ID != first.ID {
		t.Fatalf("排队中的任务应原子提升优先复算设置：%+v，%v", same, err)
	}
	var force bool
	if err := pool.QueryRow(t.Context(), `SELECT force_ai FROM filing_prechecks WHERE id=$1`, first.ID).Scan(&force); err != nil || !force {
		t.Fatalf("已排队任务未被标记强制重审：%v", err)
	}
	active, err := startAuthorized(t, service, running)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), `UPDATE filing_prechecks
		SET status='running',lease_until=now()+interval '1 minute' WHERE id=$1`, active.ID); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	service.Register(mux)
	response := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/api/v1/filings/"+running+"/prechecks?force=true", nil)
	mux.ServeHTTP(response, request)
	if response.Code != http.StatusConflict {
		t.Fatalf("普通任务已领取时显式重审应返回冲突，实际 %d", response.Code)
	}
}

type checkpointTimeoutProbe struct {
	checkpointAssessorProbe
	timeouts []bool
	claims   int
}

// AssessWithCheckpoints 用途 按预设领取产生新核验项或复用同一检查点，再模拟模型超时。
// 参数 ctx、docs、unit、progress、store 为模型上下文、合成材料、名录、进度和真实检查点。
// 返回值 已核验的项、模拟超时或持久化错误。
func (model *checkpointTimeoutProbe) AssessWithCheckpoints(ctx context.Context,
	docs []filingaudit.Document, _ filingaudit.Unit, progress filingaudit.BatchProgress,
	store filingaudit.ReviewCheckpoints,
) (filingaudit.BatchResult, error) {
	key := strings.Repeat("b", 64)
	result, _, err := store.Load(ctx, key)
	if err != nil {
		return result, err
	}
	claim := model.claims
	model.claims++
	if claim >= len(model.timeouts) {
		for _, rule := range filingaudit.Rules() {
			if !slices.ContainsFunc(result.Checks, func(item filingaudit.Result) bool { return item.RuleID == rule.ID }) {
				result.Checks = append(result.Checks, filingaudit.Result{RuleID: rule.ID, Status: "manual",
					Message: "合成材料的对应字段需要人工复核"})
			}
		}
		return result, progress(filingaudit.ReviewingMaterials, result.Materials, len(docs))
	}
	if err := store.BeforeRequest(ctx); err != nil {
		return result, err
	}
	if model.timeouts[claim] {
		result.Checks = append(result.Checks, timeoutCheckpointCheck(docs[1], len(result.Checks)))
		model.calls++
	}
	if len(result.Checks) != 0 {
		if err := store.Save(ctx, key, result); err != nil {
			return result, err
		}
	}
	if err := progress(filingaudit.ReviewingMaterials, nil, len(docs)); err != nil {
		return result, err
	}
	return result, errors.Join(filingaudit.ErrSummaryIncomplete, context.DeadlineExceeded)
}

// timeoutCheckpointCheck 用途 为模拟模型构造一条独立、有原件引文的已核验规则。
// 参数 report 为合成报告，index 为本轮新完成的规则下标。
// 返回值 可由真实检查点累计的报告核验结果。
func timeoutCheckpointCheck(report filingaudit.Document, index int) filingaudit.Result {
	ruleIDs := []string{"assets", "business_description", "carried_data"}
	line := report.Lines[index]
	return filingaudit.Result{RuleID: ruleIDs[index], Status: "pass", Message: line.Text,
		Evidence: []filingaudit.Evidence{{AttachmentID: report.AttachmentID, FileName: report.FileName,
			Location: line.Location, Quote: line.Text}}}
}

// checkpointTimeoutService 用途 准备含本地名录差异与可独立核验报告内容的预审批次。
// 参数 t 为隔离数据库测试，model 为接管模型调用的检查点探针。
// 返回值 真实预审服务及合成备案的标识。
func checkpointTimeoutService(t *testing.T, model *checkpointTimeoutProbe) (*Service, string) {
	t.Helper()
	pool := isolatedPool(t)
	var filing string
	if err := pool.QueryRow(t.Context(), `INSERT INTO business_cases
		(kind,number,system_name,organization_name,assessment_org,level)
		VALUES ('filing','AI-TIMEOUT','测试系统','测试单位','测试机构','2')
		RETURNING id::text`).Scan(&filing); err != nil {
		t.Fatal(err)
	}
	service := New(pool, func(ctx context.Context, _ string) (Snapshot, error) {
		return Snapshot{Revision: 1}, ctx.Err()
	}, func(context.Context, string, []Material) ([]filingaudit.Document, filingaudit.Unit, error) {
		return []filingaudit.Document{
			{AttachmentID: "form", FileName: "备案表.doc", Kind: "filing_form", Lines: []filingaudit.Line{
				{Location: "第 1 段", Text: "统一社会信用代码：91330000000000000A"},
			}},
			{AttachmentID: "report", FileName: "定级报告.doc", Kind: "classification_report", Lines: []filingaudit.Line{
				{Location: "第 2 段", Text: "机房内设两台业务交换机"},
				{Location: "第 3 段", Text: "系统提供单位内部档案查询"},
				{Location: "第 4 段", Text: "业务数据库保存档案目录"},
			}},
		}, filingaudit.Unit{Code: "91330000000000000B"}, nil
	})
	service.WithAssessor(model)
	return service, filing
}

// TestCheckpointTimeoutRetriesUntilSuccess 用途 验证新增核验结果重置超时退避，且同批次可继续超过队列尝试次数。
// 参数 t 提供隔离 PostgreSQL 与合成材料。
// 返回值 无。
func TestCheckpointTimeoutRetriesUntilSuccess(t *testing.T) {
	model := &checkpointTimeoutProbe{timeouts: []bool{false, false, true, false, false, true, true}}
	service, filing := checkpointTimeoutService(t, model)
	job, err := startAuthorized(t, service, filing)
	if err != nil {
		t.Fatal(err)
	}
	for i, delay := range []float64{15, 30, 15, 30, 60, 15, 15} {
		if err := service.runOne(t.Context(), filing); err != nil {
			t.Fatal(err)
		}
		assertCheckpointResumeWait(t, service, filing, job.ID, i+1, delay)
	}
	if err := service.runOne(t.Context(), filing); err != nil {
		t.Fatal(err)
	}
	result, err := service.Get(t.Context(), filing, job.ID)
	if err != nil || result.Status != "succeeded" || result.Source != "deepseek" ||
		result.Fallback != "" || model.calls != 3 || model.claims <= maxPrecheckAttempts || len(result.Checks) == 0 {
		t.Fatalf("恢复后应复用已核验项并在原批次写入 AI 结果：%+v，%v", result, err)
	}
}

// TestCheckpointTimeoutWithoutProgressPublishesPartial 用途 验证连续三次无新增规则后原批次收口并发布合并证据。
// 参数 t 提供隔离 PostgreSQL、合成原件和模型替身。
// 返回值 无。
func TestCheckpointTimeoutWithoutProgressPublishesPartial(t *testing.T) {
	model := &checkpointTimeoutProbe{timeouts: []bool{true, false, false, false}}
	service, filing := checkpointTimeoutService(t, model)
	job, err := startAuthorized(t, service, filing)
	if err != nil {
		t.Fatal(err)
	}
	for i := range 3 {
		if err := service.runOne(t.Context(), filing); err != nil {
			t.Fatal(err)
		}
		assertCheckpointResumeWait(t, service, filing, job.ID, i+1, 0)
	}
	if err := service.runOne(t.Context(), filing); err != nil {
		t.Fatal(err)
	}
	result, err := service.Get(t.Context(), filing, job.ID)
	if err != nil || result.ID != job.ID || result.Status != "succeeded" || result.FinishedAt == nil ||
		result.ResumeWaitStartedAt != nil || result.Source != "deepseek" || result.Fallback == "" ||
		result.Coverage == nil || result.Coverage.Status != "partial" || len(result.Coverage.Gaps) == 0 {
		t.Fatalf("第三次无新增规则应结束原批次并发布部分核验结果：%+v，%v", result, err)
	}
	assertTimeoutPublishedEvidence(t, result)
	if err := service.runOne(t.Context(), filing); err != nil {
		t.Fatal(err)
	}
	if model.claims != 4 {
		t.Fatalf("已发布部分结论的批次又被续领，共 %d 次", model.claims)
	}
}

// TestCheckpointDeadlineCountsAsModelTimeout 用途 验证模型批次截止时被中断的检查点操作仍计入模型超时。
// 参数 t 用于报告续审分类与预期不一致的错误。
// 返回值 无。
func TestCheckpointDeadlineCountsAsModelTimeout(t *testing.T) {
	run := aiExecution{err: context.DeadlineExceeded}
	_, err := finishTimedOutModelReview(t.Context(), &run, filingaudit.BatchResult{})
	if !errors.Is(err, errResumeTimedOutAIReview) {
		t.Fatalf("检查点抵达模型批次截止时间时应计入模型超时，实际 %v", err)
	}
}

// TestCheckpointVisualProgressSurvivesRestart 用途 验证同一图像的完整观察会持久化重置超时计数。
// 参数 t 为隔离数据库、合成原件和模型替身提供测试上下文。
// 返回值 无。
func TestCheckpointVisualProgressSurvivesRestart(t *testing.T) {
	model := &checkpointTimeoutProbe{timeouts: []bool{false, false, false, false, false}}
	service, filing := checkpointTimeoutService(t, model)
	ctx := t.Context()
	job, err := startAuthorized(t, service, filing)
	if err != nil {
		t.Fatal(err)
	}
	check := filingaudit.Result{RuleID: "assets", Status: "manual", Message: "图像观察",
		TopologyStatus: "partial", Evidence: []filingaudit.Evidence{{Kind: "image_location", Quote: "机房"}}}
	key := strings.Repeat("c", 64)
	saveBeforeRestart := func() {
		t.Helper()
		claim, err := service.claimFiling(ctx, filing)
		if err != nil {
			t.Fatal(err)
		}
		if err := claim.run.Save(ctx, key, filingaudit.BatchResult{Checks: []filingaudit.Result{check}}); err != nil {
			t.Fatal(err)
		}
		service.releaseStoppedReview(ctx, &claim.run)
	}
	saveBeforeRestart()
	for i := range 2 {
		if err := service.runOne(ctx, filing); err != nil {
			t.Fatal(err)
		}
		assertCheckpointResumeWait(t, service, filing, job.ID, i+1, 0)
	}

	check.TopologyStatus = "observed"
	check.Evidence[0].Kind = "image"
	check.Evidence[0].Quote = "机房内可见两台业务交换机"
	saveBeforeRestart()
	if err := service.runOne(ctx, filing); err != nil {
		t.Fatal(err)
	}
	assertCheckpointResumeWait(t, service, filing, job.ID, 3, 0)

	// 重启后直接保存同一观察不算新增结果。
	saveBeforeRestart()
	if err := service.runOne(ctx, filing); err != nil {
		t.Fatal(err)
	}
	assertCheckpointResumeWait(t, service, filing, job.ID, 4, 0)
	if err := service.runOne(ctx, filing); err != nil {
		t.Fatal(err)
	}
	result, err := service.Get(ctx, filing, job.ID)
	if err != nil || result.Status != "succeeded" || result.Source != "deepseek" ||
		result.Coverage == nil || result.Coverage.Status != "partial" {
		t.Fatalf("第三次无进展后应保留技术缺项和已核验的确定性字段：%+v，%v", result, err)
	}
}

// assertCheckpointResumeWait 用途 核对同批次等待、退避和尝试次数，并推进隔离数据库的等待时钟。
// 参数 t、service、filing、job 为测试、预审服务、备案和批次标识，attempt、expected 为领取序号及预期秒数，零表示只检查等待状态。
// 返回值 无。
func assertCheckpointResumeWait(t *testing.T, service *Service, filing, job string, attempt int, expected float64) {
	t.Helper()
	waiting, err := service.Get(t.Context(), filing, job)
	if err != nil || waiting.Status != "running" || waiting.Stage != "" ||
		waiting.StageStartedAt != nil || waiting.Fallback != errResumeTimedOutReview.Error() {
		t.Fatalf("第 %d 次领取超时应保留原批次等待续审：%+v，%v", attempt, waiting, err)
	}
	if expected > 0 {
		var delay float64
		err = service.pool.QueryRow(t.Context(), `SELECT extract(epoch FROM lease_until-statement_timestamp())
			FROM filing_prechecks WHERE id=$1`, job).Scan(&delay)
		if err != nil || delay < expected-3 || delay > expected {
			t.Fatalf("第 %d 次领取应等待约 %g 秒，实际 %g 秒：%v", attempt, expected, delay, err)
		}
	}
	tag, err := service.pool.Exec(t.Context(), `UPDATE filing_prechecks SET lease_until=now()-interval '1 second'
		WHERE id=$1 AND claim_token IS NULL AND attempt=0 AND lease_until>statement_timestamp()`, job)
	if err != nil || tag.RowsAffected() != 1 {
		t.Fatalf("续审应释放领取，保留等待期及崩溃次数：%v", err)
	}
}

// assertTimeoutPublishedEvidence 用途 核对发布结果同时保留已验模型证据与独立的确定性字段发现。
// 参数 t 为测试上下文，result 为从数据库读取的已终结批次。
// 返回值 无。
func assertTimeoutPublishedEvidence(t *testing.T, result Job) {
	t.Helper()
	var verified, local bool
	for _, check := range result.Checks {
		switch check.RuleID {
		case "assets":
			verified = check.Status == "pass" && slices.ContainsFunc(check.Evidence, func(ref filingaudit.Evidence) bool {
				return ref.AttachmentID == "report" && ref.Location == "第 2 段" && ref.Quote == "机房内设两台业务交换机"
			})
		case filingaudit.UnitInformationRuleID:
			local = check.Status == "fail" && slices.ContainsFunc(check.Evidence, func(ref filingaudit.Evidence) bool {
				return ref.AttachmentID == "form" && ref.Location == "第 1 段" &&
					strings.Contains(ref.Quote, "91330000000000000A")
			})
		}
	}
	if !verified || !local {
		t.Fatalf("部分结论应同时保留模型已验项与本地名录差异，实际 %+v", result.Checks)
	}
}
