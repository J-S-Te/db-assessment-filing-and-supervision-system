package filingaudit

import "testing"

// TestUsageMetricsWiringRecordsPrunedRulesAndSavedTokens 用途 验证本地剪枝和预筛指标进入 Usage。
func TestUsageMetricsWiringRecordsPrunedRulesAndSavedTokens(t *testing.T) {
	ctx := WithUsageMetrics(t.Context(), 7, 1234)
	usage := Usage{}
	applyUsageMetrics(ctx, &usage)
	if usage.PrunedRulesCount != 7 || usage.SavedTokensEst != 1234 {
		t.Fatalf("剪枝/预筛指标未进入用量：%+v", usage)
	}
}
