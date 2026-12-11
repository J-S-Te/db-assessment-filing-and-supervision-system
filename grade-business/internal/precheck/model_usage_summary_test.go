package precheck

import (
	"testing"

	"grade-business/internal/filingaudit"
)

// TestHighModelCallBatch 验证单批模型调用次数阈值的边界。
// 参数 t 为单元测试上下文。
// 返回值 无。
func TestHighModelCallBatch(t *testing.T) {
	cases := map[int64]bool{0: false, 45: false, 50: false, 51: true, 96: true}
	for calls, want := range cases {
		if got := highModelCallBatch(calls); got != want {
			t.Fatalf("highModelCallBatch(%d) = %v，期望 %v", calls, got, want)
		}
	}
}

// TestModelUsageSummarySeparatesUnknownTokens 用途 验证整案和各阶段分开计入有效回执与缺失值。
// 参数 t 为只使用独立 PostgreSQL schema 和合成计量的测试上下文。
// 返回值 无。
func TestModelUsageSummarySeparatesUnknownTokens(t *testing.T) {
	pool := isolatedPool(t)
	run := &aiExecution{service: &Service{pool: pool},
		job: "00000000-0000-4000-8000-000000000001", claim: "00000000-0000-4000-8000-000000000002"}
	if err := pool.QueryRow(t.Context(), `INSERT INTO business_cases
		(kind,number,system_name,organization_name,assessment_org,level)
		VALUES ('filing','USAGE-SUMMARY-001','合成系统','合成单位','合成机构','2')
		RETURNING id::text`).Scan(&run.filing); err != nil {
		t.Fatal(err)
	}
	fullText, thinText, fullSources, noSources := 240, 70, 2, 0
	run.recordUsage(t.Context(), filingaudit.Usage{
		Stage: filingaudit.ComparingMaterials, Reported: true, CacheReported: true, DurationMS: 150,
		PromptTokens: 20, CompletionTokens: 10, ReasoningTokens: 4, CacheHitTokens: 6, CacheMissTokens: 14,
		PrunedRulesCount: 2, SavedTokensEst: 120,
		Trace: &filingaudit.ModelCallTrace{TextInputBytes: &fullText, EvidenceSourceCount: &fullSources,
			ReasoningReported: true},
	})
	run.recordUsage(t.Context(), filingaudit.Usage{
		Stage: filingaudit.SummarizingReview, Reported: true, PromptTokens: 30, CompletionTokens: 22, DurationMS: 60,
	})
	run.recordUsage(t.Context(), filingaudit.Usage{
		Stage: filingaudit.ComparingMaterials,
		Trace: &filingaudit.ModelCallTrace{TextInputBytes: &thinText, EvidenceSourceCount: &noSources},
	})
	totals, err := run.loadModelUsageSummary(t.Context())
	if err != nil || len(totals) != 3 {
		t.Fatalf("应返回整案与两个阶段的计量，实际 %+v，错误 %v", totals, err)
	}
	all := modelUsageTotals{
		Stage: "all", Calls: 3, UsageUnknownCalls: 1, ReasoningUnknownCalls: 2, CacheUnknownCalls: 2,
		InputTokens: 50, CompletionTokens: 32, OutputTokens: 6, ReasoningTokens: 4, CacheHitTokens: 6, CacheMissTokens: 14,
		TextInputBytes: 310, TextMeasuredCalls: 2, EvidenceSources: 2, EvidenceMeasuredCalls: 2,
		RequestDurationMS: 210, PrunedRulesCount: 2, SavedTokensEst: 120,
	}
	if totals[0] != all || totals[1].Stage != filingaudit.ComparingMaterials ||
		totals[1].Calls != 2 || totals[1].OutputTokens != 6 || totals[1].ReasoningTokens != 4 ||
		totals[2].Stage != filingaudit.SummarizingReview || totals[2].Calls != 1 ||
		totals[2].CompletionTokens != 22 || totals[2].OutputTokens != 0 || totals[2].ReasoningUnknownCalls != 1 {
		t.Fatalf("阶段计量应区分有效计数与未知值，实际 %+v", totals)
	}
}
