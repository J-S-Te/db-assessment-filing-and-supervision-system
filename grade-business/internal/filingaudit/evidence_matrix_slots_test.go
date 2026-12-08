package filingaudit

import "testing"

// TestTypedMatrixComparisonUsesBothActualValues 用途 防止有合法引文但实填值不支持模型的比较结论。
// 参数 t 为两个实填日期的测试上下文。
// 返回值 无。跨位置重复、无效日期及错误数值被接受时失败。
func TestTypedMatrixComparisonUsesBothActualValues(t *testing.T) {
	left := Evidence{AttachmentID: "form", Location: "第 5 段", Quote: "定级日期：2026年9月4日"}
	right := Evidence{AttachmentID: "report", Location: "第 13 段", Quote: "定级日期：2026年9月5日"}
	for _, tc := range []struct {
		expected, actual string
		permitted        bool
	}{
		{"2026-09-04", "2026年9月5日", true},
		{"2026-09-04", "2026年9月6日", false},
		{"2026-09-04", "2026年9月4日", false},
		{"2026年2月30日", "2026年9月5日", false},
	} {
		if got := typedComparisonEvidence("date", tc.expected, tc.actual, []Evidence{left, right}); got != tc.permitted {
			t.Fatalf("日期比较不应脱离实际原文，%+v 得到 %t", tc, got)
		}
	}
}

// TestCausalMatrixUsesThreeIndependentSlots 用途 复现合并章节中客体、后果和程度来自不同段落的论证。
// 参数 t 为报告原文合成样例。
// 返回值 无，三项齐备应核对通过，缺少具体后果仍待核。
func TestCausalMatrixUsesThreeIndependentSlots(t *testing.T) {
	doc := Document{Kind: report, AttachmentID: "report", FileName: "报告.docx", Lines: wordLines([]string{
		"2、业务信息受到破坏时所侵害客体的确定",
		"所侵害的客体是社会秩序、公共利益。",
		"侵害结果表现为如果调查数据丢失，将无法收集居民的真实意见。",
		"3、业务信息受到破坏时对侵害客体的侵害程度的确定",
		"上述结果的程度表现为一般损害。",
	})}
	spec := checkpointRegistration{CheckpointID: "business_impact_reason", ReportCheck: "R08-03"}
	got := localCausalEvidence(doc, spec)
	if len(got) != 3 || got[0].Location != "第 2 段" || got[1].Location != "第 5 段" || got[2].Location != "第 3 段" {
		t.Fatalf("应分别定位三个真实槽位: %+v", got)
	}
	doc.Lines[2].Text = "会造成影响。"
	if got := localCausalEvidence(doc, spec); len(got) != 0 {
		t.Fatalf("概括性表述不能证明具体后果: %+v", got)
	}
}
