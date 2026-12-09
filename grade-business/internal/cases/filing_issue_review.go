package cases

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"grade-business/internal/access"
	"grade-business/internal/filingaudit"
	"grade-business/internal/filingpolicy"
	"grade-business/internal/httpx"
	"grade-business/internal/precheck"
	"grade-business/internal/privacy"
)

const issueReviewPath = "/api/v1/filings/{id}/prechecks/{jobId}/issues"

type issueBatchReader func(context.Context, string, string) (precheck.Job, error)

type issueDecision struct {
	Decision   string    `json:"decision"`
	Remark     string    `json:"remark"`
	Version    int64     `json:"version"`
	Reviewer   string    `json:"reviewer"`
	ReviewedAt time.Time `json:"reviewedAt"`
}

type issueItem struct {
	filingaudit.Issue
	Review *issueDecision `json:"review,omitempty"`
}

type issueReviewInput struct {
	MaterialRevision *int64 `json:"materialRevision"`
	ExpectedVersion  *int64 `json:"expectedVersion"`
	Decision         string `json:"decision"`
	Remark           string `json:"remark"`
}

type manualIssueInput struct {
	MaterialRevision *int64 `json:"materialRevision"`
	RuleID           string `json:"ruleId"`
	Subject          string `json:"subject"`
	Field            string `json:"field"`
	AttachmentID     string `json:"attachmentId"`
	Location         string `json:"location"`
	Message          string `json:"message"`
}

// RegisterIssueReviews 用途 复用备案材料审阅的权限边界提供逐条缺陷接口。
// 参数 mux 为备案路由表，readBatch 为预审服务读取批次有效状态的入口。
// 返回值 无。
func (s *Service) RegisterIssueReviews(mux *http.ServeMux, readBatch issueBatchReader) {
	s.RegisterConclusionReviews(mux)
	mux.HandleFunc("GET "+issueReviewPath, s.listIssueReviews)
	mux.HandleFunc("GET "+materialComparisonPath, s.compareFilingMaterialsHTTP)
	mux.HandleFunc("POST "+issueReviewPath, func(w http.ResponseWriter, r *http.Request) {
		s.postManualIssue(w, r, readBatch)
	})
	mux.HandleFunc("PUT "+issueReviewPath+"/{issueId}/review", func(w http.ResponseWriter, r *http.Request) {
		s.putIssueReview(w, r, readBatch)
	})
}

// issueReviewer 用途 检查当前账号具有材料审阅权限。
// 参数 w、r 为响应和当前已鉴权请求。
// 返回值 审核人和是否授权，失败时响应拒绝访问。
func issueReviewer(w http.ResponseWriter, r *http.Request) (access.Principal, bool) {
	actor, ok := access.Current(r.Context())
	if !ok || actor.ID == "" || (actor.Role != access.Regulator && actor.Role != access.SystemAdmin) {
		httpx.Error(w, http.StatusForbidden, "permission_denied", "当前账号无权审核备案材料。")
		return actor, false
	}
	return actor, true
}

// listIssueReviews 用途 读取指定批次的机器发现及逐条人工意见。
// 参数 w、r 为响应和包含备案、批次及页偏移的请求。
// 返回值 无。
func (s *Service) listIssueReviews(w http.ResponseWriter, r *http.Request) {
	if _, ok := issueReviewer(w, r); !ok {
		return
	}
	id, job := r.PathValue("id"), r.PathValue("jobId")
	ctx := r.Context()
	if !validID(job) {
		respondError(w, ErrNotFound)
		return
	}
	if _, err := materialReviewRevision(ctx, s.db, id, false); err != nil {
		respondError(w, err)
		return
	}
	offset := 0
	if value := r.URL.Query().Get("offset"); value != "" {
		var err error
		offset, err = strconv.Atoi(value)
		if err != nil || offset < 0 {
			respondError(w, ErrInvalid)
			return
		}
	}
	page, err := s.issuePage(ctx, id, job, offset)
	respond(w, http.StatusOK, page, err)
}

type auditIssuePage struct {
	MaterialRevision int64       `json:"materialRevision"`
	Available        bool        `json:"available"`
	Items            []issueItem `json:"items"`
	NextOffset       *int        `json:"nextOffset,omitempty"`
}

