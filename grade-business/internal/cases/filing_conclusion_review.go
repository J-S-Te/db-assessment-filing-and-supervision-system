package cases

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"grade-business/internal/access"
	"grade-business/internal/filingaudit"
	"grade-business/internal/httpx"
)

const conclusionReviewPath = "/api/v1/filings/{id}/prechecks/{jobId}/conclusions"

type conclusionReview struct {
	ConclusionID string    `json:"conclusionId"`
	Decision     string    `json:"decision"`
	Remark       string    `json:"remark"`
	Version      int64     `json:"version"`
	Reviewer     string    `json:"reviewer"`
	ReviewedAt   time.Time `json:"reviewedAt"`
}

type conclusionItem struct {
	filingaudit.AuditConclusion
	EffectiveConclusion string            `json:"effectiveConclusion,omitempty"`
	Review              *conclusionReview `json:"review,omitempty"`
}

type conclusionPage struct {
	MaterialRevision int64            `json:"materialRevision"`
	Available        bool             `json:"available"`
	Items            []conclusionItem `json:"items"`
}

type conclusionReviewInput struct {
	MaterialRevision *int64 `json:"materialRevision"`
	ExpectedVersion  *int64 `json:"expectedVersion"`
	Decision         string `json:"decision"`
	Remark           string `json:"remark"`
}

// RegisterConclusionReviews 用途 复用材料审阅权限提供统一审核结论的人工复核接口。
// 参数 mux 为备案路由。
// 返回值 无。
func (s *Service) RegisterConclusionReviews(mux *http.ServeMux) {
	mux.HandleFunc("GET "+conclusionReviewPath, s.listConclusionReviews)
	mux.HandleFunc("PUT "+conclusionReviewPath+"/{conclusionId}/review", s.putConclusionReview)
}

// listConclusionReviews 用途 读取当前批次的统一结论及最新人工复核。
// 参数 w、r 为响应和已鉴权请求。
// 返回值 无。
func (s *Service) listConclusionReviews(w http.ResponseWriter, r *http.Request) {
	if _, ok := issueReviewer(w, r); !ok {
		return
	}
	id, job := r.PathValue("id"), r.PathValue("jobId")
	if !validID(job) {
		respondError(w, ErrNotFound)
		return
	}
	var revision int64
	var raw []byte
	err := s.db.QueryRow(r.Context(), "SELECT revision,audit_coverage FROM filing_prechecks WHERE filing_id=$1 AND id=$2 AND status='succeeded'", id, job).Scan(&revision, &raw)
	if errors.Is(err, pgx.ErrNoRows) {
		respondError(w, ErrNotFound)
		return
	}
	if err != nil {
		respondError(w, err)
		return
	}
	var coverage struct {
		Conclusions []filingaudit.AuditConclusion `json:"conclusions"`
	}
	if len(raw) != 0 {
		if err := json.Unmarshal(raw, &coverage); err != nil {
			respondError(w, err)
			return
		}
	}
	reviews, err := s.conclusionReviewOpinions(r.Context(), id, job)
	if err != nil {
		respondError(w, err)
		return
	}
	page := conclusionPage{MaterialRevision: revision, Available: coverage.Conclusions != nil,
		Items: make([]conclusionItem, 0, len(coverage.Conclusions))}
	for _, conclusion := range coverage.Conclusions {
		item := conclusionItem{AuditConclusion: conclusion, Review: reviews[conclusion.ID]}
		item.EffectiveConclusion = effectiveConclusion(conclusion.Conclusion, item.Review)
		page.Items = append(page.Items, item)
	}
	httpx.JSON(w, http.StatusOK, page)
}

func (s *Service) conclusionReviewOpinions(ctx context.Context, id, job string) (map[string]*conclusionReview, error) {
	rows, err := s.db.Query(ctx, "SELECT DISTINCT ON (conclusion_id) conclusion_id,decision,remark,version,reviewer_name,reviewed_at FROM filing_precheck_conclusion_reviews WHERE filing_id=$1 AND job_id=$2 ORDER BY conclusion_id,version DESC", id, job)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make(map[string]*conclusionReview)
	for rows.Next() {
		var review conclusionReview
		if err := rows.Scan(&review.ConclusionID, &review.Decision, &review.Remark, &review.Version,
			&review.Reviewer, &review.ReviewedAt); err != nil {
			return nil, err
		}
		result[review.ConclusionID] = &review
	}
	return result, rows.Err()
}

