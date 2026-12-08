package filingaudit

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

// TestCompletionSamplingAndTopologyPrompt 用途 校验文本和视觉共用请求的采样及拓扑提示边界。
// 参数 t 为独立单元测试上下文。
// 返回值 无，采样不固定或提示携带预设设备时失败。
func TestCompletionSamplingAndTopologyPrompt(t *testing.T) {
	wire, err := json.Marshal(completionInput{Model: "deepseek-flash"})
	if err != nil {
		t.Fatal(err)
	}
	var values map[string]any
	if err := json.Unmarshal(wire, &values); err != nil {
		t.Fatal(err)
	}
	if values["temperature"] != float64(0) || values["top_p"] != float64(1) {
		t.Fatalf("发送的实际采样参数未锁定：%s", wire)
	}
	for _, name := range []string{"云FW", "云WAP", "SBC网关"} {
		if strings.Contains(topologyVisionInstructions, name) {
			t.Fatal("通用拓扑提示污染其他对象")
		}
	}
}

// TestRuleSummaryWithAllReceiptsChecked 用途 验证安全保护等级的结论由实际覆盖状态裁定。
// 参数 t 为独立单元测试上下文。
// 返回值 无，已结清仍判待核或丢掉其他待核原因时失败。
func TestRuleSummaryWithAllReceiptsChecked(t *testing.T) {
	const rule = "protection_level"
	pass := AuditSubcheck{RuleID: rule, Key: "report_final_level", Status: "checked",
		Message: "已核对最终等级", Evidence: []Evidence{{AttachmentID: "report", Location: "第 16 段", Quote: "第二级"}}}
	checks := []Result{{RuleID: rule, Status: "manual", Message: pass.Message, Evidence: pass.Evidence}}
	coverage := &Coverage{Subchecks: []AuditSubcheck{pass}, Status: "complete"}
	ReconcileTerminalAuditSummary(checks, coverage, nil)
	if checks[0].Status != "pass" {
		t.Fatalf("已完成子项未清除范围占位：%+v", checks[0])
	}
	checks[0].Status = "manual"
	coverage.Subchecks = append(coverage.Subchecks, AuditSubcheck{RuleID: rule, Key: "matrix", Status: "insufficient_evidence", Message: "系统服务矩阵的标记未能辨认"})
	ReconcileTerminalAuditSummary(checks, coverage, nil)
	if checks[0].Status != "manual" || !strings.HasPrefix(checks[0].Message, "【待核实】系统服务矩阵的标记未能辨认") {
		t.Fatalf("应保留真正待核项并首先说明原因：%+v", checks[0])
	}
}

// TestAuditSnapshotRoundTrip 用途 核对整案模型缓存保留业务归并使用的内部范围和裁决。
// 参数 t 为独立的编码测试上下文。
// 返回值 无，回放丢失证据、问题状态或适用性时失败。
func TestAuditSnapshotRoundTrip(t *testing.T) {
	ref := Evidence{AttachmentID: "report", Location: "第 9 段", Quote: "第二级"}
	finding := reviewFinding{Kind: "compare", Text: "核对级别", Evidence: []Evidence{ref}}
	result := BatchResult{comparisonFinished: true,
		Checks: []Result{{RuleID: "protection_level", structuredOnly: true,
			findings: []reviewFinding{finding}, topologyObservations: []Evidence{ref}}},
		Coverage: &Coverage{Subchecks: []AuditSubcheck{{target: ref, partial: true, finding: finding,
			certificateReading: "号码格式待核"}}, Gaps: []CoverageGap{{visualRule: "assets", visualRegion: "图像标记"}}},
	}
	raw, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	var saved BatchResult
	if err = json.Unmarshal(raw, &saved); err != nil || !reflect.DeepEqual(saved, result) {
		t.Fatalf("缓存回放丢失内部结论：%v，原值=%+v，回放=%+v", err, result, saved)
	}
}
