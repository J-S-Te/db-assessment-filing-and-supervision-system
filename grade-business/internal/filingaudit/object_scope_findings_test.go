package filingaudit

import "strings"

import "testing"

// TestEnforceObjectScopedFindingsDropsOtherObjectEvidence 用途 验证对象可识别的发现只保留该对象证据，缺证降待核。
// 参数 t 为合成双对象材料测试上下文。
// 返回值 无。
func TestEnforceObjectScopedFindingsDropsOtherObjectEvidence(t *testing.T) {
	formA := goldenForm("26001", "甲业务系统", "第二级", [4]string{"1个", "0个", "0个", "0个"})
	reportA := goldenReport("26001", "甲业务系统", "第二级", "", false)
	formB := goldenForm("26002", "乙业务系统", "第三级", [4]string{"0个", "1个", "0个", "0个"})
	reportB := goldenReport("26002", "乙业务系统", "第二级", "第四级", true)
	docs := []Document{formA, reportA, formB, reportB}
	formARef := formA.evidenceAt(formA.Lines[0].Location, formA.Lines[0].Text)
	reportBRef := reportB.evidenceAt(reportB.Lines[0].Location, reportB.Lines[0].Text)
	checks := []Result{{RuleID: "protection_level", Status: "fail", findings: []reviewFinding{
		{Kind: "cross_defect", Code: "R14", Subject: "26002", Text: "乙对象最终等级冲突",
			Evidence: []Evidence{formARef, reportBRef}},
		{Kind: "cross_defect", Code: "R14", Subject: "26002", Text: "乙对象单边引用甲材料",
			Evidence: []Evidence{formARef}},
	}}}
	enforceObjectScopedFindings(checks, docs)
	multi := checks[0].findings[0]
	if multi.Kind != "pending" || len(multi.Evidence) != 1 || multi.Evidence[0].AttachmentID != reportBRef.AttachmentID {
		t.Fatalf("越对象引用应丢弃证据并整体降待核：%+v", multi)
	}
	single := checks[0].findings[1]
	if single.Kind != "pending" || len(single.Evidence) != 0 || !strings.Contains(single.Text, "引用包含其他定级对象") {
		t.Fatalf("单边引用甲材料时应降为待核：%+v", single)
	}
}

// TestEnforceObjectScopedFindingsKeepsUnknownSubject 用途 验证对象标识无法识别时保持原证据。
// 参数 t 为材料测试上下文。
// 返回值 无。
func TestEnforceObjectScopedFindingsKeepsUnknownSubject(t *testing.T) {
	formA := goldenForm("26001", "甲业务系统", "第二级", [4]string{"1个", "0个", "0个", "0个"})
	ref := formA.evidenceAt(formA.Lines[0].Location, formA.Lines[0].Text)
	checks := []Result{{RuleID: "protection_level", Status: "fail", findings: []reviewFinding{
		{Kind: "cross_defect", Text: "主体不明的问题", Evidence: []Evidence{ref}},
	}}}
	enforceObjectScopedFindings(checks, []Document{formA})
	if len(checks[0].findings[0].Evidence) != 1 || checks[0].findings[0].Kind != "cross_defect" {
		t.Fatalf("主体无法识别时不应改写证据：%+v", checks[0].findings[0])
	}
}

// TestEnforceObjectScopedIssuesDowngradesCrossObject 用途 验证问题卡越对象引用被丢弃并整体降待核。
func TestEnforceObjectScopedIssuesDowngradesCrossObject(t *testing.T) {
	formA := goldenForm("26001", "甲业务系统", "第二级", [4]string{"1个", "0个", "0个", "0个"})
	reportB := goldenReport("26002", "乙业务系统", "第二级", "第四级", true)
	formRef := formA.evidenceAt(formA.Lines[0].Location, formA.Lines[0].Text)
	reportRef := reportB.evidenceAt(reportB.Lines[0].Location, reportB.Lines[0].Text)
	docs := []Document{formA, reportB}
	issues := []Issue{
		{RuleID: "protection_level", Status: "confirmed", Kind: "cross_defect", Subject: "26002",
			Message: "乙对象最终等级冲突", Evidence: []Evidence{formRef, reportRef}},
		{RuleID: "protection_level", Status: "confirmed", Kind: "cross_defect", Subject: "未知",
			Message: "主体不明", Evidence: []Evidence{formRef, reportRef}},
	}
	got := enforceObjectScopedIssues(issues, docs)
	if got[0].Kind != "pending" || got[0].Status != "pending" || len(got[0].Evidence) != 1 ||
		got[0].Evidence[0].AttachmentID != reportRef.AttachmentID {
		t.Fatalf("越对象问题卡应丢弃甲证据并整体降待核：%+v", got[0])
	}
	if got[1].Kind != "cross_defect" || got[1].Status != "confirmed" {
		t.Fatalf("主体无法识别时不应改写：%+v", got[1])
	}
}

// TestEnforceObjectScopedIssuesBlocksSubjectlessCrossObject 用途 主体缺失时也不得用多对象证据支撑问题卡。
func TestEnforceObjectScopedIssuesBlocksSubjectlessCrossObject(t *testing.T) {
	formA := goldenForm("26001", "甲业务系统", "第二级", [4]string{"1个", "0个", "0个", "0个"})
	reportB := goldenReport("26002", "乙业务系统", "第二级", "第四级", true)
	issues := []Issue{
		{RuleID: "protection_level", Status: "confirmed", Kind: "cross_defect", Subject: "",
			Message: "对象不明", Evidence: []Evidence{{AttachmentID: formA.AttachmentID},
				{AttachmentID: reportB.AttachmentID}}},
		{RuleID: "protection_level", Status: "confirmed", Kind: "cross_defect", Subject: "",
			Message: "单对象", Evidence: []Evidence{{AttachmentID: formA.AttachmentID}}},
	}
	got := enforceObjectScopedIssues(issues, []Document{formA, reportB})
	if got[0].Kind != "pending" || got[0].Status != "pending" || len(got[0].Evidence) != 0 {
		t.Fatalf("多对象证据且主体缺失应整体降待核：%+v", got[0])
	}
	if got[1].Kind != "cross_defect" || got[1].Status != "confirmed" {
		t.Fatalf("单对象证据不应改写：%+v", got[1])
	}
}

// TestEnforceObjectScopedFindingsBlocksSubjectlessCrossObject 用途 主体缺失的发现也不得由多对象证据支撑。
func TestEnforceObjectScopedFindingsBlocksSubjectlessCrossObject(t *testing.T) {
	formA := goldenForm("26001", "甲业务系统", "第二级", [4]string{"1个", "0个", "0个", "0个"})
	reportB := goldenReport("26002", "乙业务系统", "第二级", "第四级", true)
	checks := []Result{{findings: []reviewFinding{
		{Subject: "", Kind: "defect", Text: "对象不明", Evidence: []Evidence{{AttachmentID: formA.AttachmentID}, {AttachmentID: reportB.AttachmentID}}},
		{Subject: "未知", Kind: "defect", Text: "主体未知", Evidence: []Evidence{{AttachmentID: formA.AttachmentID}, {AttachmentID: reportB.AttachmentID}}},
	}}}
	enforceObjectScopedFindings(checks, []Document{formA, reportB})
	if got := checks[0].findings[0]; got.Kind != "pending" || len(got.Evidence) != 0 {
		t.Fatalf("跨对象且主体缺失应整体降待核：%+v", got)
	}
	if got := checks[0].findings[1]; got.Kind != "defect" {
		t.Fatalf("未知非空主体不应改写：%+v", got)
	}
}
