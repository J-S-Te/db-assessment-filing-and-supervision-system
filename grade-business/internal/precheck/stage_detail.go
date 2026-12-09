package precheck

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"grade-business/internal/filingaudit"
	"grade-business/internal/httpx"
)

// StageDetail 保存阶段条目、实发请求和已发布的审核结果。
type StageDetail struct {
	Stage            string               `json:"stage"`
	RequestCount     int                  `json:"requestCount"`
	Items            []StageDetailItem    `json:"items"`
	Requests         []StageDetailRequest `json:"requests"`
	PublishedResults []StageDetailItem    `json:"publishedResults,omitempty"`
}

// StageDetailItem 保存独立核验动作及其可追溯的执行者、请求和公开回执。
type StageDetailItem struct {
	ID           string   `json:"id"`
	RuleID       string   `json:"ruleId,omitempty"`
	Field        string   `json:"field,omitempty"`
	ScopeKey     string   `json:"scopeKey,omitempty"`
	Action       string   `json:"action,omitempty"`
	Title        string   `json:"title"`
	Executor     string   `json:"executor"`
	Status       string   `json:"status,omitempty"`
	Message      string   `json:"message,omitempty"`
	RequestCount *int     `json:"requestCount,omitempty"`
	CallIDs      []string `json:"callIds,omitempty"`
}

// StageDetailRequest 保存可确认已发出的物理请求及其脱敏回执摘要。
type StageDetailRequest struct {
	ID                   string                           `json:"id"`
	Stage                string                           `json:"stage"`
	Kind                 string                           `json:"kind,omitempty"`
	RuleIDs              []string                         `json:"ruleIds,omitempty"`
	Outcome              string                           `json:"outcome"`
	Validation           string                           `json:"validation,omitempty"`
	DurationMS           *int64                           `json:"durationMs"`
	Attempt              int                              `json:"attempt,omitempty"`
	RetryReason          string                           `json:"retryReason,omitempty"`
	Returned             []filingaudit.ModelReviewReceipt `json:"returned,omitempty"`
	ContentAvailable     bool                             `json:"contentAvailable,omitempty"`
	DetailTruncated      bool                             `json:"detailTruncated,omitempty"`
	SemanticBundle       string                           `json:"semanticBundle,omitempty"`
	ObjectID             string                           `json:"objectId,omitempty"`
	Checkpoints          []filingaudit.ModelPendingCheck  `json:"checkpoints,omitempty"`
	RecoveredFromContent bool                             `json:"recoveredFromContent,omitempty"`
}

type stageDetailCall struct {
	StageDetailRequest
	PendingChecks []filingaudit.ModelPendingCheck
}

// stageDetailHTTP 用途 查询当前用户范围中一个备案、批次和节点的已落库执行记录。
// 参数 w 为响应，r 提供已授权的备案、批次及阶段。
// 返回值 无。阶段无效返回 400，备案或批次超出可读范围返回 404。
func (s *Service) stageDetailHTTP(w http.ResponseWriter, r *http.Request) {
	stages := r.URL.Query()["stage"]
	if len(stages) != 1 || !validDetailStage(stages[0]) {
		httpx.Error(w, http.StatusBadRequest, "invalid_input", "请选择有效的预审流程节点")
		return
	}
	jobID := r.PathValue("jobId")
	if jobID == "latest" {
		jobID = ""
	}
	detail, err := s.stageDetail(r.Context(), r.PathValue("id"), jobID, stages[0])
	switch {
	case errors.Is(err, ErrNotFound):
		httpx.Error(w, http.StatusNotFound, "not_found", "未找到该备案预审任务")
	case err != nil:
		httpx.Error(w, http.StatusInternalServerError, "internal_error", "暂时无法读取预审流程节点")
	default:
		httpx.JSON(w, http.StatusOK, detail)
	}
}

// validDetailStage 用途 将可查询的节点限定为前端预审流程已有的阶段。
// 参数 stage 为用户提供的单节点标识。
// 返回值 阶段属于公开流程时为真。
func validDetailStage(stage string) bool {
	switch stage {
	case "queued", "materials", "local_rules", "fallback", "resume_wait":
		return true
	default:
		return modelDetailStage(stage)
	}
}

// modelDetailStage 用途 判断流程节点是否有独立的供应商计量记录。
// 参数 stage 为已经校验的节点标识。
// 返回值 节点对应模型调用台账阶段时为真。
func modelDetailStage(stage string) bool {
	switch stage {
	case filingaudit.ReviewingMaterials, filingaudit.ObservingImages,
		filingaudit.ComparingMaterials, filingaudit.SummarizingReview:
		return true
	}
	return false
}

