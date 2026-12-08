package filingaudit

import (
	"strings"
	"testing"
)

// TestLocalCausalClausesFollowActualMatrix 用途 验证有真实矩阵支持时可采用简短且不重叠的后果引文。
// 参数 t 为覆盖业务信息和系统服务论证的测试上下文。
// 返回值 无。错轴着色、模板化后果或无矩阵的同段证据仍然待核。
func TestLocalCausalClausesFollowActualMatrix(t *testing.T) {
	business := checkpointRegistration{CheckpointID: "business_impact_reason", ReportCheck: "R08-03"}
	service := checkpointRegistration{CheckpointID: "service_impact_reason", ReportCheck: "R12-02"}
	doc := Document{Kind: report, AttachmentID: "report", FileName: "报告.docx", Lines: wordLines([]string{
		"业务信息受到破坏时所侵害客体的确定",
		"业务信息受到破坏时侵害的客体是公民、法人和其他组织的合法权益。",
		"侵害的客观表现为：业务信息受损，具体表现为：档案信息泄露。",
		"业务信息受到破坏时对侵害客体的侵害程度的确定",
		"业务信息受到破坏时，会对公民、法人和其他组织的合法权益造成严重损害。",
		"系统服务受到破坏时所侵害客体的确定",
		"系统服务受到破坏时侵害的客体:社会秩序和公众利益。侵害结果为：档案无法利用。",
		"系统服务受到破坏时对侵害客体的侵害程度的确定",
		"系统服务受到破坏时，会对社会秩序和公众利益造成一般损害。",
	})}
	for _, coords := range [][3]int{{1, 0, 1}, {1, 2, 0}, {1, 2, 1}, {2, 0, 2}, {2, 1, 0}, {2, 1, 2}} {
		cell := &matrixCell{Table: coords[0], X: coords[1], Y: coords[2], DirectFill: "A6A6A6"}
		cell.ActualText = matrixFixedText(cell)
		doc.Lines = append(doc.Lines, Line{Text: cell.ActualText, Matrix: cell})
	}
	for _, tc := range []struct {
		spec checkpointRegistration
		from [3]string
		last string
	}{
		{business, [3]string{"第 2 段", "第 5 段", "第 3 段"}, "档案信息泄露"},
		{service, [3]string{"第 7 段", "第 9 段", "第 7 段"}, "档案无法利用"},
	} {
		got := localCausalEvidence(doc, tc.spec)
		if len(got) != len(tc.from) {
			t.Fatalf("%s 未保留三条独立论证：%+v", tc.spec.ReportCheck, got)
		}
		for i, ref := range got {
			if ref.Location != tc.from[i] || !hasPhysicalReviewLocation(ref) {
				t.Errorf("%s 引文 %d 坐标错误：%+v", tc.spec.ReportCheck, i, ref)
			}
		}
		if got[2].Quote != tc.last || strings.Contains(got[0].Quote, got[2].Quote) {
			t.Errorf("%s 客体与后果引文需要独立：%+v", tc.spec.ReportCheck, got)
		}
	}
	doc.Lines[14].Matrix.X = 2
	if got := localCausalEvidence(doc, service); len(got) != 0 {
		t.Fatalf("着色坐标与服务正文不符仍然需要人工核对：%+v", got)
	}
	doc.Lines = doc.Lines[:9]
	if got := localCausalEvidence(doc, service); len(got) != 0 {
		t.Fatalf("缺少矩阵时不可采用同段短句推断：%+v", got)
	}
	doc.Lines[2].Text = "侵害的客观表现为：造成影响。"
	if got := localCausalEvidence(doc, business); len(got) != 0 {
		t.Fatalf("抽象后果仍需人工核对：%+v", got)
	}
}

// TestMergedR04SeparatesStorageFromVolume 用途 验证同段的实际数据量与存储地点分别取证。
// 参数 t 为只含模拟实际报告 R04 正文的测试上下文。
// 返回值 无。数量或泛称处理活动不能充当存储地点。
func TestMergedR04SeparatesStorageFromVolume(t *testing.T) {
	const volume = "当前档案系统数据存储总量约为7TB"
	const storage = "以上所有数据存储在云平台和本地机房的数据库中"
	for _, tc := range []struct {
		text       string
		wantStored bool
	}{
		{volume + "，无固定月增长量。" + storage + "。", true},
		{volume + "。系统数据处理活动涉及存储和使用。", false},
	} {
		doc := Document{Kind: report, AttachmentID: "report", FileName: "报告.docx",
			Lines: wordLines([]string{"R04 承载数据", tc.text})}
		job := semanticJob{owner: "object", compact: true, docs: []Document{doc}, bundle: bundleE,
			checks: []checkpointRegistration{
				{carriedDataRuleID, "report_data_storage_location", aiExtract, bundleE, onReport, "R04-03"},
				{carriedDataRuleID, "report_business_data_volume", aiExtract, bundleE, onReport, "R06"},
			}}
		job.sources = (&DeepSeek{productionSemantic: true}).semanticSources(doc, job.owner)
		job.sources = compactSemanticSources(job.sources, job)
		receipts := semanticJobReceipts(job, semanticReply{})
		if got := receipts[1].result; got.Status != "pass" || len(got.Evidence) != 1 ||
			got.Evidence[0].Quote != volume || !hasPhysicalReviewLocation(got.Evidence[0]) {
			t.Errorf("应能单独核对 R04 数据量原文：%+v", got)
		}
		got := receipts[0].result
		if (got.Status == "pass") != tc.wantStored ||
			tc.wantStored && (len(got.Evidence) != 1 || got.Evidence[0].Quote != storage ||
				!hasPhysicalReviewLocation(got.Evidence[0])) {
			t.Errorf("存储地点应取自明确地点原句：%+v", got)
		}
	}
}