// issuePage 用途 以稳定次序分页返回归并后的逐条问题及最新人工意见。
// 参数 ctx、id、job、offset 为会话、已鉴权备案及批次、分页位置。
// 返回值 可读取的问题页，或查询错误。
func (s *Service) issuePage(ctx context.Context, id, job string, offset int) (auditIssuePage, error) {
	var page auditIssuePage
	var issues []filingaudit.Issue
	var materials []filingpolicy.Material
	var reviews []filingaudit.MaterialReview
	err := s.db.QueryRow(ctx, `SELECT revision,audit_issues,materials,material_reviews
		FROM filing_prechecks WHERE filing_id=$1 AND id=$2
		UNION ALL SELECT revision,audit_issues,materials,material_reviews
		FROM filing_precheck_history WHERE filing_id=$1 AND id=$2`, id, job).
		Scan(&page.MaterialRevision, &issues, &materials, &reviews)
	if errors.Is(err, pgx.ErrNoRows) {
		err = ErrNotFound
	}
	if err != nil {
		return page, err
	}
	page.Available = issues != nil
	opinions, manual, err := issueOpinions(ctx, s.db, id, job)
	if err != nil {
		return page, err
	}
	issues = append(consolidateReviewedIssues(issues, opinions), manual...)
	start, end := min(offset, len(issues)), min(min(offset, len(issues))+50, len(issues))
	filingaudit.AttachIssueReviewLocations(issueReviewDocuments(materials, reviews), issues[start:end],
		func(doc filingaudit.Document) []filingaudit.Line { return s.issueReviewWordLines(ctx, id, doc) })
	page.Items = make([]issueItem, 0, end-start)
	for _, issue := range issues[start:end] {
		page.Items = append(page.Items, issueItem{Issue: issue, Review: opinions[issue.ID]})
	}
	if end < len(issues) {
		page.NextOffset = &end
	}
	return page, nil
}

type issueOpinionQuery interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
}

// consolidateReviewedIssues 用途 为历史问题提供统一卡片并沿用已保存意见的版本。
// 参数 issues 为机器快照，opinions 为按问题标识关联的最后一份意见。
// 返回值 可读取或逐条复核的机器问题。
func consolidateReviewedIssues(issues []filingaudit.Issue, opinions map[string]*issueDecision) []filingaudit.Issue {
	return filingaudit.ConsolidateAuditIssues(issues, func(id string) bool { return opinions[id] != nil })
}

// issueOpinions 用途 取得每条问题最后一次意见以及人工补录的原始问题。
// 参数 ctx、db、id、job 为会话、查询环境及已鉴权的备案、批次。
// 返回值 审核状态、人工问题及数据库错误。
func issueOpinions(ctx context.Context, db issueOpinionQuery, id, job string) (map[string]*issueDecision, []filingaudit.Issue, error) {
	rows, err := db.Query(ctx, `SELECT DISTINCT ON (issue_id) issue_id,decision,remark,version,
		reviewer_name,reviewed_at,issue FROM filing_precheck_issue_reviews
		WHERE filing_id=$1 AND job_id=$2 ORDER BY issue_id,version DESC`, id, job)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	decisions := make(map[string]*issueDecision)
	var manual []filingaudit.Issue
	for rows.Next() {
		var key string
		var decision issueDecision
		var issue *filingaudit.Issue
		if err := rows.Scan(&key, &decision.Decision, &decision.Remark, &decision.Version, &decision.Reviewer,
			&decision.ReviewedAt, &issue); err != nil {
			return nil, nil, err
		}
		decisions[key] = &decision
		if issue != nil {
			manual = append(manual, *issue)
		}
	}
	return decisions, manual, rows.Err()
}

// putIssueReview 用途 为机器发现或人工补录保存一条带版本的审阅意见。
// 参数 w、r 为响应及包含问题和意见版本的请求，readBatch 核对预审批次状态。
// 返回值 无。
func (s *Service) putIssueReview(w http.ResponseWriter, r *http.Request, readBatch issueBatchReader) {
	actor, ok := issueReviewer(w, r)
	if !ok {
		return
	}
	var input issueReviewInput
	if httpx.Decode(w, r, &input) != nil || input.MaterialRevision == nil || input.ExpectedVersion == nil ||
		*input.MaterialRevision < 0 || *input.ExpectedVersion < 0 || !validIssueText(input.Remark, 2000) {
		respondError(w, ErrInvalid)
		return
	}
	id, job, key := r.PathValue("id"), r.PathValue("jobId"), r.PathValue("issueId")
	if len(key) != 64 || strings.Trim(key, "0123456789abcdef") != "" {
		respondError(w, ErrNotFound)
		return
	}
	result, err := s.writeIssueReview(r.Context(), id, job, key, input, actor, nil, readBatch)
	respond(w, http.StatusOK, result, err)
}

