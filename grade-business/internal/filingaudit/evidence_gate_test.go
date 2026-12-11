package filingaudit

import (
	"strings"
	"testing"
)

// TestEnforceEvidenceBoundResults 验证没有直接引文的确定性结论降为待核实。
func TestEnforceEvidenceBoundResults(t *testing.T) {
	proof := Evidence{AttachmentID: "att-1", FileName: "备案表.doc", Location: "第 1 段", Quote: "定级对象编号：26001"}
	for _, tc := range []struct {
		name     string
		status   string
		evidence []Evidence
		want     string
	}{
		{"有直接引文的通过保持", "pass", []Evidence{proof}, "pass"},
		{"无引文的通过降为待核实", "pass", nil, "manual"},
		{"无引文的不通过保留并标注位置", "fail", nil, "fail"},
		{"无引文的不适用降为待核实", "not_applicable", nil, "manual"},
		{"待核实保持不变", "manual", nil, "manual"},
		{"仅图像位置不算直接引文", "pass", []Evidence{{Kind: "image_location", Quote: "人工批准"}}, "manual"},
		{"空引文不算直接依据", "pass", []Evidence{{AttachmentID: "att-1", Location: "第 1 段", Quote: "  "}}, "manual"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			results := []Result{{RuleID: "seals", Status: tc.status, Message: "原结论。", Evidence: tc.evidence}}
			got := EnforceEvidenceBoundResults(results)[0]
			if got.Status != tc.want {
				t.Fatalf("状态为 %s，期望 %s", got.Status, tc.want)
			}
			if tc.status != "manual" && tc.want == "manual" && !strings.Contains(got.Message, "原件依据") {
				t.Fatalf("降级说明缺少依据提示：%q", got.Message)
			}
			if tc.status == "manual" && got.Message != "原结论。" {
				t.Fatalf("原本待核的结论不应改写说明：%q", got.Message)
			}
			if tc.status == "fail" && tc.want == "fail" && !strings.Contains(got.Message, "引文位置待人工核对") {
				t.Fatalf("无引文缺陷必须保留并标注位置：%q", got.Message)
			}
			if tc.want != "manual" && tc.status != "fail" && got.Message != "原结论。" {
				t.Fatalf("有依据的结论不应改写说明：%q", got.Message)
			}
		})
	}
}

// TestAttachUnlocatedDefectGaps 用途 验证保留的模型缺陷会形成可见的字段待核缺口。
// 参数 t 为单元测试上下文。
// 返回值 无。
func TestAttachUnlocatedDefectGaps(t *testing.T) {
	coverage := &Coverage{Status: "complete"}
	checks := []Result{{RuleID: "business_description", Status: "fail", CheckKeys: []string{"filing_business_description"},
		Message: "报告新增未申报业务，引文位置待人工核对。", Evidence: []Evidence{{AttachmentID: "report", Location: "第 108 段", Quote: "新增对外互联网招聘门户"}}}}
	AttachUnlocatedDefectGaps(checks, coverage)
	if len(coverage.Gaps) != 1 || coverage.Gaps[0].Kind != GapKindFieldUnverified ||
		coverage.Gaps[0].SubcheckRuleID != "business_description" || coverage.Gaps[0].SubcheckKey != "filing_business_description" {
		t.Fatalf("缺陷位置待核缺口未正确生成：%+v", coverage.Gaps)
	}
}
