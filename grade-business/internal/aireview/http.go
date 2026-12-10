package aireview

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
	"grade-business/internal/access"
	"grade-business/internal/httpx"
)

const runsPath = "/api/v1/reports/{id}/ai-review/runs"

// Register 用途：挂载必须由原 access.Protect 包装的任务与结果路由。
// 参数：mux 为平台业务路由。
// 返回值：无；所有子资源均再次核验报告归属，不代理任意路径。
func (s *Service) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET "+uploadsPath, s.listUploadsHTTP)
	mux.HandleFunc("POST "+uploadsPath, s.uploadHTTP)
	mux.HandleFunc("GET "+uploadsPath+"/{id}", func(w http.ResponseWriter, r *http.Request) {
		upload, err := s.readUpload(r.Context(), r.PathValue("id"))
		reply(w, 200, upload.Attachment, err)
	})
	mux.HandleFunc("GET "+uploadsPath+"/{id}/pdf", s.uploadedPDFHTTP)
	mux.HandleFunc("GET /api/v1/ai-review/capabilities", func(w http.ResponseWriter, r *http.Request) {
		caps := Capabilities{Enabled: false, Modes: []string{}}
		if s.engine != nil {
			caps = s.engine.Capabilities()
			blocked, err := s.profileBlocked(r.Context(), s.engine.Profile())
			if err != nil {
				reply(w, 0, nil, err)
				return
			}
			if blocked {
				caps.Modes = []string{modeDeterministic}
				caps.ProcessingNotice += "；当前模型配置已被服务拒绝，已停止后续 AI 调用，请管理员核对并更新配置。"
			}
		}
		caps.DecisionsEnabled = s.db != nil
		httpx.JSON(w, 200, caps)
	})
	mux.HandleFunc("GET "+runsPath, s.listHTTP)
	mux.HandleFunc("GET "+runsPath+"/latest", s.pageViewHTTP)
	mux.HandleFunc("GET "+runsPath+"/{runId}/page-view", s.pageViewHTTP)
	mux.HandleFunc("POST "+runsPath, s.startHTTP)
	mux.HandleFunc("GET "+runsPath+"/{runId}", s.getHTTP)
	mux.HandleFunc("POST "+runsPath+"/{runId}/cancel", s.cancelHTTP)
	mux.HandleFunc("POST "+runsPath+"/{runId}/decisions", s.decisionHTTP)
	mux.HandleFunc("GET "+runsPath+"/{runId}/result", s.resultHTTP)
	mux.HandleFunc("GET "+runsPath+"/{runId}/findings", s.collectionHTTP)
	mux.HandleFunc("GET "+runsPath+"/{runId}/checks", s.collectionHTTP)
	mux.HandleFunc("GET "+runsPath+"/{runId}/gaps", s.collectionHTTP)
	mux.HandleFunc("GET "+runsPath+"/{runId}/evidence/{sourceId}", s.evidenceHTTP)
	mux.HandleFunc("GET "+runsPath+"/{runId}/original", s.originalHTTP)
	mux.HandleFunc("GET "+runsPath+"/{runId}/markdown", s.markdownHTTP)
	mux.HandleFunc("GET "+runsPath+"/{runId}/events", s.eventsHTTP)
}

func reply(w http.ResponseWriter, status int, value any, err error) {
	switch {
	case err == nil:
		httpx.JSON(w, status, value)
	case errors.Is(err, ErrNotFound):
		httpx.Error(w, 404, "not_found", "报告或审核资源不存在，或当前账号无权读取")
	case errors.Is(err, ErrConflict):
		httpx.Error(w, 409, "review_conflict", "材料版本已变化、存在活动任务或结果尚未就绪，请刷新核对")
	case errors.Is(err, ErrUnavailable):
		httpx.Error(w, 503, "review_unavailable", "正式解析或审核后端尚未配置当前模式")
	case errors.Is(err, ErrInput):
		httpx.Error(w, 400, "invalid_input", "请核对材料版本、物理页范围、运行模式及本次数据处理授权")
	case errors.Is(err, ErrCapacity):
		httpx.Error(w, 429, "review_capacity", "审核队列已满，请稍后重试")
	default:
		slog.Error("报告审核请求失败", "error_type", fmt.Sprintf("%T", err))
		httpx.Error(w, 503, "review_service_error", "暂时无法处理报告审核请求")
	}
}

