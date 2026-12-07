package precheck

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"

	"grade-business/internal/filingaudit"
)

// resultDigest 用途 对终态规则结论和覆盖范围生成稳定摘要。
// 参数 checks 为已发布的规则结论，coverage 为同一批次的覆盖记录。
// 返回值 64 位十六进制摘要；序列化失败时返回空字符串。
// 约束 只覆盖结论与覆盖，不包含由二者派生的问题列表。
func resultDigest(checks []filingaudit.Result, coverage *filingaudit.Coverage) string {
	payload := struct {
		Checks   []filingaudit.Result  `json:"checks"`
		Coverage *filingaudit.Coverage `json:"coverage"`
	}{Checks: checks, Coverage: coverage}
	raw, err := json.Marshal(payload)
	if err != nil {
		return ""
	}
	return fmt.Sprintf("%x", sha256.Sum256(raw))
}
