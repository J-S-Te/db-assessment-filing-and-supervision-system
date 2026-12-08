package filingaudit

import (
	"strings"
	"testing"
)

// TestAuditMatrixRejectsUnregisteredContract 用途 确保启动时拒绝配置中没有执行策略的适用条件。
// 参数 t 为读取内置规则矩阵的测试上下文。
// 返回值 无，配置错误若没有被拦截则测试失败。
func TestAuditMatrixRejectsUnregisteredContract(t *testing.T) {
	bad := strings.Replace(string(embeddedAuditMatrix), "when: filing_form", "when: unknown_condition", 1)
	if _, err := parseAuditMatrix([]byte(bad)); err == nil || !strings.Contains(err.Error(), "unknown_condition") {
		t.Fatalf("应指出未注册的适用条件，实际为 %v", err)
	}
}

// TestAuditMatrixLocalCheckpointUsesExistingExecutor 用途 验证新增地方子项可直接沿用语义执行模式。
// 参数 t 为验证本地扩展配置的测试上下文。
// 返回值 无，新增不含自定义 Go 函数的规则子项无法登记时失败。
func TestAuditMatrixLocalCheckpointUsesExistingExecutor(t *testing.T) {
	source := string(embeddedAuditMatrix) + "\n  - {rule: assets, id: local_site_description, mode: AI_SEMANTIC, bundle: B, when: classification_report, report: R02-02}\n"
	matrix, err := parseAuditMatrix([]byte(source))
	if err != nil || len(matrix.Checkpoints) != len(checkpointRegistry)+1 {
		t.Fatalf("地方子项应沿用语义执行器，实际为 %v", err)
	}
}
