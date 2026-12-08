package filingaudit

import (
	"encoding/json"
	"slices"
	"testing"
)

// TestParentReportFactWithEmptySubsection 用途 验证空小节标题不遮蔽父章节中实际填报的值。
// 参数 t 为报告分包和回执验收的测试上下文。
// 返回值 无。有效原文未送审、未正常验收或兄弟小节越入时失败。
func TestParentReportFactWithEmptySubsection(t *testing.T) {
	const factText = "调查问卷和录音文件均为一般数据。"
	doc := Document{AttachmentID: "report", FileName: "定级报告.docx", Kind: report, Lines: wordLines([]string{
		"R04 承载数据",
		factText,
		"R04-02 数据类别",
		"业务类别清单为调查问卷和录音文件。",
		"R04-05 数据级别",
		"R05 安全责任",
		"由数据安全管理部门承担责任。",
	})}
	spec := checkpointRegistration{RuleID: "carried_data", CheckpointID: "report_data_classification",
		Mode: aiExtract, Bundle: bundleE, Trigger: onReport, ReportCheck: "R04-05"}
	model := newDeepSeek(defaultDeepSeekConfig(), "loopback").WithDefaultSemanticBundles()
	job := semanticJob{owner: "对象", compact: true, bundle: bundleE, docs: []Document{doc},
		checks: []checkpointRegistration{spec}}
	job.sources = compactSemanticSources(model.semanticSources(doc, job.owner), job)
	parent := slices.IndexFunc(job.sources, func(src preparedSource) bool {
		return src.Prompt.Text == factText
	})
	if parent == -1 {
		t.Fatal("小节只有标题时，父章节的实填原文应进入送审范围")
	}
	if slices.ContainsFunc(job.sources, func(src preparedSource) bool {
		return src.Prompt.Metadata.SubsectionCode == "R04-02"
	}) {
		t.Fatal("父章节实填取证不应引入兄弟小节")
	}
	gap := CoverageGap{Location: spec.ReportCheck}
	bindSemanticGapAnchor(&Coverage{}, doc, job, spec, &gap)
	if gap.Location != doc.Lines[4].Location {
		t.Fatalf("尚未取证的待核应优先定位到对应小节，实际位置为 %s", gap.Location)
	}
	yes := true
	raw, err := json.Marshal(semanticFact{Value: "一般数据", RoleVerified: &yes,
		Quote: "调查问卷和录音文件均为一般数据", SourceID: job.sources[parent].Prompt.ID})
	if err != nil {
		t.Fatal(err)
	}
	receipts := semanticJobReceipts(job, semanticReply{Facts: map[string][]json.RawMessage{
		spec.CheckpointID: {raw},
	}})
	if got := receipts[0].result; got.Status != "pass" || len(got.Evidence) != 1 ||
		got.Evidence[0].Location != doc.Lines[1].Location {
		t.Fatalf("应发布父章节的实填结论及正确原件坐标：%+v", got)
	}
}
