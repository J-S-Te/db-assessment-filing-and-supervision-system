package filingaudit

import "testing"

// TestFollowupFormsPairSameObject 用途 验证多对象材料只把同对象备案表送入报告续审。
// 参数 t 为合成双对象材料测试上下文。
// 返回值 无。
func TestFollowupFormsPairSameObject(t *testing.T) {
	formA := goldenForm("26001", "甲业务系统", "第二级", [4]string{"1个", "0个", "0个", "0个"})
	reportA := goldenReport("26001", "甲业务系统", "第二级", "", false)
	formB := goldenForm("26002", "乙业务系统", "第三级", [4]string{"0个", "1个", "0个", "0个"})
	reportB := goldenReport("26002", "乙业务系统", "第二级", "", false)
	files := []reviewedDocument{{doc: formA}, {doc: reportA}, {doc: formB}, {doc: reportB}}
	for _, test := range []struct {
		name, report string
		want         []string
	}{
		{"甲报告只配甲备案表", "26001", []string{"26001"}},
		{"乙报告只配乙备案表", "26002", []string{"26002"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			reportDoc := reportA
			if test.report == "26002" {
				reportDoc = reportB
			}
			paired := pairedFollowupForms(reportDoc, files)
			if len(paired) != len(test.want) {
				t.Fatalf("应只配同对象备案表，实际 %d：%+v", len(paired), paired)
			}
			for index, number := range test.want {
				if paired[index].doc.AttachmentID != "form-"+number {
					t.Fatalf("配错对象：%+v", paired[index].doc)
				}
			}
		})
	}

	// 缺少对象编号时保留全部备案表，避免因无法配对而漏审。
	ambiguous := reportB
	ambiguous.Lines = append([]Line(nil), reportB.Lines...)
	ambiguous.Lines[0].Text = "定级对象编号："
	ambiguousFiles := []reviewedDocument{{doc: formA}, {doc: reportA}, {doc: formB}, {doc: ambiguous}}
	if paired := pairedFollowupForms(ambiguous, ambiguousFiles); len(paired) != 2 {
		t.Fatalf("对象无法确定时应保留原范围，实际 %d", len(paired))
	}

	// 仅一份报告时也只能给它同对象的备案表，不能把另一对象送进比较。
	single := []reviewedDocument{{doc: formA}, {doc: formB}, {doc: reportA}}
	if paired := pairedFollowupForms(reportA, single); len(paired) != 1 || paired[0].doc.AttachmentID != formA.AttachmentID {
		t.Fatalf("单报告多备案表应只配同对象：%+v", paired)
	}

	// 同一编号对应两份备案表属于歧义，保留原范围。
	duplicate := []reviewedDocument{{doc: formA}, {doc: formA}, {doc: reportA}}
	if paired := pairedFollowupForms(reportA, duplicate); len(paired) != 2 {
		t.Fatalf("编号歧义时应保留原范围，实际 %d", len(paired))
	}
}
