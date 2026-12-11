package filingaudit

import (
	"strings"
	"testing"
)

// TestProductionDefaultCaseConcurrency 用途 验证只有未显式配置时生产默认单案四路，且不改变复用指纹。
// 参数 t 为配置解析测试上下文。
// 返回值 无。
func TestProductionDefaultCaseConcurrency(t *testing.T) {
	plain := newDeepSeek(defaultDeepSeekConfig(), "fixture")
	defaulted := plain.WithDefaultCaseConcurrency(DefaultCaseModelConcurrency)
	if defaulted == nil || defaulted.config.CaseModelConcurrency != DefaultCaseModelConcurrency ||
		defaulted.provider == nil || defaulted.provider.caseLimit != DefaultCaseModelConcurrency {
		t.Fatalf("未显式配置时应默认单案四路：%+v", defaulted)
	}
	if defaulted.Profile() != plain.Profile() {
		t.Error("调度默认值不得改变检查点复用指纹")
	}
	for _, input := range []string{`{"case_model_concurrency":0}`, `{"case_model_concurrency":3}`} {
		config, err := readDeepSeekConfig(strings.NewReader(input))
		if err != nil {
			t.Fatal(err)
		}
		client := newDeepSeek(config.DeepSeekConfig, "fixture")
		applied := client.WithDefaultCaseConcurrency(DefaultCaseModelConcurrency)
		want := config.CaseModelConcurrency
		if applied.config.CaseModelConcurrency != want {
			t.Fatalf("%s 应保留显式配置 %d，实际 %d", input, want, applied.config.CaseModelConcurrency)
		}
	}
	if nilClient := (*DeepSeek)(nil).WithDefaultCaseConcurrency(DefaultCaseModelConcurrency); nilClient != nil {
		t.Error("空客户端不应被包装")
	}
}
