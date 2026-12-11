package precheck

import (
	"context"
	"log/slog"
	"time"
)

const modelUsageSummarySQL = `
WITH calls AS (
	SELECT stage, usage_reported, cache_reported, prompt_tokens, completion_tokens,
	       reasoning_tokens, prompt_cache_hit_tokens, prompt_cache_miss_tokens, duration_ms,
	       usage_reported AND call_trace @> '{"reasoningReported":true}'::jsonb AS reasoning_reported,
	       (call_trace->>'textInputBytes')::bigint AS input_bytes,
	       (call_trace->>'evidenceSourceCount')::bigint AS evidence_sources,
	       (call_trace->>'imageCount')::bigint AS image_count,
	       pruned_rules_count, saved_tokens_est
	  FROM filing_precheck_ai_usage
	 WHERE job_id=$1
)
SELECT COALESCE(stage, 'all'), count(*),
       count(*) FILTER (WHERE NOT usage_reported),
       count(*) FILTER (WHERE NOT reasoning_reported),
       count(*) FILTER (WHERE NOT cache_reported),
       COALESCE(sum(prompt_tokens) FILTER (WHERE usage_reported), 0),
       COALESCE(sum(completion_tokens) FILTER (WHERE usage_reported), 0),
       COALESCE(sum(completion_tokens - reasoning_tokens) FILTER (WHERE reasoning_reported), 0),
       COALESCE(sum(reasoning_tokens) FILTER (WHERE reasoning_reported), 0),
       COALESCE(sum(prompt_cache_hit_tokens) FILTER (WHERE cache_reported), 0),
       COALESCE(sum(prompt_cache_miss_tokens) FILTER (WHERE cache_reported), 0),
       COALESCE(sum(input_bytes), 0), count(input_bytes),
       COALESCE(sum(evidence_sources), 0), count(evidence_sources),
       COALESCE(sum(image_count), 0), COALESCE(sum(duration_ms), 0),
       COALESCE(sum(pruned_rules_count), 0), COALESCE(sum(saved_tokens_est), 0)
  FROM calls
 GROUP BY GROUPING SETS ((), (stage))
 ORDER BY GROUPING(stage) DESC, stage`

type modelUsageTotals struct {
	Stage                 string `json:"stage"`
	Calls                 int64  `json:"calls"`
	UsageUnknownCalls     int64  `json:"usageUnknownCalls"`
	ReasoningUnknownCalls int64  `json:"reasoningUnknownCalls"`
	CacheUnknownCalls     int64  `json:"cacheUnknownCalls"`
	InputTokens           int64  `json:"inputTokens"`
	CompletionTokens      int64  `json:"completionTokens"`
	OutputTokens          int64  `json:"outputTokens"`
	ReasoningTokens       int64  `json:"reasoningTokens"`
	CacheHitTokens        int64  `json:"cacheHitTokens"`
	CacheMissTokens       int64  `json:"cacheMissTokens"`
	TextInputBytes        int64  `json:"textInputBytes"`
	TextMeasuredCalls     int64  `json:"textMeasuredCalls"`
	EvidenceSources       int64  `json:"evidenceSources"`
	EvidenceMeasuredCalls int64  `json:"evidenceMeasuredCalls"`
	ImageCount            int64  `json:"imageCount"`
	RequestDurationMS     int64  `json:"requestDurationMs"`
	PrunedRulesCount      int64  `json:"prunedRulesCount"`
	SavedTokensEst        int64  `json:"savedTokensEst"`
}

// loadModelUsageSummary 用途 读取本批实际模型调用的整案和阶段合计。
// 参数 ctx 为有时限的独立统计查询上下文。
// 返回值 第一项为整案、其余为各阶段，或读取失败的错误。
func (run *aiExecution) loadModelUsageSummary(ctx context.Context) ([]modelUsageTotals, error) {
	rows, err := run.service.pool.Query(ctx, modelUsageSummarySQL, run.job)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var totals []modelUsageTotals
	for rows.Next() {
		var item modelUsageTotals
		err := rows.Scan(&item.Stage, &item.Calls, &item.UsageUnknownCalls,
			&item.ReasoningUnknownCalls, &item.CacheUnknownCalls, &item.InputTokens, &item.CompletionTokens,
			&item.OutputTokens, &item.ReasoningTokens, &item.CacheHitTokens, &item.CacheMissTokens,
			&item.TextInputBytes, &item.TextMeasuredCalls, &item.EvidenceSources,
			&item.EvidenceMeasuredCalls, &item.ImageCount, &item.RequestDurationMS,
			&item.PrunedRulesCount, &item.SavedTokensEst)
		if err != nil {
			return nil, err
		}
		totals = append(totals, item)
	}
	return totals, rows.Err()
}

// highModelCallThreshold 是单批模型调用次数的关注阈值。
// 正常批次在 20–45 次以内，超过该值通常意味着输出截断、反复续审或材料异常。
const highModelCallThreshold int64 = 50

// highModelCallBatch 用途 判断单批模型调用次数是否超过关注阈值。
// 参数 calls 为该批次累计模型调用次数。
// 返回值 超过阈值时为真。
func highModelCallBatch(calls int64) bool { return calls > highModelCallThreshold }

// logModelUsageSummary 用途 在完成批次后记录整案及分阶段可核验的模型用量。
// 参数 ctx 为后台批次执行上下文。
// 返回值 无，统计读取失败时只告警，不影响已经完成的批次。
func (run *aiExecution) logModelUsageSummary(ctx context.Context) {
	if run == nil || run.service.pool == nil {
		return
	}
	summaryCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()
	totals, err := run.loadModelUsageSummary(summaryCtx)
	if err != nil {
		slog.WarnContext(ctx, "备案预审模型用量汇总暂时无法读取", "jobId", run.job)
		return
	}
	if len(totals) != 0 {
		slog.InfoContext(ctx, "备案预审模型用量汇总", "jobId", run.job, "total", totals[0], "stages", totals[1:])
		// 单批调用次数偏高通常意味着输出截断或反复续审，提前在日志里标出来。
		if highModelCallBatch(totals[0].Calls) {
			slog.WarnContext(ctx, "备案预审单批模型调用次数偏高", "jobId", run.job,
				"calls", totals[0].Calls, "threshold", highModelCallThreshold)
		}
	}
}
