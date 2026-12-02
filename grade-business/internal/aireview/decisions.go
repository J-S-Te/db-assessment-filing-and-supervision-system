package aireview

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"grade-business/internal/access"
	"grade-business/internal/httpx"
)

type decisionInput struct {
	ItemID  string `json:"item_id"`
	Value   string `json:"decision"`
	Comment string `json:"comment"`
}

type humanDecision struct {
	Value     string    `json:"decision"`
	Comment   string    `json:"comment"`
	DecidedBy string    `json:"decided_by"`
	DecidedAt time.Time `json:"decided_at"`
}

const decisionFields = "decision,comment,decided_by::text,decided_at"

// decisionHTTP 用途：为当前账号可复核的机器发现记录通过或不通过。
// 参数：w、r 为已鉴权的响应与请求，报告和批次取自服务端路由。
// 返回值：无。拒绝非完成批次、非法判定和不属于该批次的条目。
func (s *Service) decisionHTTP(w http.ResponseWriter, r *http.Request) {
	var in decisionInput
	if r.URL.RawQuery != "" || httpx.Decode(w, r, &in) != nil {
		httpx.Error(w, 400, "invalid_decision", "请选择有效的通过或不通过判定。")
		return
	}
	findingID, matched := strings.CutPrefix(in.ItemID, "finding:")
	in.Comment = strings.TrimSpace(in.Comment)
	if !matched || findingID == "" || len(in.ItemID) > 512 || strings.ContainsAny(in.ItemID, "\x00\r\n") ||
		(in.Value != "CONFIRMED" && in.Value != "DISMISSED") ||
		utf8.RuneCountInString(in.Comment) > 1000 || strings.ContainsRune(in.Comment, 0) {
		httpx.Error(w, 400, "invalid_decision", "请选择有效判定，复核备注最多 1000 字。")
		return
	}
	actor, ok := access.Current(r.Context())
	if !ok || (actor.Role != access.SystemAdmin && actor.Role != access.Regulator) {
		reply(w, 0, nil, ErrNotFound)
		return
	}
	job, err := s.resultReady(r.Context(), r.PathValue("id"), r.PathValue("runId"))
	if err != nil {
		reply(w, 0, nil, err)
		return
	}
	recorded, err := s.saveDecision(r.Context(), job, actor.ID, findingID, in)
	reply(w, 200, recorded, err)
}

// saveDecision 用途：追加合法人工判定，保留审核结果及历史判定。
// 参数：ctx 控制事务，job 为已鉴权的完成批次，actor 为操作者，findingID 及 in 标识发现和判定。
// 返回值：已提交的新判定或当前相同回执，批次或发现不存在时返回 ErrNotFound。
// 事务：锁住批次，确认问题归属并序列化同批次写入。
func (s *Service) saveDecision(ctx context.Context, job Job, actor, findingID string, in decisionInput) (humanDecision, error) {
	var recorded humanDecision
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return recorded, err
	}
	defer tx.Rollback(ctx)
	var locked string
	err = tx.QueryRow(ctx, `SELECT id::text FROM report_ai_review_runs
		WHERE id=$1 AND COALESCE(report_id,upload_id)=$2
		AND status IN ('COMPLETED','COMPLETED_WITH_GAPS')
		AND result->'findings' @> jsonb_build_array(jsonb_build_object('finding_id',$3::text))
		FOR UPDATE`, job.ID, job.ReportID, findingID).Scan(&locked)
	if err != nil {
		return recorded, sourceError(err)
	}
	err = tx.QueryRow(ctx, "SELECT "+decisionFields+`
		FROM report_ai_review_decisions WHERE run_id=$1 AND item_id=$2 ORDER BY id DESC LIMIT 1`, job.ID, in.ItemID).
		Scan(&recorded.Value, &recorded.Comment, &recorded.DecidedBy, &recorded.DecidedAt)
	if err == nil && recorded.Value == in.Value && recorded.Comment == in.Comment && recorded.DecidedBy == actor {
		return recorded, nil
	}
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return recorded, err
	}
	err = tx.QueryRow(ctx, `INSERT INTO report_ai_review_decisions(run_id,item_id,decision,comment,decided_by)
		VALUES($1,$2,$3,$4,$5) RETURNING `+decisionFields, job.ID, in.ItemID, in.Value, in.Comment, actor).
		Scan(&recorded.Value, &recorded.Comment, &recorded.DecidedBy, &recorded.DecidedAt)
	if err != nil {
		return recorded, err
	}
	return recorded, tx.Commit(ctx)
}

// readDecisions 用途：为页级发现附加该批次最新的人工判定回执。
// 参数：ctx 控制读取，view 已完成报告归属核验并包含实际展示的发现。
// 返回值：读取或解码错误。没有判定的条目保留原始机器发现。
func (s *Service) readDecisions(ctx context.Context, view *pageView) error {
	if len(view.Items) == 0 {
		return nil
	}
	rows, err := s.db.Query(ctx, `SELECT DISTINCT ON (item_id) item_id,`+decisionFields+`
		FROM report_ai_review_decisions WHERE run_id=$1 ORDER BY item_id,id DESC`, view.RunID)
	if err != nil {
		return err
	}
	defer rows.Close()
	items := make(map[string]*pageItem, len(view.Items))
	for i := range view.Items {
		items[view.Items[i].ID] = &view.Items[i]
	}
	for rows.Next() {
		var id string
		var recorded humanDecision
		if err := rows.Scan(&id, &recorded.Value, &recorded.Comment, &recorded.DecidedBy, &recorded.DecidedAt); err != nil {
			return err
		}
		if item := items[id]; item != nil {
			item.Decision = &recorded
		}
	}
	return rows.Err()
}
