package precheck

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"grade-business/internal/filingaudit"
	"grade-business/internal/filingpolicy"
	"grade-business/internal/httpx"
	"grade-business/internal/jobqueue"
)

var ErrNotFound = errors.New("precheck filing or job not found")
var errPrecheckInProgress = errors.New("existing precheck is already running")
var errPrecheckEnded = errors.New("precheck already ended")
var errResumeTimedOutReview = errors.New("备案审核超时，等待自动续审")
var errResumeTimedOutAIReview = errors.New("模型审核超时，需要自动续审")

const maxPrecheckAttempts = jobqueue.DefaultMaxAttempts
const modelTimeoutRetryDelay = 15 * time.Second
const maxAITimeoutsWithoutProgress = 3

var precheckQueue = jobqueue.Table{
	Name: "filing_prechecks", Key: "id", EnqueuedAt: "created_at", Partition: "filing_id",
}

var expirePrechecksSQL = precheckQueue.ExpireSQL(`,failure='处理超时，可以重新发起预审',
	finished_at=clock_timestamp(),progress_stage='',progress_started_at=NULL,progress_observed_at=NULL,
	resume_wait_started_at=NULL,resume_wait_duration_ms=` + settledResumeWaitSQL + `,
	stage_durations_ms=` + stageDurationsThroughSQL("progress_observed_at"))

var claimPrecheckSQL = precheckQueue.ClaimSQL(`,progress_stage='materials',
	progress_started_at=clock_timestamp(),progress_observed_at=clock_timestamp(),
	fallback_reason=CASE WHEN j.visual_recheck IS NULL THEN '' ELSE j.fallback_reason END,
	resume_wait_started_at=NULL,resume_wait_duration_ms=`+settledResumeWaitSQL+`,
	stage_durations_ms=`+stageDurationsThroughSQL("progress_observed_at")+` || `+firstQueueDurationSQL,
	`j.id::text,j.filing_id::text,j.revision,j.claim_token::text,j.materials,j.policy_rules,
	 j.policy_version,j.force_ai,j.stage_durations_ms,j.ai_timeouts_without_progress,j.visual_recheck,j.unit_fingerprint`)

const currentPrecheckClaim = `WHERE id=$1 AND claim_token=$2 AND ` + jobqueue.ActiveLeaseSQL

// 与人工复核采用相同的锁顺序，先锁备案，再核对规则和保存批次。
const filingIndustryCandidate = `SELECT true FROM filing_material_policy
	WHERE singleton AND version=$3 AND EXISTS (
		SELECT 1 FROM business_cases WHERE id=$1 AND kind='filing' AND material_revision=$2
		AND discarded_at IS NULL AND industry_type='' FOR NO KEY UPDATE
	) FOR SHARE`

type Material = filingpolicy.Material
type Snapshot struct {
	Revision  int64
	Materials []Material
}
type Source func(context.Context, string) (Snapshot, error)

// ContentSource 读取预审快照中已经登记的原件和所关联的单位。
type ContentSource func(context.Context, string, []Material) ([]filingaudit.Document, filingaudit.Unit, error)

// Assessor 为备案原件生成有出处的模型结论并描述当前配置。
type Assessor interface {
	Assess(context.Context, []filingaudit.Document, filingaudit.Unit) ([]filingaudit.Result, error)
	Profile() string
	Timeout() time.Duration
}

// batchAssessor 支持逐件结果和终审阶段的持久化回调。
type batchAssessor interface {
	AssessBatch(context.Context, []filingaudit.Document, filingaudit.Unit, filingaudit.BatchProgress) (filingaudit.BatchResult, error)
}

