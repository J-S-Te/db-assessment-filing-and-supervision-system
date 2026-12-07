package filingaudit

import "testing"

// TestModelBatchLimitsFallsBackToSafetyCeiling 验证未配置整案额度时改用安全上限。
func TestModelBatchLimitsFallsBackToSafetyCeiling(t *testing.T) {
	limits := (&DeepSeek{}).ModelBatchLimits()
	if limits.Calls != defaultBatchModelCalls || limits.Tokens != defaultBatchTokens {
		t.Fatalf("未配置时应使用安全上限，实际 = %+v", limits)
	}
}

// TestModelBatchLimitsKeepsExplicitValues 验证显式配置的正数仍然生效。
func TestModelBatchLimitsKeepsExplicitValues(t *testing.T) {
	deepseek := &DeepSeek{config: DeepSeekConfig{MaxBatchModelCalls: 12, MaxBatchTokens: 900}}
	limits := deepseek.ModelBatchLimits()
	if limits.Calls != 12 || limits.Tokens != 900 {
		t.Fatalf("显式额度被覆盖，实际 = %+v", limits)
	}
}
