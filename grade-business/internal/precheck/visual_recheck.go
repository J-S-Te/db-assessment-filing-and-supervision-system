package precheck

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"grade-business/internal/filingaudit"
	"grade-business/internal/httpx"
)

var errVisualRecheckConflict = errors.New("当前预审批次或图像缺口已变化，请刷新后再试")
var errVisualRecheckDisabled = errors.New("当前未启用图像补审")

const visualRecheckNoEvidence = "此次图像补审仍未取得可复核的原图依据，已保留前序结论和待核范围。"
const visualRecheckUnreadable = "暂时无法读取该图的原件，已保留前序审核结果。"
const visualRecheckNoComparison = "已补齐此处图像观察，未能独立复算的资产图文事项沿用前序待核结论。"

type visualRecheck struct {
	BaseJobID string                          `json:"baseJobId"`
	Target    filingaudit.VisualRecheckTarget `json:"target"`
}

type visualGapAssessor interface {
	RecheckVisualGap(context.Context, []filingaudit.Document, filingaudit.Unit,
		filingaudit.VisualRecheckTarget, string, filingaudit.ReviewCheckpoints) (filingaudit.VisualRecheckResult, error)
}

// visualRecheckHTTP 用途 接收监管端选择的单个批准拓扑缺口，排队后沿用标准状态查询。
// 参数 w、r 为响应及包含备案、父批次和目标位置的请求。
// 返回值 无；无资格或失效的目标返回可理解的业务错误。
func (s *Service) visualRecheckHTTP(w http.ResponseWriter, r *http.Request) {
	var target filingaudit.VisualRecheckTarget
	if err := httpx.Decode(w, r, &target); err != nil || !validVisualRecheckTarget(target) {
		httpx.Error(w, 400, "invalid_input", "请选择原预审记录中的一个拓扑图裁切位置")
		return
	}
	job, err := s.startVisualRecheck(r.Context(), r.PathValue("id"), r.PathValue("jobId"), target)
	switch {
	case errors.Is(err, errPrecheckInProgress):
		httpx.Error(w, 409, "precheck_in_progress", "该备案已有预审任务，完成后可复核图像")
	case errors.Is(err, errVisualRecheckConflict):
		httpx.Error(w, 409, "visual_recheck_conflict", errVisualRecheckConflict.Error())
	case errors.Is(err, errVisualRecheckDisabled):
		httpx.Error(w, 409, "visual_recheck_disabled", errVisualRecheckDisabled.Error())
	default:
		reply(w, 202, job, err)
	}
}

// validVisualRecheckTarget 用途 限制外部请求为真实附件标识和有界的精确位置。
// 参数 target 为客户端提交的定位信息，最终归属还须按原批次和原件核对。
// 返回值 基础格式正确时为真。
func validVisualRecheckTarget(target filingaudit.VisualRecheckTarget) bool {
	var attachment pgtype.UUID
	return len(target.AttachmentID) == 36 && attachment.Scan(target.AttachmentID) == nil &&
		attachment.Valid && len(target.FileName) <= 2048 && len(target.Location) <= 2048 &&
		len(target.ScopeID) <= 128 && strings.Contains(target.Location, " · assets 图像区域 (")
}