type Finding struct {
	RuleID       string `json:"ruleId"`
	Message      string `json:"message"`
	AttachmentID string `json:"attachmentId,omitempty"`
}
type Job struct {
	ID                   string                       `json:"id"`
	Status               string                       `json:"status"`
	Stale                bool                         `json:"stale"`
	Findings             []Finding                    `json:"findings,omitempty"`
	Checks               []filingaudit.Result         `json:"checks,omitempty"`
	Source               string                       `json:"checkSource,omitempty"`
	Fallback             string                       `json:"fallbackReason,omitempty"`
	Failure              string                       `json:"failure,omitempty"`
	Stage                string                       `json:"progressStage,omitempty"`
	StageDurationsMS     map[string]int64             `json:"stageDurationsMs,omitempty"`
	StageStartedAt       *time.Time                   `json:"stageStartedAt,omitempty"`
	CreatedAt            *time.Time                   `json:"createdAt,omitempty"`
	FinishedAt           *time.Time                   `json:"finishedAt,omitempty"`
	ObservedAt           *time.Time                   `json:"observedAt,omitempty"`
	ResumeWaitStartedAt  *time.Time                   `json:"resumeWaitStartedAt,omitempty"`
	ResumeWaitDurationMS *int64                       `json:"resumeWaitDurationMs,omitempty"`
	Advice               *Recommendation              `json:"recommendation,omitempty"`
	MaterialReviews      []filingaudit.MaterialReview `json:"materialReviews,omitempty"`
	MaterialReviewTotal  int                          `json:"materialReviewTotal,omitempty"`
	Coverage             *filingaudit.Coverage        `json:"coverage,omitempty"`
	Issues               []filingaudit.Issue          `json:"-"`
	IndustryType         string                       `json:"industryType,omitempty"`
}
type Service struct {
	pool          *pgxpool.Pool
	source        Source
	content       ContentSource
	unit          func(context.Context, string) (filingaudit.Unit, error)
	assessor      Assessor
	cancellations sync.Map
}

// New 创建负责持久化备案预审任务的服务。
// 参数 pool、source 为业务库和材料快照，content 可提供实际材料正文。
// 返回值 可注册业务接口和运行异步任务的预审服务。
func New(pool *pgxpool.Pool, source Source, content ...ContentSource) *Service {
	service := &Service{pool: pool, source: source}
	if len(content) > 0 {
		service.content = content[0]
	}
	return service
}

// WithAssessor 在启动后台任务前选择实际模型接口。
// 参数 assessor 为配置好的模型实现。
// 返回值 无。
func (s *Service) WithAssessor(assessor Assessor) { s.assessor = assessor }

// WithUnitSource 用途 在运行任务和读取结果时检查当前备案的单位名录。
// 参数 source 为不读取原件、只查询当前名录事实的函数。
// 返回值 无。
func (s *Service) WithUnitSource(source func(context.Context, string) (filingaudit.Unit, error)) {
	s.unit = source
}

// profile 用途 返回结果应使用的模型或本地规则版本。
// 参数 无。
// 返回值 可判断历史结果是否仍可复用的版本标识。
func (s *Service) profile() string {
	if s.assessor != nil {
		return s.assessor.Profile()
	}
	if s.content != nil {
		return "local-rules-v10"
	}
	return ""
}

// Register 注册预审创建、图像补审、结束和结果查询接口。
// 参数 mux 为业务路由表。
// 返回值 无。
func (s *Service) Register(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/v1/filings/{id}/prechecks", s.startHTTP)
	mux.HandleFunc("POST /api/v1/filings/{id}/prechecks/{jobId}/cancel", s.cancelHTTP)
	mux.HandleFunc("POST /api/v1/filings/{id}/prechecks/{jobId}/visual-recheck", s.visualRecheckHTTP)
	mux.HandleFunc("GET /api/v1/filings/{id}/prechecks/{jobId}", s.getHTTP)
}

// Start 将指定备案的当前材料版本提交到预审队列。
// 参数 ctx 控制读写，id 为备案标识。
// 返回值 对应版本的任务或备案、数据库错误。
func (s *Service) Start(ctx context.Context, id string) (Job, error) {
	return s.start(ctx, id, false)
}

// start 用途 按当前材料与政策快照排队，按需开启显式重审。
// 参数 ctx、id 为操作上下文和备案标识，force 表示跳过旧批次的 AI 结果。
// 返回值 对应版本的任务，或读取与保存错误。
func (s *Service) start(ctx context.Context, id string, force bool) (Job, error) {
	snapshot, err := s.source(ctx, id)
	if err != nil {
		return Job{}, err
	}
	if snapshot.Materials == nil {
		snapshot.Materials = []Material{}
	}
	policy, err := filingpolicy.Load(ctx, s.pool, false)
	if err != nil {
		return Job{}, err
	}
	return s.startBatch(ctx, id, snapshot, policy, force)
}

