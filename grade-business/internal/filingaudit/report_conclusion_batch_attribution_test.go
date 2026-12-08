package filingaudit

import "testing"

// TestReportConclusionNameKeepsVerifiedPairInIncompleteBatch 用途 验证剩余对象缺件不影响已可靠配对对象的名称核验。
// 参数 t 为合成备案表和定级报告的测试上下文。
// 返回值 无；忽视已确认配对或放过同名异单位时失败。
func TestReportConclusionNameKeepsVerifiedPairInIncompleteBatch(t *testing.T) {
	formDoc := identityWordFixture(t, [][]string{
		{"01", "单位名称", "合成备案单位"},
		{"14", "本次备案的定级对象数量", "2个"},
	}, "合成系统")
	for _, sample := range []struct{ unit, want string }{
		{"合成备案单位", "checked"}, {"另一个单位", "insufficient_evidence"},
	} {
		t.Run(sample.unit, func(t *testing.T) {
			reportDoc, _, _ := reportConclusionNameFixture(t, "合成系统")
			reportDoc.Lines = append([]Line{
				{Text: "（一）责任主体", Location: "第 201 段"},
				{Text: "定级责任单位：" + sample.unit, Location: "第 202 段"},
			}, reportDoc.Lines...)
			if got := semanticSameNamedUnit(formDoc, reportDoc); got != (sample.want == "checked") {
				t.Fatalf("夹具单位归属识别为 %v，期望 %s", got, sample.want)
			}
			check := identityReceipt(t, planIdentitySubchecks([]Document{formDoc, reportDoc}, Unit{}),
				reportConclusionNameField, sample.want)
			if len(check.Evidence) != 2 || !separateMaterialSources(check.Evidence[0], check.Evidence[1]) {
				t.Fatalf("必须保留双方实填出处：%+v", check)
			}
		})
	}
}