// stageDetail 用途 在同一备案授权下读取指定批次及所选节点的调用。
// 参数 ctx、filing、jobID、stage 为用户上下文、备案号、任务号和节点。
// 返回值 节点记录，或任务不存在、持久化错误。
func (s *Service) stageDetail(ctx context.Context, filing, jobID, stage string) (StageDetail, error) {
	job, err := s.get(ctx, filing, jobID, true)
	if err != nil {
		return StageDetail{}, err
	}
	var calls []stageDetailCall
	if modelDetailStage(stage) {
		calls, err = s.stageCalls(ctx, filing, job.ID, stage)
		if err != nil {
			return StageDetail{}, err
		}
	}
	return buildStageDetail(stage, job, calls), nil
}

// stageCalls 用途 查询发生实际传输或收到 HTTP 状态的请求，跳过没有发送证据的尝试。
// 参数 ctx、filing、jobID、stage 为授权后的备案、批次、节点和查询上下文。
// 返回值 物理请求及其已确认的归属，或查询错误。
func (s *Service) stageCalls(ctx context.Context, filing, jobID, stage string) ([]stageDetailCall, error) {
	rows, err := s.pool.Query(ctx, `SELECT outcome,validation_status,duration_ms,call_trace,call_content IS NOT NULL,
		CASE WHEN $3='deepseek' AND COALESCE(call_trace->>'semanticBundle','')=''
			AND NOT (call_trace ? 'pendingChecks' OR call_trace ? 'returned')
			AND (call_content->>'requestTruncated') IS DISTINCT FROM 'true'
			THEN call_content END
		FROM filing_precheck_ai_usage WHERE filing_id=$1 AND job_id=$2 AND stage=$3
		  AND (http_status IS NOT NULL OR call_trace->>'requestSentUnixMs' ~ '^[1-9][0-9]{0,15}$')
		ORDER BY id`, filing, jobID, stage)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var calls []stageDetailCall
	for rows.Next() {
		call := stageDetailCall{StageDetailRequest: StageDetailRequest{Stage: stage}}
		var trace filingaudit.ModelCallTrace
		var savedContent *filingaudit.ModelCallContent
		if err := rows.Scan(&call.Outcome, &call.Validation, &call.DurationMS, &trace,
			&call.ContentAvailable, &savedContent); err != nil {
			return nil, err
		}
		call.RecoveredFromContent = trace.RestoreSemanticContent(savedContent)
		call.Kind = trace.CallKind
		call.ID = trace.CallID
		if call.ID == "" {
			call.ID = "request-" + strconv.Itoa(len(calls)+1)
		}
		call.Attempt, call.RetryReason = trace.Attempt, trace.RetryReason
		call.RuleIDs, call.Returned = trace.RuleIDs, trace.Returned
		call.DetailTruncated = trace.DetailTruncated
		call.PendingChecks = trace.PendingChecks
		if trace.SemanticBundle != "" {
			call.SemanticBundle, call.ObjectID = trace.SemanticBundle, trace.ObjectID
			call.Checkpoints = trace.PendingChecks
		}
		if detailFocus(trace) {
			call.PendingChecks = append(slices.Clone(trace.PendingChecks), filingaudit.ModelPendingCheck{
				RuleID: trace.RuleIDs[0], Field: trace.FocusField, ScopeKey: trace.ScopeKey,
			})
		}
		calls = append(calls, call)
	}
	return calls, rows.Err()
}

// detailFocus 用途 补录已记录明确焦点且缺少新版清单的字段请求。
// 参数 trace 为物理请求已落库的范围元数据。
// 返回值 单规则焦点无重复字段记录时为真。
func detailFocus(trace filingaudit.ModelCallTrace) bool {
	return len(trace.RuleIDs) == 1 && trace.FocusField != "" &&
		!slices.ContainsFunc(trace.PendingChecks, func(check filingaudit.ModelPendingCheck) bool {
			return check.RuleID == trace.RuleIDs[0] && check.Field == trace.FocusField
		})
}

