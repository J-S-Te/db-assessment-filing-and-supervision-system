package filingaudit

import (
	"slices"
	"strings"
	"testing"
)

// TestObjectNameReceiptExplainsUnverifiedAssociation 用途 验证归属未证实和原件缺字段时均有可点击的待核说明。
// 参数 t 提供合成的备案表及定级报告。
// 返回值 无。
func TestObjectNameReceiptExplainsUnverifiedAssociation(t *testing.T) {
	formDoc := objectFieldsFixture(t)
	reportDoc, _, reportCell := reportConclusionNameFixture(t, "合成档案系统专网")
	reportDoc.Lines = append(reportDoc.Lines, Line{Location: "合成报告编号", Text: "定级对象编号：260002"})
	for _, scenario := range []struct {
		name         string
		docs         []Document
		excerpts     int
		receiptCount int
	}{
		{"唯一两件实填但编号不同", []Document{formDoc, reportDoc}, 2, 1},
		{"备案表名称无法定位", []Document{
			{Kind: form, AttachmentID: "form-test", FileName: "合成备案表.docx",
				Lines: []Line{{Text: "表二 定级对象情况"}}}, reportDoc,
		}, 1, 1},
		{"多个报告不合并候选依据", []Document{formDoc, reportDoc, {
			Kind: report, AttachmentID: "other-report", FileName: "另一份定级报告.docx", Lines: reportDoc.Lines,
		}}, 1, 3},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			coverage := Coverage{Status: "complete", Subchecks: planIdentitySubchecks(scenario.docs, Unit{})}
			count := 0
			for _, item := range coverage.Subchecks {
				if item.Key != reportConclusionNameField {
					continue
				}
				count++
				if item.Status != "insufficient_evidence" || len(item.Evidence) != scenario.excerpts ||
					!strings.Contains(item.Message, "对象归属待核") {
					t.Fatalf("对象名称应保留具体待核说明和实际可用原文：%+v", item)
				}
				if scenario.receiptCount == 1 && !slices.ContainsFunc(item.Evidence, func(ref Evidence) bool {
					return ref.AttachmentID == reportDoc.AttachmentID && ref.Location == reportCell.Location &&
						ref.Quote == "合成档案系统专网"
				}) {
					t.Fatalf("报告 R14 实填出处丢失：%+v", item)
				}
			}
			if count != scenario.receiptCount {
				t.Fatalf("应有 %d 条对象名称回执，实际 %d", scenario.receiptCount, count)
			}
			recordRequiredFieldGaps(&coverage)
			if coverage.Status != "partial" || !slices.ContainsFunc(coverage.Gaps, func(gap CoverageGap) bool {
				return strings.Contains(gap.Reason, "对象归属待核") && gap.SubcheckKey == reportConclusionNameField &&
					gap.SubcheckScopeKey != "" && gap.SubcheckRuleID == "system_information"
			}) {
				t.Fatalf("覆盖提示应公开具体待核原因：%+v", coverage)
			}
		})
	}
}