// postManualIssue 用途 在备案当前批次补录带有原件位置的人工缺陷。
// 参数 w、r 为响应及用户提交的缺陷、附件和材料版本，readBatch 核对预审批次状态。
// 返回值 无。
func (s *Service) postManualIssue(w http.ResponseWriter, r *http.Request, readBatch issueBatchReader) {
	actor, ok := issueReviewer(w, r)
	if !ok {
		return
	}
	var input manualIssueInput
	if httpx.Decode(w, r, &input) != nil || !input.valid() {
		respondError(w, ErrInvalid)
		return
	}
	issue := filingaudit.Issue{RuleID: input.RuleID, Field: strings.TrimSpace(input.Field),
		Subject: strings.TrimSpace(input.Subject), Message: strings.TrimSpace(input.Message),
		Kind: "defect", Status: "confirmed", Source: "human",
		Evidence: []filingaudit.Evidence{{AttachmentID: input.AttachmentID, Location: strings.TrimSpace(input.Location)}}}
	var first int64
	result, err := s.writeIssueReview(r.Context(), r.PathValue("id"), r.PathValue("jobId"), "",
		issueReviewInput{MaterialRevision: input.MaterialRevision, ExpectedVersion: &first, Decision: "confirmed"},
		actor, &issue, readBatch)
	respond(w, http.StatusCreated, result, err)
}

// valid 用途 校验人工补录的规则、材料及原件定位。
// 参数 无。
// 返回值 入参完整且符合存储边界时为真。
func (input manualIssueInput) valid() bool {
	return input.MaterialRevision != nil && *input.MaterialRevision >= 0 && filingaudit.HasRule(input.RuleID) &&
		validID(input.AttachmentID) && strings.TrimSpace(input.Location) != "" && strings.TrimSpace(input.Message) != "" &&
		validIssueText(input.Location, 300) && validIssueText(input.Message, 2000) &&
		validIssueText(input.Field, 100) && validIssueText(input.Subject, 240)
}

// validIssueText 用途 拒绝超过允许长度或无法保存的文本。
// 参数 text、limit 为文本及 Unicode 长度限制。
// 返回值 文本可用于审核记录时为真。
func validIssueText(text string, limit int) bool {
	return utf8.ValidString(text) && utf8.RuneCountInString(text) <= limit && !strings.ContainsRune(text, 0)
}

// validIssueDecision 用途 区分缺陷判定和覆盖范围核验，后者必须保留复核说明。
// 参数 issue、decision、remark 为问题、结论及复核说明。
// 返回值 此结论适用于当前问题时为真。
func validIssueDecision(issue filingaudit.Issue, decision, remark string) bool {
	if issue.Kind == "coverage" {
		return decision == "checked" && strings.TrimSpace(remark) != ""
	}
	return decision == "confirmed" || decision == "dismissed"
}

// writeIssueReview 用途 锁定备案和当前审核任务后追加版本化意见。
// 参数 ctx、id、job、key 为会话、备案、任务和问题，input、actor、manual 为意见、审核人及新问题。
// readBatch 复用预审配置和名录有效性判断。
// 返回值 保存后的问题及意见，或权限、版本与数据库错误。
func (s *Service) writeIssueReview(ctx context.Context, id, job, key string, input issueReviewInput,
	actor access.Principal, manual *filingaudit.Issue, readBatch issueBatchReader,
) (issueItem, error) {
	var item issueItem
	if !validID(job) {
		return item, ErrNotFound
	}
	precheckJob, err := readBatch(ctx, id, job)
	if errors.Is(err, precheck.ErrNotFound) {
		return item, ErrNotFound
	}
	if err != nil {
		return item, err
	}
	// 冻结批次仍允许补录或复核人工意见：意见记录的是对该批次当时结论的审阅，
	// 规则或材料后续变化不应让历史结论变成不可复核。
	if precheckJob.Status != "succeeded" {
		return item, ErrConflict
	}
	err = pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		revision, issues, err := lockIssueBatch(ctx, tx, id, job, *input.MaterialRevision)
		if err != nil {
			return err
		}
		if manual != nil {
			if err := tx.QueryRow(ctx, `SELECT file_name FROM case_attachments WHERE case_id=$1 AND id=$2
				AND superseded_at IS NULL`, id, manual.Evidence[0].AttachmentID).Scan(&manual.Evidence[0].FileName); err != nil {
				if errors.Is(err, pgx.ErrNoRows) {
					return ErrNotFound
				}
				return err
			}
			*manual = filingaudit.RedactIssue(filingaudit.IdentifyIssue(*manual))
			key = manual.ID
		} else {
			issues, err = reviewableAuditIssues(ctx, tx, id, job, key, issues)
			if err != nil {
				return err
			}
		}
		item, err = saveIssueDecision(ctx, tx, id, job, key, revision, issues, input, actor, manual)
		return err
	})
	return item, err
}

