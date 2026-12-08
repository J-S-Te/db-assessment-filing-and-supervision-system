package filingaudit

import (
	"strings"
	"testing"
)

// TestConstructionMissingWhenOnlyActualCommissionIsStated 用途 验证实际上线记录无法代替 R01 建设年月。
// 参数 t 为包含报告边界、实际投运原文及另一种建设实填的回归上下文。
// 返回值 无。
func TestConstructionMissingWhenOnlyActualCommissionIsStated(t *testing.T) {
	for _, sample := range []struct {
		remark string
		want   bool
	}{
		{"", true},
		{"网上办事大厅于2025年11月建设。", false},
	} {
		doc := Document{Kind: report, AttachmentID: "report", FileName: "报告.docx", Lines: wordLines([]string{
			"定级对象名称：网上办事大厅",
			"R01 责任主体",
			"网上办事大厅于2026年5月上线运行。" + sample.remark,
			"R02 定级对象构成", "网络部署说明。",
			"R14 定级结论", "定级对象名称：网上办事大厅",
		})}
		check, found := semanticConstructionMissing(doc)
		if found != sample.want {
			t.Errorf("建设年月缺项=%t，预期 %t", found, sample.want)
		}
		if found && (check.Status != "issue_found" || len(check.Evidence) != 1 ||
			!strings.Contains(check.Evidence[0].Quote, "上线运行") ||
			!strings.Contains(check.Message, "缺失系统建设年月")) {
			t.Error("明确缺项须引用实际投运依据")
		}
	}
}