func (s *Service) listHTTP(w http.ResponseWriter, r *http.Request) {
	values, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || len(values) > 1 || (len(values) == 1 && (len(values["before"]) != 1 || !validID(values.Get("before")))) {
		reply(w, 0, nil, ErrInput)
		return
	}
	page, err := s.List(r.Context(), r.PathValue("id"), values.Get("before"))
	reply(w, 200, page, err)
}

// startHTTP 用途：校验创建请求并冻结一个独立任务。
// 参数：w、r 为原会话网关保护的请求与响应。
// 返回值：无；身份、材料、预算或授权不足时返回明确错误。
func (s *Service) startHTTP(w http.ResponseWriter, r *http.Request) {
	var input StartInput
	if r.URL.RawQuery != "" || httpx.Decode(w, r, &input) != nil {
		reply(w, 0, nil, ErrInput)
		return
	}
	job, err := s.Start(r.Context(), r.PathValue("id"), input)
	reply(w, 202, job, err)
}
func (s *Service) getHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.RawQuery != "" {
		reply(w, 0, nil, ErrInput)
		return
	}
	job, err := s.Get(r.Context(), r.PathValue("id"), r.PathValue("runId"))
	reply(w, 200, job, err)
}

// cancelHTTP 用途：只允许发起人或系统管理员取消辖区内任务。
// 参数：w、r 为原会话网关保护的请求与响应。
// 返回值：无；终态幂等返回，其他操作者拒绝。
func (s *Service) cancelHTTP(w http.ResponseWriter, r *http.Request) {
	var input struct{}
	if r.URL.RawQuery != "" || httpx.Decode(w, r, &input) != nil {
		reply(w, 0, nil, ErrInput)
		return
	}
	job, err := s.Get(r.Context(), r.PathValue("id"), r.PathValue("runId"))
	if err != nil {
		reply(w, 0, nil, err)
		return
	}
	actor, ok := access.Current(r.Context())
	if !ok || (actor.ID != job.RequestedBy && actor.Role != access.SystemAdmin) {
		httpx.Error(w, 403, "cancel_denied", "仅发起人或系统管理员可取消该任务")
		return
	}
	job, err = s.Cancel(r.Context(), job.ReportID, job.ID)
	reply(w, 200, job, err)
}

// resultHTTP 用途：读取已验证的结果摘要，隔离私有调用工件。
// 参数：w、r 为原会话网关保护的请求与响应。
// 返回值：无；结果未就绪不返回空的成功结果。
func (s *Service) resultHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.RawQuery != "" {
		reply(w, 0, nil, ErrInput)
		return
	}
	j, err := s.resultReady(r.Context(), r.PathValue("id"), r.PathValue("runId"))
	if err != nil {
		reply(w, 0, nil, err)
		return
	}
	var raw json.RawMessage
	err = s.db.QueryRow(r.Context(), `SELECT CASE
      WHEN result->>'contract' = 'dbdr-review-v2' THEN jsonb_build_object(
        'contract',result->'contract','run',result->'run','profile',result->'profile',
        'summary',result->'summary','coverage',result->'coverage','platform_binding',result->'platform_binding',
        'identity',jsonb_build_object('source_sha256',source_sha256,'publication_sha256',publication_sha256))
      ELSE jsonb_build_object(
        'schema_version',result->'schema_version','fixture_kind',result->'fixture_kind','run_id',result->'run_id',
        'status',result->'status','identity',jsonb_build_object('source_sha256',source_sha256,'publication_sha256',publication_sha256),
        'versions',result->'versions','coverage',result->'coverage','metrics',result->'metrics','limitations',result->'limitations')
      END
      FROM report_ai_review_runs WHERE id=$1 AND COALESCE(report_id,upload_id)=$2 AND result IS NOT NULL`, j.ID, j.ReportID).Scan(&raw)
	reply(w, 200, raw, sourceError(err))
}

type itemPage struct {
	Items  []json.RawMessage `json:"items"`
	Total  int               `json:"total"`
	Offset int               `json:"offset"`
	Limit  int               `json:"limit"`
}
type filters struct {
	query, result, priority, kind string
	offset, limit                 int
}