// Get 用途 读取指定备案的一条预审任务、数据库观测时刻并核对当前材料版本。
// 参数 ctx 控制读写，id 为备案标识，jobID 为空时查最新任务。
// 返回值 任务公开状态及审核结果，或不存在和查询错误。
func (s *Service) Get(ctx context.Context, id, jobID string) (Job, error) {
	snapshot, err := s.source(ctx, id)
	if err != nil {
		return Job{}, err
	}
	var wanted any
	if jobID != "" {
		var parsed pgtype.UUID
		if len(jobID) != 36 || parsed.Scan(jobID) != nil || !parsed.Valid {
			return Job{}, ErrNotFound
		}
		wanted = jobID
	}
	var job Job
	var unitKey string
	err = s.pool.QueryRow(ctx, `SELECT id::text,CASE WHEN cancelled_at IS NOT NULL THEN 'cancelled' ELSE status END,
 revision<>$2 OR policy_version<>(SELECT version FROM filing_material_policy WHERE singleton) OR check_profile<>$4,
 findings,check_results,check_source,fallback_reason,failure,
 CASE WHEN waiting_since IS NULL THEN progress_stage ELSE '' END,material_reviews,material_review_total,
 unit_fingerprint,stage_durations_ms,
 CASE WHEN status='queued' THEN created_at
      WHEN status='running' AND waiting_since IS NULL THEN progress_started_at END,
 audit_coverage,audit_issues,industry_type,created_at,COALESCE(finished_at,cancelled_at),
 statement_timestamp(),waiting_since,resume_wait_duration_ms
 FROM (
   SELECT `+readBatchFields+`,progress_started_at, `+resumeWaitStartSQL+` AS waiting_since
   FROM filing_prechecks WHERE filing_id=$1
   UNION ALL
   SELECT `+readBatchFields+`,NULL::timestamptz,NULL::timestamptz FROM filing_precheck_history WHERE filing_id=$1
 ) AS batches
 WHERE filing_id=$1 AND ($3::uuid IS NULL OR id=$3::uuid) ORDER BY created_at DESC,id DESC LIMIT 1`,
		id, snapshot.Revision, wanted, s.profile()).
		Scan(&job.ID, &job.Status, &job.Stale, &job.Findings, &job.Checks,
			&job.Source, &job.Fallback, &job.Failure, &job.Stage, &job.MaterialReviews, &job.MaterialReviewTotal,
			&unitKey, &job.StageDurationsMS, &job.StageStartedAt, &job.Coverage, &job.Issues, &job.IndustryType,
			&job.CreatedAt, &job.FinishedAt, &job.ObservedAt, &job.ResumeWaitStartedAt, &job.ResumeWaitDurationMS)
	if errors.Is(err, pgx.ErrNoRows) {
		err = ErrNotFound
	}
	if err == nil && !job.Stale && s.unit != nil && job.Status == "succeeded" {
		job.Stale, err = s.unitChanged(ctx, id, unitKey, job.Source)
	}
	return job, err
}

// unitChanged 用途 判断保存结果对应的审核名录是否仍有效。
// 参数 ctx、id、key、source 为查询上下文、备案、已保存名录指纹和结论来源。
// 返回值 审核名录是否过时及查询错误。
func (s *Service) unitChanged(ctx context.Context, id, key, source string) (bool, error) {
	if key == "" {
		return source == "deepseek", nil
	}
	unit, err := s.unit(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return true, nil
	}
	return unitFingerprint(unit) != key, err
}

// startHTTP 用途 受理空请求体的业务预审动作及可选的显式重审。
// 参数 w 和 r 是响应和携带备案标识的请求。
// 返回值 无。
func (s *Service) startHTTP(w http.ResponseWriter, r *http.Request) {
	if r.ContentLength != 0 {
		httpx.Error(w, 400, "invalid_input", "发起预审无需额外字段")
		return
	}
	var force bool
	if values, ok := r.URL.Query()["force"]; ok {
		if len(values) != 1 || (values[0] != "true" && values[0] != "false") {
			httpx.Error(w, 400, "invalid_input", "force 必须是 true 或 false")
			return
		}
		force = values[0] == "true"
	}
	job, err := s.start(r.Context(), r.PathValue("id"), force)
	reply(w, 202, job, err)
}

