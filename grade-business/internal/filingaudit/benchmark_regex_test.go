package filingaudit

import (
	"strconv"
	"testing"
)

// BenchmarkValidCheckKey 用途 测量模型检查点标识校验的固定开销。
func BenchmarkValidCheckKey(b *testing.B) {
	keys := make([]string, 512)
	for index := range keys {
		keys[index] = "object_number.count_" + strconv.Itoa(index)
	}
	b.ReportAllocs()
	for range b.N {
		for _, key := range keys {
			_ = validCheckKey(key)
		}
	}
}

// BenchmarkIssueTextBigrams 用途 测量问题去重时说明规范化的正则开销。
func BenchmarkIssueTextBigrams(b *testing.B) {
	messages := make([]string, 256)
	for index := range messages {
		messages[index] = "第 12 段 定级报告 R14 最终安全保护等级为第三级，与备案表表一 14 不一致，请核对。" +
			strconv.Itoa(index)
	}
	b.ReportAllocs()
	for range b.N {
		for _, message := range messages {
			_ = issueTextBigrams(message)
		}
	}
}