func collectionFilters(raw string, findings bool) (filters, error) {
	out := filters{limit: 20}
	values, err := url.ParseQuery(raw)
	if err != nil {
		return out, ErrInput
	}
	for key, entries := range values {
		if len(entries) != 1 {
			return out, ErrInput
		}
		switch key {
		case "q", "offset", "limit":
		case "result":
			if findings {
				return out, ErrInput
			}
		case "priority", "kind":
			if !findings {
				return out, ErrInput
			}
		default:
			return out, ErrInput
		}
	}
	out.query = values.Get("q")
	out.result = values.Get("result")
	out.priority = values.Get("priority")
	out.kind = values.Get("kind")
	if len([]rune(out.query)) > 120 || strings.ContainsRune(out.query, 0) {
		return out, ErrInput
	}
	if out.result != "" && !hasMode([]string{"FINDING", "NO_FINDING", "UNDETERMINED", "NOT_APPLICABLE", "ERROR", "NOT_EXECUTED"}, out.result) {
		return out, ErrInput
	}
	if out.priority != "" && !hasMode([]string{"P0", "P1", "P2"}, out.priority) {
		return out, ErrInput
	}
	if out.kind != "" && !hasMode([]string{"REPORT_QUALITY", "CONTROL_REVIEW", "PIPELINE_DIAGNOSTIC", "RISK_CANDIDATE"}, out.kind) {
		return out, ErrInput
	}
	if values.Has("offset") {
		out.offset, err = strconv.Atoi(values.Get("offset"))
		if err != nil || out.offset < 0 || out.offset > 100000 {
			return out, ErrInput
		}
	}
	if values.Has("limit") {
		out.limit, err = strconv.Atoi(values.Get("limit"))
		if err != nil || out.limit < 1 || out.limit > 100 {
			return out, ErrInput
		}
	}
	return out, nil
}

// collectionHTTP 用途：分页读取同一结果的发现、账本或缺口。
// 参数：w、r 为原会话网关保护的请求与响应。
// 返回值：无；筛选按固定字段绑定，归属错误不泄露条目。
func (s *Service) collectionHTTP(w http.ResponseWriter, r *http.Request) {
	findings := strings.HasSuffix(r.URL.Path, "/findings")
	query, err := collectionFilters(r.URL.RawQuery, findings)
	if err != nil {
		reply(w, 0, nil, err)
		return
	}
	j, err := s.resultReady(r.Context(), r.PathValue("id"), r.PathValue("runId"))
	if err != nil {
		reply(w, 0, nil, err)
		return
	}
	key := "checks"
	v2Key := "ledger"
	if findings {
		key = "findings"
		v2Key = "issues"
	}
	if strings.HasSuffix(r.URL.Path, "/gaps") {
		key = "gaps"
		v2Key = "gaps"
	}
	// 字段名来自固定白名单，全部筛选值均作为数据库参数传入。
	predicate := ` FROM report_ai_review_runs r CROSS JOIN LATERAL jsonb_array_elements(COALESCE(CASE WHEN r.result->>'contract'='dbdr-review-v2' THEN r.result->'` + v2Key + `' ELSE r.result->'` + key + `' END, '[]'::jsonb)) WITH ORDINALITY a(item,position)
      WHERE r.id=$1 AND COALESCE(r.report_id,r.upload_id)=$2 AND ($3='' OR strpos(lower(item::text),lower($3))>0)
      AND ($4='' OR item->>'result'=$4 OR item->>'status'=$4) AND ($5='' OR item->>'priority'=$5) AND ($6='' OR item->>'kind'=$6)`
	args := []any{j.ID, j.ReportID, query.query, query.result, query.priority, query.kind}
	out := itemPage{Items: []json.RawMessage{}, Offset: query.offset, Limit: query.limit}
	err = s.db.QueryRow(r.Context(), "SELECT count(*)"+predicate, args...).Scan(&out.Total)
	if err == nil {
		var rows pgx.Rows
		rows, err = s.db.Query(r.Context(), "SELECT item"+predicate+" ORDER BY position OFFSET $7 LIMIT $8", append(args, query.offset, query.limit)...)
		if err == nil {
			defer rows.Close()
			for rows.Next() {
				var item json.RawMessage
				if err = rows.Scan(&item); err != nil {
					break
				}
				out.Items = append(out.Items, item)
			}
			if err == nil {
				err = rows.Err()
			}
		}
	}
	reply(w, 200, out, err)
}

