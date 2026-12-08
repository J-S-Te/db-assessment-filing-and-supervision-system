package filingaudit

import "testing"

// TestLocalSealPublicationRequiresMatchedStamp 用途 验证本机印文与备案单位一致后带坐标通过。
// 参数 t 为报告结尾、备案表封面和合成 OCR 回执的测试上下文。
// 返回值 无，异名印文误通过或同原件重复待核时失败。
func TestLocalSealPublicationRequiresMatchedStamp(t *testing.T) {
	unit := Unit{Name: "示例市数据中心"}
	docs := []Document{{AttachmentID: "one", FileName: "备案表.pdf", Kind: form},
		{AttachmentID: "two", FileName: "报告.pdf", Kind: report}}
	for i := range docs {
		docs[i].SealObservations = []SealObservation{{Page: 1, Text: unit.Name, BBox: [4]float64{.2, .3, .4, .5}}}
	}
	checks := []Result{{RuleID: "seals", Status: "manual", Message: locatedSealMessage}}
	coverage := &Coverage{Subchecks: PlanLocalSealChecks(docs, unit)}
	PublishLocalSealChecks(checks, coverage, docs)
	if checks[0].Status != "pass" || len(checks[0].Evidence) != 2 || checks[0].Evidence[0].PDFAnchor.Normalized.Page != 1 {
		t.Fatalf("印文核对未发布双侧原件坐标：%+v", checks[0])
	}
	docs[1].SealObservations[0].Text = "其他责任单位"
	checks[0].Status = "manual"
	coverage.Subchecks = PlanLocalSealChecks(docs, unit)
	PublishLocalSealChecks(checks, coverage, docs)
	if checks[0].Status != "manual" {
		t.Fatal("另外一个单位的印章不能使整条用章规则通过")
	}
}
