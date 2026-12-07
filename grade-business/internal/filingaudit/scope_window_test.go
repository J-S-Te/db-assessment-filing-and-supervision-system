package filingaudit

import "testing"

// TestSingleMaterialManualNotPublished 验证单件阶段的缺另一材料只作为 needs。
func TestSingleMaterialManualNotPublished(t *testing.T) {
	check := Result{RuleID: "protection_level", Status: "manual", SingleMaterial: true,
		Message: "本件未提供定级报告，待比对 R14。"}
	if issues := issuesForCheck(check); len(issues) != 0 {
		t.Fatalf("单件 manual 不应发布问题：%+v", issues)
	}
	check.SingleMaterial = false
	if issues := issuesForCheck(check); len(issues) == 0 {
		t.Fatal("非单件 manual 仍应保留待核事项")
	}
}

// TestRuleRelevantToSources 验证窗口只保留本窗口有目标证据的规则。
func TestRuleRelevantToSources(t *testing.T) {
	source := preparedSource{Prompt: promptSource{ID: "S1", Category: form},
		Ref: Evidence{AttachmentID: "a", Location: "表三"}}
	model := &DeepSeek{auditSubcheckPlan: []AuditSubcheck{{
		RuleID: "protection_level", target: Evidence{AttachmentID: "a", Location: "表三"}}}}
	if !model.ruleRelevantToSources("protection_level", []preparedSource{source}) {
		t.Fatal("目标表三在本窗口时应保留")
	}
	if model.ruleRelevantToSources("protection_level", []preparedSource{{Prompt: promptSource{ID: "S2", Category: form},
		Ref: Evidence{AttachmentID: "a", Location: "表五"}}}) {
		t.Fatal("目标表三不在窗口时应跳过")
	}
}

// TestTerminalCodeMergeKeepsConfirmed 验证代码合并不会丢掉已验证的失败项。
func TestTerminalCodeMergeKeepsConfirmed(t *testing.T) {
	confirmed := map[string]Result{"assets": {RuleID: "assets", Status: "fail",
		Message: "已确认资产问题", Evidence: []Evidence{{AttachmentID: "a", Location: "R02"}}}}
	results := terminalCodeMerge(nil, confirmed)
	found := false
	for _, result := range results {
		if result.RuleID == "assets" {
			found = result.Status == "fail" && result.Message == "已确认资产问题"
		}
	}
	if !found {
		t.Fatalf("代码合并丢失已确认失败项：%+v", results)
	}
}

// TestCompareWithoutBothSidesIsManual 验证没有双方来源的比较不能通过。
func TestCompareWithoutBothSidesIsManual(t *testing.T) {
	result, err := checkedComparison(aiItem{RuleID: "protection_level", Status: "match", Message: "一致"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if result.Status != "manual" {
		t.Fatalf("无双方来源应降为 manual，实际 %s", result.Status)
	}
}

// TestTerminalCodeMergeKeepsFileFail 验证代码合并保留逐件/比较中的失败项。
func TestTerminalCodeMergeKeepsFileFail(t *testing.T) {
	files := []reviewedDocument{{checks: []Result{{RuleID: "assets", Status: "fail",
		Message: "逐件已证实资产问题", Evidence: []Evidence{{AttachmentID: "a", Location: "R02"}}}}}}
	results := terminalCodeMerge(files, nil)
	found := false
	for _, result := range results {
		if result.RuleID == "assets" {
			found = result.Status == "fail" && result.Message == "逐件已证实资产问题"
		}
	}
	if !found {
		t.Fatalf("代码合并丢失逐件失败项：%+v", results)
	}
}
