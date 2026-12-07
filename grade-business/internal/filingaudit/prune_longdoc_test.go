package filingaudit

import "testing"

// TestPrunedCandidatesAllowLongDocuments 用途 验证长文/分组材料不再被剪枝前置门槛排除，图像仍排除。
func TestPrunedCandidatesAllowLongDocuments(t *testing.T) {
	form := auditFixture(form, "长表.docx", "定级对象名称：甲业务系统", "单位名称：错误单位",
		"统一社会信用代码：WRONG-CODE-0001")
	for index := 0; index < 500; index++ {
		form.Lines = append(form.Lines, Line{Text: "补充材料行"})
	}
	report := auditFixture(report, "长报告.docx", "定级对象名称：甲业务系统")
	for index := 0; index < 500; index++ {
		report.Lines = append(report.Lines, Line{Text: "补充材料行"})
	}
	unit := Unit{Name: "正确单位", Code: "RIGHT-CODE-0001"}
	config := defaultDeepSeekConfig()
	config.PruneLocalRules = true
	model := newDeepSeek(config, "fixture")
	got := model.prunedCandidateResults([]Document{form, report}, unit)
	if _, ok := got[UnitInformationRuleID]; !ok {
		t.Fatalf("长文材料的本地结清规则应进入剪枝候选：%+v", got)
	}
	withImage := form
	withImage.Images = append(withImage.Images, Image{})
	got = model.prunedCandidateResults([]Document{withImage, report}, unit)
	if _, ok := got[UnitInformationRuleID]; !ok {
		t.Fatalf("图像材料中的单位信息仍应本地结清：%+v", got)
	}
}