// getHTTP 返回可用于页面轮询的精简预审数据。
// 参数 w 和 r 是响应和携带备案及任务标识的请求。
// 返回值 无。
func (s *Service) getHTTP(w http.ResponseWriter, r *http.Request) {
	jobID := r.PathValue("jobId")
	if jobID == "latest" {
		jobID = ""
	}
	job, err := s.Get(r.Context(), r.PathValue("id"), jobID)
	reply(w, 200, job, err)
}

// reply 输出任务公开状态或短错误提示。
// 参数 w 为响应对象，status 为成功状态，job 和 err 是查询结果。
// 返回值 无。
func reply(w http.ResponseWriter, status int, job Job, err error) {
	if errors.Is(err, errPrecheckEnded) {
		httpx.Error(w, http.StatusConflict, "precheck_already_ended", "本次预审已结束，请查看最新状态")
		return
	}
	if errors.Is(err, errPrecheckInProgress) {
		httpx.Error(w, http.StatusConflict, "precheck_in_progress", "普通预审正在执行，完成后可发起强制重审")
		return
	}
	if errors.Is(err, ErrNotFound) {
		httpx.Error(w, 404, "not_found", "未找到该备案预审任务")
		return
	}
	if err != nil {
		httpx.Error(w, 500, "internal_error", "暂时无法读取或提交预审任务")
		return
	}
	if job.Status == "succeeded" && job.Coverage == nil {
		job.Coverage = &filingaudit.Coverage{Status: "unknown"}
	}
	job.Advice = recommendReview(job)
	httpx.JSON(w, status, job)
}

// runOne 用途 领取和处理指定备案的一个批次，单独跟踪其取消及租约。
// 参数 serviceCtx 用于关停后台处理，filing 为已调度的备案标识。
// 返回值 领取或处理失败的原因，无待办或已成功则为空。
func (s *Service) runOne(serviceCtx context.Context, filing string) error {
	claimed, err := s.claimFiling(serviceCtx, filing)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	run := &claimed.run
	if s.assessor != nil {
		run.modelStoreTimings = new([modelStoreOperationCount]modelStoreTiming)
		defer run.logModelStoreTiming(serviceCtx)
	}
	materials, rules, durations := claimed.materials, claimed.rules, claimed.durations
	ctx, cancel := context.WithCancel(serviceCtx)
	signal := &cancellationSignal{cancel: cancel}
	s.cancellations.Store(run.job, signal)
	done := make(chan struct{})
	go func() {
		defer close(done)
		s.watchClaim(ctx, run, cancel)
	}()
	defer func() {
		cancel()
		<-done
		s.cancellations.CompareAndDelete(run.job, signal)
		if serviceCtx.Err() != nil {
			s.releaseStoppedReview(serviceCtx, run)
		}
	}()
	run.summaryElapsed = time.Duration(durations[filingaudit.SummarizingReview]) * time.Millisecond
	phase, started := "materials", time.Now()
	recordProgress := func(stage string, reviews []filingaudit.MaterialReview, total int) error {
		if stage != phase {
			now := time.Now()
			durations[phase] += now.Sub(started).Milliseconds()
			phase, started = stage, now
		}
		return s.advanceProgress(ctx, run.job, run.claim, stage, reviews, total, run.lease, durations)
	}
	var result contentResult
	if claimed.visual != nil {
		result, err = s.checkVisualRecheck(ctx, &claimed, recordProgress)
	} else {
		result, err = s.checkContents(ctx, run.filing, run.revision, materials, run, recordProgress)
	}
	aiTimeout := errors.Is(err, errResumeTimedOutAIReview)
	if aiTimeout || errors.Is(err, errResumeTimedOutReview) {
		durations[phase] += time.Since(started).Milliseconds()
		return s.scheduleTimedOutReview(ctx, run, durations, aiTimeout)
	}
	if err != nil {
		return err
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	durations[phase] += time.Since(started).Milliseconds()
	if err := s.completePrecheck(ctx, run, evaluateWithPolicy(materials, rules), result, durations); err != nil {
		return err
	}
	if s.assessor != nil && result.source != "" {
		run.logModelUsageSummary(ctx)
	}
	return nil
}

// completePrecheck 用途 保存审核结果和终态时间，在同一事务中首次写入已核实的备案行业。
// 参数 ctx、run 为上下文和领取凭据，findings、result、durations 为规则发现、审核结论和阶段耗时。
// 返回值 保存批次或备案行业时的数据库错误，领取已失效时为空。
func (s *Service) completePrecheck(ctx context.Context, run *aiExecution, findings []Finding,
	result contentResult, durations map[string]int64,
) error {
	status := "succeeded"
	if result.failure != "" {
		status = "failed"
	}
	query := `UPDATE filing_prechecks SET status=$3,finished_at=clock_timestamp(),findings=$4,
		check_results=$5,check_source=$6,check_profile=$7,failure=$8,fallback_reason=$9,unit_fingerprint=$10,
		stage_durations_ms=$11,audit_coverage=$12,audit_issues=$13,industry_type=$14,
		lease_until=NULL,claim_token=NULL,progress_stage='',progress_started_at=NULL,progress_observed_at=NULL
		` + currentPrecheckClaim
	args := []any{run.job, run.claim, status, findings, result.checks, result.source,
		s.profile(), result.failure, result.fallback, run.unitKey, durations, result.coverage,
		result.issues, result.industryType}

	industry := strings.TrimSpace(result.industryType)
	if status != "succeeded" || result.source != "deepseek" || industry == "" || industry == "待核实" {
		_, err := s.pool.Exec(ctx, query, args...)
		return err
	}
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var eligible bool
		err := tx.QueryRow(ctx, filingIndustryCandidate, run.filing, run.revision, run.policy).Scan(&eligible)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		tag, err := tx.Exec(ctx, query, args...)
		if err != nil || !eligible || tag.RowsAffected() == 0 {
			return err
		}
		_, err = tx.Exec(ctx, `UPDATE business_cases SET industry_type=$2 WHERE id=$1 AND industry_type=''`,
			run.filing, industry)
		return err
	})
}

