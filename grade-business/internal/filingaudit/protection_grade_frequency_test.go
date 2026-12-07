package filingaudit

import (
	"strings"
	"testing"
)

// TestReportGradeFrequencyUsesActualSameScopeResults 用途 核对全文主值、同位置去重和矩阵实际选格。
// 参数 t 为持有独立章节、结论表及矩阵着色的合成报告测试上下文。
// 返回值 无。
func TestReportGradeFrequencyUsesActualSameScopeResults(t *testing.T) {
	doc := Document{Kind: report, AttachmentID: "synthetic-report", FileName: "合成定级报告.docx",
		Lines: wordLines([]string{"根据实际情况确定业务信息安全保护等级为第二级。",
			"系统服务安全保护等级：第三级", "历史业务信息安全保护等级为第一级",
			"业务信息安全保护等级", "系统服务安全保护等级", "第二级", "第三级",
			"第一级", "第二级", "第二级", "最终等级：第三级"})}
	for i := 3; i <= 6; i++ {
		doc.Lines[i].Structure = &wordLocation{Table: 1, Row: (i-3)/2 + 1, Column: (i-3)%2 + 1}
	}
	for i := 7; i < 10; i++ {
		doc.Lines[i].Matrix = &matrixCell{Table: 1, X: i - 6, Y: 1, ActualText: doc.Lines[i].Text}
	}
	doc.Lines[7].Matrix.DirectFill = "A6A6A6"
	facts := readReportProtection(doc)
	got := reportGradeFrequency(doc, facts, 0)
	if got.leader != 2 || got.counts[2] != 2 || got.counts[1] != 1 || got.counts[3] != 0 {
		t.Fatalf("只应计入本分项两个实填二级和一个选中一级：%+v", got)
	}
	var outcome evaluation
	checkReportProtection(&outcome, doc)
	if len(outcome.Failed) != 1 || !strings.Contains(outcome.Failed[0], "复核以第二级为主") ||
		!strings.Contains(outcome.Failed[0], "第 8 段为第一级") {
		t.Fatalf("应明确指出主值和不同位置：%+v", outcome.Failed)
	}
	doc.Lines[5].Text = ""
	outcome = evaluation{}
	checkReportProtection(&outcome, doc)
	if len(outcome.Failed) != 1 || !strings.Contains(outcome.Failed[0], "出现次数并列") {
		t.Fatalf("出现并列时不指定主值：%v", outcome.Failed)
	}
}