// startVisualRecheck 用途 对同一备案锁定最新批次并归档，创建继承原结论的单图队列项。
// 参数 ctx、filing、jobID、target 为用户范围内的备案、父批次及精确缺口。
// 返回值 新建或已受理的同一子批次，或材料、权限、批次冲突错误。
func (s *Service) startVisualRecheck(ctx context.Context, filing, jobID string,
	target filingaudit.VisualRecheckTarget,
) (Job, error) {
	if _, ok := s.assessor.(visualGapAssessor); !ok || s.content == nil {
		return Job{}, errVisualRecheckDisabled
	}
	parent, err := s.Get(ctx, filing, jobID)
	if err != nil {
		return Job{}, err
	}
	if parent.Status != "succeeded" || parent.Source != "deepseek" || parent.Stale ||
		parent.Coverage == nil || !slices.ContainsFunc(parent.Coverage.Gaps, target.MatchesGap) {
		return Job{}, errVisualRecheckConflict
	}
	if slices.ContainsFunc(parent.Coverage.Gaps, func(gap filingaudit.CoverageGap) bool {
		return target.MatchesGap(gap) && gap.VisualRecheck == ""
	}) {
		if err := s.validateLegacyVisualGap(ctx, filing, target); err != nil {
			return Job{}, err
		}
	}
	recheck := visualRecheck{BaseJobID: parent.ID, Target: target}
	var child string
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(`+filingLockKey+`)`, filing); err != nil {
			return err
		}
		var err error
		child, err = lockAndQueueVisualRecheck(ctx, tx, filing, recheck, s.profile())
		if err != nil {
			return err
		}
		return notifyQueueOnCommit(ctx, tx, "review")
	})
	if err != nil {
		return Job{}, err
	}
	s.notifyReview()
	return s.Get(ctx, filing, child)
}

// validateLegacyVisualGap 用途 为无图像类型字段的旧批次确认实际属于批准拓扑范围。
// 参数 ctx、filing、target 为权限上下文、备案标识和旧批次选择的准确缺口。
// 返回值 附件读取失败或位置不可补审时的错误。
func (s *Service) validateLegacyVisualGap(ctx context.Context, filing string,
	target filingaudit.VisualRecheckTarget,
) error {
	readCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	snapshot, err := s.source(readCtx, filing)
	if err != nil {
		return err
	}
	index := slices.IndexFunc(snapshot.Materials, func(item Material) bool { return item.ID == target.AttachmentID })
	if index < 0 {
		return errVisualRecheckConflict
	}
	docs, _, err := s.content(readCtx, filing, snapshot.Materials[index:index+1])
	if err != nil {
		return err
	}
	if !filingaudit.HasApprovedVisualRecheckTarget(docs, target) {
		return errVisualRecheckConflict
	}
	return nil
}

// lockAndQueueVisualRecheck 用途 在备案锁下保证只有当前同版本批次可衍生补审。
// 参数 ctx、tx、filing、plan、profile 为事务、备案、目标和当前配置。
// 返回值 子批次标识，若其他任务在途或原批次已失效则返回冲突。
func lockAndQueueVisualRecheck(ctx context.Context, tx pgx.Tx, filing string, plan visualRecheck,
	profile string,
) (string, error) {
	var revision, policy int64
	// 文档复核也先锁备案再锁批次，避免复制人工记录时倒序等待其外键。
	err := tx.QueryRow(ctx, `SELECT material_revision FROM business_cases
		WHERE id=$1 AND kind='filing' AND discarded_at IS NULL FOR NO KEY UPDATE`, filing).Scan(&revision)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", errVisualRecheckConflict
	}
	if err != nil {
		return "", err
	}
	if err := tx.QueryRow(ctx, `SELECT version FROM filing_material_policy WHERE singleton FOR SHARE`).Scan(&policy); err != nil {
		return "", err
	}
	var latest, status string
	var inDate bool
	var active *visualRecheck
	err = tx.QueryRow(ctx, `SELECT id::text,status,visual_recheck,
		revision=$3 AND check_profile=$2 AND policy_version=$4
		FROM filing_prechecks WHERE filing_id=$1
		ORDER BY created_at DESC,id DESC LIMIT 1 FOR UPDATE`, filing, profile, revision, policy).
		Scan(&latest, &status, &active, &inDate)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", errVisualRecheckConflict
	}
	if err != nil {
		return "", err
	}
	if status == "queued" || status == "running" {
		if inDate && active != nil && *active == plan {
			return latest, nil
		}
		return "", errPrecheckInProgress
	}
	if latest != plan.BaseJobID || status != "succeeded" || !inDate {
		return "", errVisualRecheckConflict
	}
	var otherActive bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM filing_prechecks
		WHERE filing_id=$1 AND status IN ('queued','running'))`, filing).Scan(&otherActive); err != nil {
		return "", err
	}
	if otherActive {
		return "", errPrecheckInProgress
	}
	if err := archiveBatch(ctx, tx, latest); err != nil {
		return "", err
	}
	var child string
	err = tx.QueryRow(ctx, `INSERT INTO filing_prechecks
		(filing_id,revision,materials,policy_version,policy_rules,check_profile,findings,check_results,
		check_source,fallback_reason,unit_fingerprint,material_reviews,material_review_total,
		audit_coverage,audit_issues,industry_type,visual_recheck,authorized_by,authorized_at)
		SELECT filing_id,revision,materials,policy_version,policy_rules,check_profile,findings,check_results,
		check_source,fallback_reason,unit_fingerprint,material_reviews,material_review_total,
		audit_coverage,audit_issues,industry_type,$2,authorized_by,authorized_at
		FROM filing_precheck_history WHERE id=$1
		RETURNING id::text`, latest, plan).Scan(&child)
	if err != nil {
		return "", err
	}
	return child, inheritVisualRecheckOpinions(ctx, tx, filing, latest, child, revision)
}

