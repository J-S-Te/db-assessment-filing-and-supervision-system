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

// TestAuditMatrixRejectsRuleCycle 用途 验证 YAML 规则依赖环在启动解析阶段被拒绝。
// 参数 t 为修改内置矩阵依赖的测试上下文。
// 返回值 无。
func TestAuditMatrixRejectsRuleCycle(t *testing.T) {
	source := strings.Replace(string(embeddedAuditMatrix),
		"- {id: object_number, group: identity, terminal: semantic, blocking: true}",
		"- {id: object_number, group: identity, terminal: semantic, blocking: true, depends_on: [system_information]}", 1)
	if _, err := parseAuditMatrix([]byte(source)); err == nil || !strings.Contains(err.Error(), "环") {
		t.Fatalf("规则环必须在启动时拒绝，实际为 %v", err)
	}
}

// TestAuditMatrixRejectsUnknownRuleDependency 用途 验证不存在的前置规则 ID 不会被静默忽略。
// 参数 t 为修改内置矩阵依赖的测试上下文。
// 返回值 无。
func TestAuditMatrixRejectsUnknownRuleDependency(t *testing.T) {
	source := strings.Replace(string(embeddedAuditMatrix),
		"- {id: object_number, group: identity, terminal: semantic, blocking: true}",
		"- {id: object_number, group: identity, terminal: semantic, blocking: true, depends_on: [missing_rule]}", 1)
	if _, err := parseAuditMatrix([]byte(source)); err == nil || !strings.Contains(err.Error(), "不存在") {
		t.Fatalf("未知前置规则必须在启动时拒绝，实际为 %v", err)
	}
}