// scheduleTimedOutReview 用途 保留超时批次进度，单独累计没有新证据的模型超时。
// 参数 ctx、run、durations 为后台生命周期、当前领取凭据及阶段耗时，aiTimeout 表示模型超时。
// 返回值 更新失败时返回数据库错误。
func (s *Service) scheduleTimedOutReview(ctx context.Context, run *aiExecution,
	durations map[string]int64, aiTimeout bool,
) error {
	// 主动续审已经安全移交进度，只有未能移交的领取才消耗队列尝试次数。
	_, err := s.pool.Exec(ctx, `UPDATE filing_prechecks SET attempt=GREATEST(0,attempt-1),
		claim_token=NULL,progress_stage='',progress_started_at=NULL,
		progress_observed_at=NULL,stage_durations_ms=$4,fallback_reason=$5,
		resume_wait_started_at=clock_timestamp(),lease_until=clock_timestamp()+$3::integer*
			(1 << CASE WHEN $6::boolean THEN 0 ELSE LEAST(timeout_retry_streak,3) END)*interval '1 second',
		timeout_retry_streak=CASE WHEN $6::boolean THEN 1 ELSE LEAST(timeout_retry_streak+1,4) END,
		ai_timeouts_without_progress=ai_timeouts_without_progress+
			CASE WHEN $7::boolean AND NOT $6::boolean THEN 1 ELSE 0 END
		`+currentPrecheckClaim,
		run.job, run.claim, int(modelTimeoutRetryDelay.Seconds()), durations, errResumeTimedOutReview.Error(),
		run.savedRuleProgress, aiTimeout)
	return err
}