// inheritVisualRecheckOpinions 用途 将同一材料版本的原问题意见和人工补录保留到单图补审批次。
// 参数 ctx、tx、filing、parent、child、revision 为事务、备案、父子批次及已冻结的材料版本。
// 返回值 数据库错误，父批次原始意见不受修改。
func inheritVisualRecheckOpinions(ctx context.Context, tx pgx.Tx, filing, parent, child string, revision int64) error {
	_, err := tx.Exec(ctx, `INSERT INTO filing_precheck_issue_reviews
		(filing_id,job_id,issue_id,material_revision,version,decision,remark,issue,reviewer_id,reviewer_name,reviewed_at)
		SELECT filing_id,$3,issue_id,material_revision,version,decision,remark,issue,reviewer_id,reviewer_name,reviewed_at
		FROM filing_precheck_issue_reviews WHERE filing_id=$1 AND job_id=$2 AND material_revision=$4`,
		filing, parent, child, revision)
	return err
}

// checkVisualRecheck 用途 只加载原批次指定的附件，并把验证过的新增证据并入继承结果。
// 参数 ctx、claim、progress 为执行上下文、领取快照和现有的队列进度记录接口。
// 返回值 保留未被补审范围的审核结论，或取消、租约和持久化错误。
func (s *Service) checkVisualRecheck(ctx context.Context, claim *filingClaim,
	progress filingaudit.BatchProgress,
) (contentResult, error) {
	run, target := &claim.run, claim.visual.Target
	base, err := s.Get(ctx, run.filing, run.job)
	if err != nil {
		return contentResult{}, err
	}
	result := contentResult{checks: base.Checks, source: base.Source,
		coverage: base.Coverage, issues: base.Issues, industryType: base.IndustryType}
	var wasVisualRecheck bool
	if err := s.pool.QueryRow(ctx, `SELECT fallback_reason,visual_recheck IS NOT NULL FROM filing_precheck_history
		WHERE filing_id=$1 AND id=$2`, run.filing, claim.visual.BaseJobID).
		Scan(&result.fallback, &wasVisualRecheck); err != nil {
		return result, err
	}
	if wasVisualRecheck {
		result.fallback = inheritedVisualRecheckFallback(result.fallback)
	}
	if base.Stale || result.coverage == nil || !slices.ContainsFunc(result.coverage.Gaps, target.MatchesGap) {
		result.failure = errVisualRecheckConflict.Error()
		return result, nil
	}
	docs, err := s.visualRecheckDocuments(ctx, claim)
	if errors.Is(err, errAIInputSuperseded) {
		result.failure = errVisualRecheckConflict.Error()
		return result, nil
	}
	if err != nil {
		result.fallback = addVisualRecheckNotice(result.fallback, visualRecheckUnreadable)
		return result, nil
	}
	if err := progress(filingaudit.ObservingImages, nil, 0); err != nil {
		return result, err
	}
	observation, err := s.assessVisualRecheck(ctx, run, docs, target)
	if ctx.Err() != nil {
		return result, ctx.Err()
	}
	if errors.Is(run.err, errAIInputSuperseded) {
		result.failure = errVisualRecheckConflict.Error()
		return result, nil
	}
	if run.err != nil {
		return result, run.err
	}
	if err := run.BeforeRequest(ctx); err != nil {
		if errors.Is(err, errAIInputSuperseded) {
			result.failure = errVisualRecheckConflict.Error()
			return result, nil
		}
		return result, err
	}
	return finishVisualRecheck(result, docs, target, observation, err), nil
}