// buildStageDetail 用途 组合本节点的实际工作、请求摘要和独立的业务发布结果。
// 参数 stage、job、calls 分别为节点、选中批次和该节点有实发证据的模型请求。
// 返回值 无证据时保留空列表，跨节点和跨字段的结论无需归到该调用。
func buildStageDetail(stage string, job Job, calls []stageDetailCall) StageDetail {
	detail := StageDetail{Stage: stage, RequestCount: len(calls), Items: []StageDetailItem{},
		Requests: make([]StageDetailRequest, 0, len(calls))}
	for _, call := range calls {
		detail.Requests = append(detail.Requests, call.StageDetailRequest)
	}
	switch stage {
	case "queued", "resume_wait", "fallback":
		detail.Items = lifecycleStageItems(stage, job)
	case "materials":
		detail.Items = materialStageItems(job)
	case "local_rules":
		detail.Items = publishedRuleItems(job)
	default:
		detail.Items = modelStageItems(calls)
	}
	if stage == filingaudit.ComparingMaterials {
		detail.Items = append(detail.Items, reusedCrossStageItems(job, len(calls))...)
	}
	if stage == filingaudit.SummarizingReview || stage == "fallback" {
		detail.PublishedResults = publishedRuleItems(job)
	}
	if stage == filingaudit.SummarizingReview {
		linkPublishedStageMessages(detail.Items, calls, job)
	}
	return detail
}

// reusedCrossStageItems 用途 展示跨材料节点可沿用的已结清本地比较。
// 参数 job、calls 为所选批次和这个节点已发出的请求数。
// 返回值 节点实际抵达时，可独立确认且没有模型请求的前序结论。
func reusedCrossStageItems(job Job, calls int) []StageDetailItem {
	const stage = filingaudit.ComparingMaterials
	_, reached := job.StageDurationsMS[stage]
	if job.InitialReview == nil || job.InitialReview.Coverage == nil ||
		calls == 0 && job.Stage != stage && !reached {
		return nil
	}
	checks := filingaudit.ProvenInitialCrossChecks(job.InitialReview.Coverage.Subchecks)
	items := make([]StageDetailItem, 0, len(checks))
	for i, check := range checks {
		id := "reused-" + strconv.Itoa(i+1)
		item := codeDetailItem(id, check.RuleID, check.Key, check.ScopeKey, check.Title, check.Status, check.Message)
		item.Action = "reused_cross_material"
		items = append(items, item)
	}
	return items
}

// lifecycleStageItems 用途 展示已记录的排队、自动续审等待及兜底路由。
// 参数 stage 为非模型流程节点，job 为实际批次状态。
// 返回值 有流程证据时的代码动作条目。
func lifecycleStageItems(stage string, job Job) []StageDetailItem {
	items := []StageDetailItem{}
	status, title, message := "complete", "", ""
	switch stage {
	case "queued":
		title = "登记材料版本并等待后台领取"
		if job.Status == "queued" {
			status = "queued"
		}
	case "resume_wait":
		title = "安排本批次的自动续审"
		if job.ResumeWaitStartedAt != nil {
			status = "waiting"
		} else if job.ResumeWaitDurationMS == nil || *job.ResumeWaitDurationMS <= 0 {
			return items
		}
	case "fallback":
		if _, reached := job.StageDurationsMS[stage]; !reached && job.Stage != stage {
			return items
		}
		title, message = "执行兜底处理", job.Fallback
	}
	return append(items, codeDetailItem(stage, "", "", "", title, status, message))
}

// materialStageItems 用途 展示材料齐备检查及送模前保存的独立本地核验回执。
// 参数 job 为含材料规则结果和初审快照的实际批次。
// 返回值 付诸执行的材料和初审条目，待模型接手的字段继续维持待核。
func materialStageItems(job Job) []StageDetailItem {
	findings := job.Findings
	if job.InitialReview != nil {
		findings = job.InitialReview.Findings
	}
	items := make([]StageDetailItem, 0, len(findings))
	for _, finding := range findings {
		rule, status := finding.RuleID, "checked"
		if strings.HasSuffix(rule, ".missing") {
			status = "issue_found"
		}
		items = append(items, codeDetailItem(rule, rule, "", "", finding.Message, status, ""))
	}
	if job.InitialReview == nil || job.InitialReview.Coverage == nil {
		return items
	}
	for i, check := range job.InitialReview.Coverage.Subchecks {
		id := "initial-" + strconv.Itoa(i+1)
		items = append(items, codeDetailItem(id, check.RuleID, check.Key, check.ScopeKey,
			check.Title, check.Status, check.Message))
	}
	return items
}

// codeDetailItem 用途 以零模型请求展示已有程序执行证据的业务条目。
// 参数 id、rule、field、scope、title、status、message 均来自已有业务回执。
// 返回值 附有代码来源和已公开结果的独立条目。
func codeDetailItem(id, rule, field, scope, title, status, message string) StageDetailItem {
	count := 0
	return StageDetailItem{ID: id, RuleID: rule, Field: field, ScopeKey: scope,
		Title: publicDetailMessage(title), Executor: "code", Status: status,
		Message: publicDetailMessage(message), RequestCount: &count}
}