// advanceProgress 写入当前领取者的阶段和逐件结果并续租。
// 参数 ctx、id、claim、stage 分别为执行上下文、批次、领取凭据、阶段，
// reviews、total、lease、durations 分别为逐件记录、总数、租期和已结束阶段的耗时。
// 返回值 阶段、已累计耗时和观测写入错误，或租约失效错误。
func (s *Service) advanceProgress(ctx context.Context, id, claim, stage string,
	reviews []filingaudit.MaterialReview, total int, lease time.Duration, durations map[string]int64,
) error {
	if reviews == nil {
		reviews = []filingaudit.MaterialReview{}
	}
	tag, err := s.pool.Exec(ctx, `UPDATE filing_prechecks SET progress_stage=$3,
		progress_started_at=CASE WHEN progress_stage=$3 AND progress_started_at IS NOT NULL
			THEN progress_started_at ELSE statement_timestamp() END,
		progress_observed_at=statement_timestamp(),
		material_reviews=CASE WHEN $5>0 AND $3='deepseek' AND material_review_total=$5
			AND jsonb_array_length(material_reviews)=jsonb_array_length($4::jsonb)
			THEN (SELECT COALESCE(jsonb_agg(
				CASE WHEN old.item->>'attachmentId'=incoming.item->>'attachmentId'
					AND old.item->>'fileName'=incoming.item->>'fileName' AND old.item->>'status'='reviewed'
					AND (old.item->>'scopeId') IS NOT DISTINCT FROM (incoming.item->>'scopeId')
					AND incoming.item->>'status' IN ('pending','reviewing','retrying')
					THEN old.item ELSE incoming.item END ORDER BY incoming.ord), '[]'::jsonb)
				FROM jsonb_array_elements($4::jsonb) WITH ORDINALITY AS incoming(item,ord)
				LEFT JOIN jsonb_array_elements(material_reviews) WITH ORDINALITY AS old(item,ord)
				ON old.ord=incoming.ord)
			WHEN $5>0 THEN $4::jsonb ELSE material_reviews END,
		material_review_total=CASE WHEN $5>0 THEN $5 ELSE material_review_total END,
		stage_durations_ms=$7,lease_until=clock_timestamp()+$6::integer*interval '1 second'
		`+currentPrecheckClaim,
		id, claim, stage, reviews, total, int(lease.Seconds()), durations)
	if err == nil && tag.RowsAffected() == 0 {
		return errors.New("备案预审任务租约已失效")
	}
	return err
}

type contentResult struct {
	checks                    []filingaudit.Result
	source, fallback, failure string
	coverage                  *filingaudit.Coverage
	issues                    []filingaudit.Issue
	industryType              string
}