// evidenceHTTP 用途：按本次结果来源 ID 回查原文及实际页定位。
// 参数：w、r 为原会话网关保护的请求与响应。
// 返回值：无；未知来源拒绝，不能从输入构造文件路径。
func (s *Service) evidenceHTTP(w http.ResponseWriter, r *http.Request) {
	source := r.PathValue("sourceId")
	if source == "" || len(source) > 4096 || r.URL.RawQuery != "" {
		reply(w, 0, nil, ErrInput)
		return
	}
	j, err := s.resultReady(r.Context(), r.PathValue("id"), r.PathValue("runId"))
	if err != nil {
		reply(w, 0, nil, err)
		return
	}
	var raw json.RawMessage
	err = s.db.QueryRow(r.Context(), `SELECT a FROM report_ai_review_runs r CROSS JOIN LATERAL jsonb_array_elements(r.result#>'{evidence_index,anchors}') a
      WHERE r.id=$1 AND COALESCE(r.report_id,r.upload_id)=$2 AND a->>'id'=$3`, j.ID, j.ReportID, source).Scan(&raw)
	if err != nil {
		reply(w, 0, nil, sourceError(err))
		return
	}
	var selected anchor
	if json.Unmarshal(raw, &selected) != nil {
		reply(w, 0, nil, ErrConflict)
		return
	}
	out := struct {
		Anchor      json.RawMessage `json:"anchor"`
		OriginalURL string          `json:"originalPdfUrl,omitempty"`
	}{Anchor: raw}
	if selected.SHA == j.SourceSHA256 && selected.Page != nil && *selected.Page > 0 {
		out.OriginalURL = fmt.Sprintf("/api/v1/reports/%s/ai-review/runs/%s/original#page=%d", j.ReportID, j.ID, *selected.Page)
	}
	reply(w, 200, out, nil)
}

// originalHTTP 用途：鉴权并核对冻结原件摘要后提供 PDF 字节。
// 参数：w、r 为原会话网关保护的请求与响应。
// 返回值：无；支持 Range，响应携带已核对的冻结原件摘要。
func (s *Service) originalHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.RawQuery != "" {
		reply(w, 0, nil, ErrInput)
		return
	}
	file, j, err := s.Original(r.Context(), r.PathValue("id"), r.PathValue("runId"))
	if err != nil {
		reply(w, 0, nil, err)
		return
	}
	defer file.Close()
	w.Header().Set("Content-Type", "application/pdf")
	w.Header().Set("Content-Disposition", "inline; filename=report.pdf")
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("X-Report-SHA256", j.SourceSHA256)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	http.ServeContent(w, r, "report.pdf", j.CreatedAt, file)
}

// markdownHTTP 用途：下载 v2 审核器产出的中文 Markdown 审读件（review-zh.md）。
func (s *Service) markdownHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.RawQuery != "" {
		reply(w, 0, nil, ErrInput)
		return
	}
	j, err := s.resultReady(r.Context(), r.PathValue("id"), r.PathValue("runId"))
	if err != nil {
		reply(w, 0, nil, err)
		return
	}
	if s.root == "" || !validID(j.ID) {
		reply(w, 0, nil, ErrNotFound)
		return
	}
	mdPath := filepath.Join(s.directory(j.ID), "result", "review-zh.md")
	data, err := readLimited(mdPath, 16<<20)
	if err != nil {
		reply(w, 0, nil, sourceError(err))
		return
	}
	w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=\"review-%s.md\"", j.ID[:8]))
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

// eventsHTTP 用途：返回指定任务已持久化的阶段事件。
// 参数：w、r 为原会话网关保护的请求与响应。
// 返回值：无；不合并其他报告、任务或私有模型日志。
func (s *Service) eventsHTTP(w http.ResponseWriter, r *http.Request) {
	j, err := s.Get(r.Context(), r.PathValue("id"), r.PathValue("runId"))
	if err != nil {
		reply(w, 0, nil, err)
		return
	}
	if r.URL.RawQuery != "" {
		reply(w, 0, nil, ErrInput)
		return
	}
	items, err := s.readRunEvents(r.Context(), j.ID)
	reply(w, 200, struct {
		Items []reviewStageEvent `json:"items"`
	}{items}, err)
}
