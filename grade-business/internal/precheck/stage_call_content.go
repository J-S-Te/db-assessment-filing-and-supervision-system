package precheck

import (
	"errors"
	"net/http"

	"github.com/jackc/pgx/v5"

	"grade-business/internal/filingaudit"
	"grade-business/internal/httpx"
)

// stageCallContentHTTP 用途 在所选备案、批次、阶段内单独读取一次实际调用的脱敏正文。
// 参数 w 为响应，r 为包含备案、批次、阶段和请求编号的授权请求。
// 返回值 无。跨备案、批次、阶段或未留正文的请求按不存在处理。
func (s *Service) stageCallContentHTTP(w http.ResponseWriter, r *http.Request) {
	stages, call := r.URL.Query()["stage"], r.PathValue("callId")
	if len(stages) != 1 || !modelDetailStage(stages[0]) || len(call) == 0 || len(call) > 80 {
		httpx.Error(w, http.StatusBadRequest, "invalid_input", "请选择有效的 AI 调用")
		return
	}
	jobID := r.PathValue("jobId")
	if jobID == "latest" {
		jobID = ""
	}
	filing, ctx := r.PathValue("id"), r.Context()
	job, err := s.get(ctx, filing, jobID, true)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			httpx.Error(w, http.StatusNotFound, "not_found", "未找到该备案预审任务")
		} else {
			httpx.Error(w, http.StatusInternalServerError, "internal_error", "暂时无法读取预审任务")
		}
		return
	}
	var result struct {
		Content          filingaudit.ModelCallContent `json:"content"`
		Validation       string                       `json:"validation"`
		ValidationReason string                       `json:"validationReason,omitempty"`
	}
	err = s.pool.QueryRow(ctx, `SELECT call_content,validation_status,COALESCE(call_trace->>'validationReason','')
		FROM filing_precheck_ai_usage WHERE filing_id=$1 AND job_id=$2 AND stage=$3
		  AND call_trace->>'callId'=$4 AND call_content IS NOT NULL
		  AND (http_status IS NOT NULL OR call_trace->>'requestSentUnixMs' ~ '^[1-9][0-9]{0,15}$')
		ORDER BY id LIMIT 1`, filing, job.ID, stages[0], call).
		Scan(&result.Content, &result.Validation, &result.ValidationReason)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		httpx.Error(w, http.StatusNotFound, "not_found", "该次调用无已留存的正文")
	case err != nil:
		httpx.Error(w, http.StatusInternalServerError, "internal_error", "暂时无法读取调用正文")
	default:
		httpx.JSON(w, http.StatusOK, result)
	}
}