// reviewableAuditIssues 用途 在批次锁内使用与读取一致的归并结果处理机器问题。
// 参数 ctx、tx、id、job、key 为事务范围、备案、批次和问题，issues 为已锁定的机器快照。
// 返回值 可审阅的问题，旧页面尝试提交已归并的问题时返回版本冲突。
func reviewableAuditIssues(ctx context.Context, tx pgx.Tx, id, job, key string,
	issues []filingaudit.Issue,
) ([]filingaudit.Issue, error) {
	if len(filingaudit.ConsolidateAuditIssues(issues, nil)) == len(issues) {
		return issues, nil
	}
	opinions, _, err := issueOpinions(ctx, tx, id, job)
	if err != nil {
		return nil, err
	}
	consolidated := consolidateReviewedIssues(issues, opinions)
	isTarget := func(issue filingaudit.Issue) bool { return issue.ID == key }
	if !slices.ContainsFunc(consolidated, isTarget) && slices.ContainsFunc(issues, isTarget) {
		return nil, ErrConflict
	}
	return consolidated, nil
}

// lockIssueBatch 用途 校验辖区、批次自身材料版本和任务状态。
// 参数 ctx、tx、id、job、expected 为事务范围、备案、批次和预期材料版本。
// 返回值 批次自身材料版本及机器问题，或冲突与查询错误。
// 约束：规则版本或档案指纹变化不再阻止对冻结批次补录意见；材料版本仍按批次自身核对。
func lockIssueBatch(ctx context.Context, tx pgx.Tx, id, job string, expected int64) (int64, []filingaudit.Issue, error) {
	current, err := materialReviewRevision(ctx, tx, id, true)
	if err != nil {
		return 0, nil, err
	}
	// 材料版本变化仍需重新预审；规则版本或档案指纹变化不阻止复核冻结批次。
	if current != expected {
		return 0, nil, ErrConflict
	}
	var revision int64
	var issues []filingaudit.Issue
	err = tx.QueryRow(ctx, `SELECT revision,audit_issues FROM filing_prechecks
		WHERE filing_id=$1 AND id=$2 AND status='succeeded' AND audit_issues IS NOT NULL FOR UPDATE`, id, job).
		Scan(&revision, &issues)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, nil, ErrConflict
	}
	if err != nil {
		return 0, nil, err
	}
	if revision != expected {
		return 0, nil, ErrConflict
	}
	return revision, issues, nil
}

// saveIssueDecision 用途 核对问题及意见版本并追加审阅结果，不改动机器快照。
// 参数 ctx、tx、id、job、key、revision、issues、input、actor、manual 为已锁定批次和本次意见信息。
// 返回值 新版本意见及问题，或冲突、找不到、查询错误。
func saveIssueDecision(ctx context.Context, tx pgx.Tx, id, job, key string, revision int64, issues []filingaudit.Issue,
	input issueReviewInput, actor access.Principal, manual *filingaudit.Issue,
) (issueItem, error) {
	var item issueItem
	var head int64
	var stored *filingaudit.Issue
	err := tx.QueryRow(ctx, `SELECT version,issue FROM filing_precheck_issue_reviews
		WHERE filing_id=$1 AND job_id=$2 AND issue_id=$3 ORDER BY version DESC LIMIT 1`, id, job, key).Scan(&head, &stored)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return item, err
	}
	machine := slices.IndexFunc(issues, func(issue filingaudit.Issue) bool { return issue.ID == key })
	if head != *input.ExpectedVersion || (manual != nil && machine >= 0) {
		return item, ErrConflict
	}
	if manual == nil {
		manual = stored
	}
	if manual != nil {
		item.Issue = *manual
	} else if machine >= 0 {
		item.Issue = issues[machine]
	} else {
		return item, ErrNotFound
	}
	if !validIssueDecision(item.Issue, input.Decision, input.Remark) {
		return item, ErrInvalid
	}
	item.Review = &issueDecision{Decision: input.Decision, Remark: privacy.MaskIdentityNumbers(strings.TrimSpace(input.Remark)),
		Version: head + 1, Reviewer: actor.Name}
	err = tx.QueryRow(ctx, `INSERT INTO filing_precheck_issue_reviews
		(filing_id,job_id,issue_id,material_revision,version,decision,remark,issue,reviewer_id,reviewer_name)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10) RETURNING reviewed_at`, id, job, key, revision,
		item.Review.Version, item.Review.Decision, item.Review.Remark, manual, actor.ID, actor.Name).Scan(&item.Review.ReviewedAt)
	return item, err
}