// checkContents 用途 先发起模型审核，在发布完整、部分或兜底结果前执行本地规则。
// 参数 ctx、id、revision、materials 为执行上下文、备案、版本和快照，
// run 记录本次领取，progress 记录阶段。
// 返回值 内容结论、AI 核对的行业、回退或失败原因，以及任务状态更新错误。
func (s *Service) checkContents(ctx context.Context, id string, revision int64,
	materials []Material, run *aiExecution, progress filingaudit.BatchProgress,
) (result contentResult, resultErr error) {
	defer func() {
		if recover() != nil {
			slog.Error("备案材料预审发生内部异常", "filingId", id, "revision", revision)
			result = contentResult{checks: []filingaudit.Result{}, failure: "材料正文暂时无法检查，请重新发起预审。"}
			resultErr = nil
		}
	}()
	result = contentResult{checks: []filingaudit.Result{}}
	if s.content == nil {
		return result, nil
	}
	deadline, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	current, err := s.source(deadline, id)
	if errors.Is(err, ErrNotFound) || (err == nil && current.Revision != revision) {
		return result, nil
	}
	if err != nil {
		if canResumeReview(ctx, err, run) {
			return result, errResumeTimedOutReview
		}
		result.failure = "材料版本暂时无法读取，请重新发起预审。"
		return result, nil
	}
	docs, unit, err := s.content(deadline, id, materials)
	if err != nil {
		if canResumeReview(ctx, err, run) {
			return result, errResumeTimedOutReview
		}
		result.failure = "材料正文暂时无法检查，请重新发起预审。"
		return result, nil
	}
	docs = filingaudit.FilingReviewMaterials(docs)
	var batch filingaudit.BatchResult
	var complete bool
	coverageDocs := includeUnreadableMaterials(docs, materials)
	subcheckPlan := filingaudit.PlanAuditSubchecks(coverageDocs, unit)
	// 保留读取完成时的北京时间，模型审核跨零点时仍按同一日期核对本地规则。
	asOf := time.Now().In(time.FixedZone("UTC+8", 8*60*60))
	defer func() {
		if resultErr != nil || result.source == "" || result.failure != "" {
			return
		}
		missingTitles, err := s.applyContentFallback(&result, batch, complete, docs, unit, asOf, progress)
		if err != nil {
			resultErr = err
			return
		}
		// 本机原件证据只在发布时补入，避免进入模型请求和检查点。
		filingaudit.AppendLocalTopologyEvidence(result.checks, docs)
		subcheckPlan = append(subcheckPlan, filingaudit.PlanInterconnectionSubchecks(coverageDocs, batch.TopologyObservations)...)
		filingaudit.ApplyProvenDateSubchecks(result.checks, subcheckPlan, docs)
		filingaudit.PublishVerifiedPersonnel(result.checks, docs)
		filingaudit.ApplyProvenFieldSubchecks(result.checks, subcheckPlan)
		var modelIndustry string
		if result.source == "deepseek" {
			modelIndustry = batch.IndustryType
		}
		industry := filingaudit.AttachFilingIndustry(result.checks, docs, modelIndustry)
		if result.source == "deepseek" {
			result.industryType = industry
		}
		batch.SubcheckPlan = subcheckPlan
		result.coverage = filingaudit.AuditCoverage(coverageDocs, batch,
			result.checks, complete && result.source == "deepseek")
		if len(missingTitles) != 0 {
			result.coverage.Add(filingaudit.Document{}, "审核规则", "AI 未完成规则核验："+strings.Join(missingTitles, "、"))
		}
		result.issues = filingaudit.AuditIssues(result.checks, result.coverage)
		filingaudit.AttachWordEvidenceAnchors(docs, result.checks, result.coverage, result.issues)
	}()
	if run != nil {
		run.unit, run.unitKey = unit, unitFingerprint(unit)
	}
	if s.assessor != nil {
		var modelErr, progressErr error
		batch, modelErr, progressErr = s.assessContents(ctx, docs, materials, unit, run, progress)
		if errors.Is(progressErr, errAIInputSuperseded) || errors.Is(modelErr, errAIInputSuperseded) {
			return result, nil
		}
		if progressErr != nil {
			return result, progressErr
		}
		if ctx.Err() != nil {
			return result, ctx.Err()
		}
		if modelErr == nil {
			complete = true
			return contentResult{checks: batch.Checks, source: "deepseek"}, nil
		}
		if !errors.Is(modelErr, filingaudit.ErrModelBatchBudget) && canResumeReview(ctx, modelErr, run) {
			return finishTimedOutModelReview(ctx, run, batch)
		}
		if errors.Is(modelErr, filingaudit.ErrReviewCheckpoint) {
			return result, modelErr
		}
		if errors.Is(modelErr, filingaudit.ErrModelBatchBudget) {
			if batch.Coverage == nil {
				batch.Coverage = &filingaudit.Coverage{Status: "complete"}
			}
			batch.Coverage.Add(filingaudit.Document{}, "模型请求预算", "已达到整案模型预算，未执行的核验项待复核")
			return contentResult{checks: batch.Checks, source: "deepseek",
				fallback: "已达到整案模型预算，保留已核验结果。请复核未完成项。"}, nil
		}
		if errors.Is(modelErr, filingaudit.ErrSummaryIncomplete) {
			fallback := "AI 审核未全部完成，已保留完成的分组与前序审核结论。请复核未完成项。"
			if errors.Is(modelErr, filingaudit.ErrSummaryBudgetExhausted) {
				fallback = "汇总终审达到累计时间上限，已保留核验结果。请复核未完成项。"
			}
			return contentResult{checks: batch.Checks, source: "deepseek",
				fallback: fallback}, nil
		}
		switch {
		case errors.Is(modelErr, filingaudit.ErrNoReviewMaterials):
			result.fallback = "本批次没有可供 AI 审核的备案材料。"
		case errors.Is(modelErr, filingaudit.ErrNoEvidence):
			result.fallback = "有材料缺少可核对的原件依据。"
		default:
			reason := filingaudit.ModelFailureMessage(modelErr)
			if reason == "" {
				reason = "AI 未完成逐件审核或终审"
			}
			slog.Warn("DeepSeek 备案预审调用未完成", "reason", reason)
			result.fallback = strings.TrimRight(reason, "。") + "。"
		}
	}
	result.checks, result.source = batch.Checks, "local_rules"
	return result, nil
}

