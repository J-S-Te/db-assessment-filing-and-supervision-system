package filingaudit

import (
	"context"
	"slices"
)

// expectedCheckKeysKey 保存本次请求必须返回的检查点集合。
type expectedCheckKeysKey struct{}

// withExpectedCheckKeys 用途 为一次模型请求绑定精确 checkKey 集合。
// 参数 ctx、keys 为上下文与本次 pendingChecks 的检查点。
// 返回值 携带期望集合的上下文。
func withExpectedCheckKeys(ctx context.Context, keys []string) context.Context {
	keys = slices.DeleteFunc(slices.Clone(keys), func(key string) bool { return key == "" })
	return context.WithValue(ctx, expectedCheckKeysKey{}, keys)
}

// expectedCheckKeys 用途 读取本次请求必须返回的检查点集合。
// 参数 ctx 为模型请求上下文。
// 返回值 去重后的 checkKey；未绑定时为空。
func expectedCheckKeys(ctx context.Context) []string {
	keys, _ := ctx.Value(expectedCheckKeysKey{}).([]string)
	return slices.Clone(keys)
}

// pendingCheckKeys 用途 提取 pendingChecks 的 checkKey 并去重。
// 参数 checks 为本次发送的待核动作。
// 返回值 按发送顺序排列的检查点。
func pendingCheckKeys(checks []ModelPendingCheck) []string {
	keys := make([]string, 0, len(checks))
	for _, check := range checks {
		if check.CheckKey != "" && !slices.Contains(keys, check.CheckKey) {
			keys = append(keys, check.CheckKey)
		}
	}
	return keys
}

// appendUniqueStrings 用途 按原顺序合并不重复的字符串。
// 参数 existing、incoming 为已有和新增值。
// 返回值 去重后的列表。
func appendUniqueStrings(existing []string, incoming ...string) []string {
	for _, value := range incoming {
		if value != "" && !slices.Contains(existing, value) {
			existing = append(existing, value)
		}
	}
	return existing
}

// validateExpectedCheckKeys 用途 核对模型返回的检查点与本次待核集合完全一致。
// 参数 results 为已核验规则结果，expected 为本次发送的检查点。
// 返回值 缺项为 incomplete，越界为 invalid；一致时为空。
func validateExpectedCheckKeys(results []Result, expected []string) error {
	if len(expected) == 0 {
		return nil
	}
	want := make(map[string]bool, len(expected))
	for _, key := range expected {
		want[key] = true
	}
	seen := make(map[string]bool, len(results))
	for _, result := range results {
		for _, key := range result.CheckKeys {
			seen[key] = true
		}
	}
	for key := range want {
		if !seen[key] {
			return modelIncomplete
		}
	}
	for key := range seen {
		if !want[key] {
			return modelInvalid
		}
	}
	return nil
}

// resultsUseCheckKeys 用途 判断模型本轮是否按 checkKey 协议返回。
// 参数 results 为已核验规则结果。
// 返回值 任一结果使用非规则标识的 checkKey 时为真。
func resultsUseCheckKeys(results []Result) bool {
	for _, result := range results {
		for _, key := range result.CheckKeys {
			if key != "" && key != result.RuleID {
				return true
			}
		}
	}
	return false
}

// validateScopedItemsWithKeys 用途 在范围和格式校验后核对精确 checkKey 集合。
// 参数 raw、sources、rules、expected 为回包、来源、规则和检查点集合。
// 返回值 已核验规则结果或范围/集合错误。
func validateScopedItemsWithKeys(raw []byte, sources []preparedSource, rules []Rule, expected []string) ([]Result, error) {
	results, err := validateScopedItems(raw, sources, rules)
	if err != nil {
		return results, err
	}
	if err := validateUsedCheckKeys(results, expected); err != nil {
		return results, err
	}
	return results, nil
}

// validateUsedCheckKeys 用途 只在模型实际使用检查点协议时核对集合是否完全一致。
// 参数 results、expected 为已校验结果和本轮发送的检查点。
// 返回值 未使用协议时为空，否则为缺项或越界错误。
func validateUsedCheckKeys(results []Result, expected []string) error {
	if !resultsUseCheckKeys(results) {
		return nil
	}
	return validateExpectedCheckKeys(results, expected)
}

// validateTerminalSummaryItemsWithKeys 用途 终审协议校验后再核对精确 checkKey 集合。
// 参数 raw、sources、rules、expected 为回包、来源、规则和检查点集合。
// 返回值 已核验终审结果或集合错误。
func (d *DeepSeek) validateTerminalSummaryItemsWithKeys(raw []byte, sources []preparedSource,
	rules []Rule, expected []string,
) ([]Result, error) {
	results, err := d.validateTerminalSummaryItems(raw, sources, rules)
	if err != nil {
		return results, err
	}
	if err := validateUsedCheckKeys(results, expected); err != nil {
		return results, err
	}
	return results, nil
}
