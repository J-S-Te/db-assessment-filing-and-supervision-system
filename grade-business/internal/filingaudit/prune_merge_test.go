package filingaudit

import "testing"

// TestMergeSettledRuleChecksPrefersDefects 用途 验证终审合并时本地缺陷不被模型通过覆盖、模型缺陷不被本地通过掩盖。
// 参数 t 为规则结论合并测试上下文。
// 返回值 无。
func TestMergeSettledRuleChecksPrefersDefects(t *testing.T) {
	form := Evidence{AttachmentID: "form", Location: "第 1 段", Quote: "单位名称：错误单位"}
	checks := []Result{
		{RuleID: UnitInformationRuleID, Status: "pass", Message: "模型认为通过"},
		{RuleID: "system_information", Status: "fail", Message: "模型发现名称不一致", Evidence: []Evidence{form}},
	}
	settled := map[string]Result{
		UnitInformationRuleID: {RuleID: UnitInformationRuleID, Status: "fail", Message: "本地发现单位名称不一致", Evidence: []Evidence{form}},
		"system_information":  {RuleID: "system_information", Status: "pass", Message: "本地认为一致", Evidence: []Evidence{form}},
	}
	got := mergeSettledRuleChecks(checks, settled)
	byRule := make(map[string]Result, len(got))
	for _, result := range got {
		byRule[result.RuleID] = result
	}
	if byRule[UnitInformationRuleID].Status != "fail" {
		t.Fatalf("本地缺陷应覆盖模型通过：%+v", byRule[UnitInformationRuleID])
	}
	if byRule["system_information"].Status != "fail" {
		t.Fatalf("模型已证实缺陷不得被本地通过掩盖：%+v", byRule["system_information"])
	}
}

// TestMergeSettledRuleChecksKeepsBothFailEvidence 用途 验证模型与本地都证实缺陷时双方证据均保留。
// 参数 t 为规则合并测试上下文。
// 返回值 无。
func TestMergeSettledRuleChecksKeepsBothFailEvidence(t *testing.T) {
	formRef := Evidence{AttachmentID: "form", Location: "第 1 段", Quote: "单位名称：甲"}
	reportRef := Evidence{AttachmentID: "report", Location: "第 2 段", Quote: "单位名称：乙"}
	checks := []Result{{RuleID: UnitInformationRuleID, Status: "fail", Message: "模型发现单位名称不一致",
		Evidence: []Evidence{formRef}}}
	settled := map[string]Result{UnitInformationRuleID: {RuleID: UnitInformationRuleID, Status: "fail",
		Message: "本地发现统一社会信用代码不一致", Evidence: []Evidence{reportRef}}}
	got := mergeSettledRuleChecks(checks, settled)
	var unit Result
	for _, result := range got {
		if result.RuleID == UnitInformationRuleID {
			unit = result
		}
	}
	if unit.Status != "fail" || len(unit.Evidence) != 2 {
		t.Fatalf("双方缺陷证据都应保留：%+v", unit)
	}
}