// applyContentFallback 用途 发布模型已核结果，对其余规则按需执行本地正文审核。
// 参数 result、batch 为待发布及模型结果，complete 表示模型流程正常完成，
// docs、unit、asOf 为原件、名录和读取日期，progress 为阶段记录回调。
// 返回值 仍缺 AI 结论的规则标题，或阶段记录失败的原因。
func (s *Service) applyContentFallback(result *contentResult, batch filingaudit.BatchResult,
	complete bool, docs []filingaudit.Document, unit filingaudit.Unit, asOf time.Time,
	progress filingaudit.BatchProgress,
) ([]string, error) {
	missing, hasEvidence := filingaudit.ModelFallbackScope(result.checks)
	catalog := filingaudit.Rules()
	if hasEvidence || complete && (len(missing) < len(catalog) || batch.IndustryType != "") {
		result.source = "deepseek"
	} else {
		result.source, result.checks, missing = "local_rules", nil, catalog
	}
	if len(missing) == 0 {
		return nil, nil
	}
	stage := "local_rules"
	var titles []string
	if s.assessor != nil {
		stage = "fallback"
		result.fallback = strings.TrimSpace(result.fallback + " 已使用本地规则补查未核验项。")
		for _, rule := range missing {
			titles = append(titles, rule.Title)
		}
	}
	if err := progress(stage, batch.Materials, len(batch.Materials)); err != nil {
		return nil, err
	}
	result.checks = filingaudit.EvaluateLocalFallback(result.checks, missing, docs, unit, asOf)
	return titles, nil
}

// canResumeReview 用途 判断当前批次超时后能否自动重新领取。
// 参数 ctx、err、run 为后台生命周期、实际超时错误及可持久化的领取记录。
// 返回值 同一批次可安全移交时为真。
func canResumeReview(ctx context.Context, err error, run *aiExecution) bool {
	return run != nil && ctx.Err() == nil && filingaudit.IsReviewTimeout(err)
}

// finishTimedOutModelReview 用途 决定模型超时后续审或发布可核验的兜底结果。
// 参数 ctx 为当前任务上下文，run 为有效领取，batch 为模型已返回的审核结果。
// 返回值 可发布的部分结果及续审、版本或存储错误。
func finishTimedOutModelReview(ctx context.Context, run *aiExecution,
	batch filingaudit.BatchResult,
) (contentResult, error) {
	empty := contentResult{checks: []filingaudit.Result{}}
	// 模型批次截止时中断的检查点操作也属于该次模型超时。
	if run.err != nil && !errors.Is(run.err, context.DeadlineExceeded) {
		return empty, errResumeTimedOutReview
	}
	if run.aiTimeoutsWithoutProgress < maxAITimeoutsWithoutProgress-1 {
		return empty, errResumeTimedOutAIReview
	}
	if err := run.BeforeRequest(ctx); err != nil {
		if errors.Is(err, errAIInputSuperseded) {
			return empty, nil
		}
		return empty, err
	}

	return contentResult{checks: batch.Checks, source: "deepseek",
		fallback: "AI 连续超时且未新增核验结果。请复核未完成项。"}, nil
}

// evaluateWithPolicy 用途 核对直传文档，或按已锁定版本检查其他备案的基础和附加规则。
// 参数 materials 为任务附件快照，rules 为发起预审时的附加规则。
// 返回值 携带真实附件标识的核对结果。
func evaluateWithPolicy(materials []Material, rules []filingpolicy.Rule) []Finding {
	direct := filingpolicy.Rule{Kind: filingpolicy.DirectDocumentKind, Label: filingpolicy.DirectDocumentLabel}
	if document, present := filingpolicy.Match(direct, materials); present {
		return []Finding{{RuleID: direct.Kind + ".present", Message: "已上传" + direct.Label, AttachmentID: document.ID}}
	}
	findings := evaluate(materials)
	for i, rule := range rules {
		id := "configured." + strconv.Itoa(i+1)
		material, matched := filingpolicy.Match(rule, materials)
		if !matched || material.ID == "" {
			findings = append(findings, Finding{RuleID: id + ".missing", Message: "缺少" + rule.Label})
		} else {
			findings = append(findings, Finding{RuleID: id + ".present", Message: "已上传" + rule.Label, AttachmentID: material.ID})
		}
	}
	return findings
}

// evaluate 核对当前材料快照的必要单件或已验证备案包。
// 参数 materials 是备案发起预审时已经保存的材料证据。
// 返回值 规则命中与真实附件引用。
func evaluate(materials []Material) []Finding {
	rules := filingpolicy.InitialRules()
	results := make([]Finding, 0, len(rules))
	for _, rule := range rules {
		result := Finding{RuleID: rule.Kind + ".missing", Message: "缺少" + rule.Label}
		if material, matched := filingpolicy.Match(rule, materials); matched {
			result = Finding{RuleID: rule.Kind + ".present", Message: "已上传" + rule.Label, AttachmentID: material.ID}
		}
		results = append(results, result)
	}
	return results
}
