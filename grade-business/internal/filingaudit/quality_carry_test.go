package filingaudit

import "testing"

// TestBuildAuditConclusionsCarriesConfirmedQualityAsPending 用途 验证 complete 质量未复现上次缺陷时保留待复查。
func TestBuildAuditConclusionsCarriesConfirmedQualityAsPending(t *testing.T) {
	ref := Evidence{AttachmentID: "report", Location: "第 1 段", Quote: "原文"}
	coverage := &Coverage{Quality: &QualityReview{Status: "complete", Findings: []QualityFinding{{
		Category: "classification", Severity: "review", Message: "上次已确认缺陷本次未复现，待复查：定级冲突",
		Evidence: []Evidence{ref}, CarriedOver: true,
	}}}}
	got := BuildAuditConclusions(coverage, nil)
	if len(got) != 1 || got[0].Conclusion != "pending" || !got[0].CarriedOver || got[0].Blocker != "manual" {
		t.Fatalf("上次确认缺陷应保留待复查：%+v", got)
	}
}
