package filingaudit

import (
	"encoding/json"
	"strings"
	"testing"
)

// TestCoverageGapKindIsMachineReadable 验证缺口类别进入序列化结果，供下游分流。
func TestCoverageGapKindIsMachineReadable(t *testing.T) {
	var coverage Coverage
	coverage.AddKind(GapKindBudgetSkipped, Document{AttachmentID: "a-1", FileName: "备案表.docx"},
		"模型请求预算", "已达到整案模型预算")
	if len(coverage.Gaps) != 1 {
		t.Fatalf("应记录一条缺口，实际 = %d", len(coverage.Gaps))
	}
	if coverage.Gaps[0].Kind != GapKindBudgetSkipped {
		t.Fatalf("缺口类别 = %q，期望 %q", coverage.Gaps[0].Kind, GapKindBudgetSkipped)
	}
	if coverage.Status != "partial" {
		t.Fatalf("记录缺口后覆盖状态应为 partial，实际 = %q", coverage.Status)
	}
	raw, err := json.Marshal(coverage.Gaps[0])
	if err != nil {
		t.Fatalf("序列化缺口失败：%v", err)
	}
	if !strings.Contains(string(raw), `"kind":"budget_skipped"`) {
		t.Fatalf("序列化结果缺少缺口类别：%s", raw)
	}
}

// TestRecordGapDropsUnknownKind 验证不在枚举内的类别被归一为空，避免拼写错误流出。
func TestRecordGapDropsUnknownKind(t *testing.T) {
	var coverage Coverage
	coverage.recordGap(CoverageGap{Kind: GapKind("visual_unverifed"), Reason: "拼写错误的类别"})
	if len(coverage.Gaps) != 1 {
		t.Fatalf("缺口应被保留，实际 = %d", len(coverage.Gaps))
	}
	if coverage.Gaps[0].Kind != "" {
		t.Fatalf("未知类别应归一为空，实际 = %q", coverage.Gaps[0].Kind)
	}
}

// TestCoverageAddLeavesKindUnclassified 验证旧调用点不会凭空产生类别。
func TestCoverageAddLeavesKindUnclassified(t *testing.T) {
	var coverage Coverage
	coverage.Add(Document{}, "材料正文", "等待读取材料")
	if coverage.Gaps[0].Kind != "" {
		t.Fatalf("未指定类别时应为空，实际 = %q", coverage.Gaps[0].Kind)
	}
}