// putConclusionReview 用途 为一条统一结论保存带版本的人工复核。
// 参数 w、r 为响应和包含结论、决定、备注及版本的请求。
// 返回值 无。
func (s *Service) putConclusionReview(w http.ResponseWriter, r *http.Request) {
	actor, ok := issueReviewer(w, r)
	if !ok {
		return
	}
	var input conclusionReviewInput
	if httpx.Decode(w, r, &input) != nil || input.MaterialRevision == nil || input.ExpectedVersion == nil ||
		*input.MaterialRevision < 0 || *input.ExpectedVersion < 0 ||
		input.Decision != "confirmed" && input.Decision != "dismissed" && input.Decision != "checked" ||
		!utf8.ValidString(input.Remark) || utf8.RuneCountInString(input.Remark) > 2000 || strings.ContainsRune(input.Remark, 0) {
		respondError(w, ErrInvalid)
		return
	}
	id, job, conclusionID := r.PathValue("id"), r.PathValue("jobId"), r.PathValue("conclusionId")
	if !validID(job) || len(conclusionID) == 0 || len(conclusionID) > 200 {
		respondError(w, ErrNotFound)
		return
	}
	input.Remark = strings.TrimSpace(input.Remark)
	result, err := s.writeConclusionReview(r.Context(), id, job, conclusionID, input, actor)
	respond(w, http.StatusOK, result, err)
}

func (s *Service) writeConclusionReview(ctx context.Context, id, job, conclusionID string,
	input conclusionReviewInput, actor access.Principal,
) (conclusionItem, error) {
	var item conclusionItem
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		var revision int64
		var raw []byte
		err := tx.QueryRow(ctx, "SELECT revision,audit_coverage FROM filing_prechecks WHERE filing_id=$1 AND id=$2 AND status='succeeded' FOR UPDATE", id, job).Scan(&revision, &raw)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if revision != *input.MaterialRevision {
			return ErrConflict
		}
		var coverage struct {
			Conclusions []filingaudit.AuditConclusion `json:"conclusions"`
		}
		if err := json.Unmarshal(raw, &coverage); err != nil {
			return err
		}
		for _, conclusion := range coverage.Conclusions {
			if conclusion.ID == conclusionID {
				item.AuditConclusion = conclusion
				break
			}
		}
		if item.ID == "" {
			return ErrNotFound
		}
		var head int64
		err = tx.QueryRow(ctx, "SELECT version FROM filing_precheck_conclusion_reviews WHERE filing_id=$1 AND job_id=$2 AND conclusion_id=$3 ORDER BY version DESC LIMIT 1", id, job, conclusionID).Scan(&head)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if head != *input.ExpectedVersion {
			return ErrConflict
		}
		version := head + 1
		review := conclusionReview{ConclusionID: conclusionID, Decision: input.Decision, Remark: input.Remark,
			Version: version, Reviewer: actor.Name, ReviewedAt: time.Now().UTC()}
		err = tx.QueryRow(ctx, "INSERT INTO filing_precheck_conclusion_reviews (filing_id,job_id,conclusion_id,material_revision,version,decision,remark,reviewer_id,reviewer_name,reviewed_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10) RETURNING reviewed_at", id, job, conclusionID, revision, version, input.Decision, input.Remark, actor.ID, actor.Name, review.ReviewedAt).Scan(&review.ReviewedAt)
		if err != nil {
			return err
		}
		item.Review = &review
		return nil
	})
	if err == nil {
		item.EffectiveConclusion = effectiveConclusion(item.Conclusion, item.Review)
	}
	return item, err
}

func effectiveConclusion(kind string, review *conclusionReview) string {
	if review == nil {
		return kind
	}
	switch review.Decision {
	case "confirmed":
		return "defect"
	case "dismissed":
		return "dismissed"
	case "checked":
		return "checked"
	default:
		return kind
	}
}