// visualRecheckDocuments 用途 核查当前材料版本与名录，只读取原快照中指定附件。
// 参数 ctx、claim 为任务上下文及当前领取的冻结材料和目标。
// 返回值 附件解析结果，材料或名录变化时拒绝继续外送。
func (s *Service) visualRecheckDocuments(ctx context.Context, claim *filingClaim) ([]filingaudit.Document, error) {
	run, target := &claim.run, claim.visual.Target
	if s.content == nil {
		return nil, errVisualRecheckDisabled
	}
	readCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	snapshot, err := s.source(readCtx, run.filing)
	if errors.Is(err, ErrNotFound) || err == nil && snapshot.Revision != run.revision {
		return nil, errAIInputSuperseded
	}
	if err != nil {
		return nil, err
	}
	index := slices.IndexFunc(claim.materials, func(item Material) bool { return item.ID == target.AttachmentID })
	if index < 0 {
		return nil, errAIInputSuperseded
	}
	docs, unit, err := s.content(readCtx, run.filing, claim.materials[index:index+1])
	if err != nil {
		return nil, err
	}
	if current := unitFingerprint(unit); run.unitKey != "" && run.unitKey != current {
		return nil, errAIInputSuperseded
	}
	run.unit, run.unitKey = unit, unitFingerprint(unit)
	return docs, nil
}

// assessVisualRecheck 用途 以现有批次预算、用量和租约门禁调用单图模式。
// 参数 ctx、run、docs、target 为执行上下文、当前领取、目标原件及精确位置。
// 返回值 观察或资产结论，失败时由调用方保留既有审核回执。
func (s *Service) assessVisualRecheck(ctx context.Context, run *aiExecution, docs []filingaudit.Document,
	target filingaudit.VisualRecheckTarget,
) (filingaudit.VisualRecheckResult, error) {
	model, ok := s.assessor.(visualGapAssessor)
	if !ok {
		return filingaudit.VisualRecheckResult{}, errVisualRecheckDisabled
	}
	modelCtx, cancel := context.WithTimeout(ctx, min(4*time.Minute, 2*s.assessor.Timeout()))
	defer cancel()
	modelCtx = run.withModelObservations(modelCtx)
	if limited, ok := s.assessor.(interface {
		ModelBatchLimits() filingaudit.ModelBatchLimits
	}); ok {
		limit := limited.ModelBatchLimits()
		modelCtx = filingaudit.WithModelRequestGate(modelCtx, func(ctx context.Context, tokens int64) error {
			return run.reserveModelBudget(ctx, limit, tokens)
		})
	}
	return model.RecheckVisualGap(modelCtx, docs, run.unit, target, run.job, run)
}

// finishVisualRecheck 用途 发布补审取得的证据与明确的剩余缺口，保留原结论和原因。
// 参数 result、docs 为继承结果和目标原件，target、observation、err 为本次范围、结果和错误。
// 返回值 可以安全持久化并由原有轮询返回的批次快照。
func finishVisualRecheck(result contentResult, docs []filingaudit.Document, target filingaudit.VisualRecheckTarget,
	observation filingaudit.VisualRecheckResult, err error,
) contentResult {
	issues, resolved := filingaudit.ApplyVisualRecheck(result.checks, result.coverage, result.issues, target, observation)
	if !resolved {
		result.fallback = addVisualRecheckNotice(result.fallback, visualRecheckNoEvidence)
		return result
	}
	result.issues = issues
	if err != nil || !observation.Compared {
		result.fallback = addVisualRecheckNotice(result.fallback, visualRecheckNoComparison)
	}
	filingaudit.AttachWordEvidenceAnchors(docs, result.checks, result.coverage, result.issues)
	return result
}

// addVisualRecheckNotice 用途 保留原批次的退回原因并添加当前补审结果。
// 参数 prior、notice 为原有提示及本次补审提示。
// 返回值 去重后同时保留两者的展示文案。
func addVisualRecheckNotice(prior, notice string) string {
	if strings.Contains(prior, notice) {
		return prior
	}
	return strings.TrimSpace(prior + "\n" + notice)
}

// inheritedVisualRecheckFallback 用途 保留全案的历史说明，去掉上一轮单图补审的临时提示。
// 参数 prior 为已归档的上一次单图补审提示。
// 返回值 可以继续随新一轮补审保留的全案说明。
func inheritedVisualRecheckFallback(prior string) string {
	lines := strings.Split(prior, "\n")
	lines = slices.DeleteFunc(lines, func(line string) bool {
		return line == visualRecheckNoEvidence || line == visualRecheckUnreadable || line == visualRecheckNoComparison
	})
	return strings.Join(lines, "\n")
}
