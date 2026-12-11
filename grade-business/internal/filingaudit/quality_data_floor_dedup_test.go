package filingaudit

import (
	"slices"
	"testing"
)

// TestQualityDataFloorDeduplicatesSameFinding 用途 验证同对象的等级下限只发布一次。
// 参数 t 为 Go 测试环境。
// 返回值 无。
func TestQualityDataFloorDeduplicatesSameFinding(t *testing.T) {
	doc := Document{AttachmentID: "report", FileName: "报告.docx", ScopeID: "target", Kind: report}
	data := doc.evidenceAt("第 8 段", "业务记录属于重要数据")
	matrix := doc.evidenceAt("第 19 段", "第二级")
	narrative := doc.evidenceAt("第 16 段", "最终安全保护等级确定为第二级")
	issue := Issue{ID: "floor", RuleID: "protection_level", CheckKey: finalDataFloorField,
		Source: "local_rules", Kind: "defect", Status: "confirmed", Expected: "第三级", Actual: "第二级",
		Message: "重要数据触发本项目下限第三级，实填第二级", Evidence: []Evidence{data, matrix}}
	for _, tc := range []struct {
		name, reason, overrideScope string
		want                        int
	}{
		{"同一对象同一下限和最终等级", "业务记录为重要数据，至少第三级，实际定为第二级。", "", 1},
		{"另一对象", "业务记录为重要数据，至少第三级，实际定为第二级。", "other", 2},
		{"不同下限", "业务记录为核心数据，至少第四级，实际定为第二级。", "", 2},
		{"独立等级规则", "正文说第二级，备案表选择第三级。", "", 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			refs := []Evidence{data, narrative}
			if tc.overrideScope != "" {
				refs[0].ScopeID, refs[1].ScopeID = tc.overrideScope, tc.overrideScope
			}
			coverage := &Coverage{Quality: &QualityReview{Findings: []QualityFinding{{
				Category: "classification", Type: "fact_conflict", Severity: "defect",
				Message: tc.reason, Evidence: refs,
			}}}}
			result := BuildAuditConclusions(coverage, []Issue{issue}, doc)
			if len(result) != tc.want || !slices.ContainsFunc(result, func(item AuditConclusion) bool {
				return item.CheckKey == finalDataFloorField && len(item.Evidence) == 2
			}) {
				t.Fatalf("应保留确定性结论并仅合并同一个事实，实际=%+v", result)
			}
		})
	}
}
