package filingaudit

import (
	"strings"
	"testing"
)

// TestNormalizeStructuredFinding 验证结构化类型必填值并生成确定性文字。
func TestNormalizeStructuredFinding(t *testing.T) {
	mismatch := aiFinding{FindingType: "mismatch", CheckKey: "unit_information.filing_unit_name",
		Field: "filing_unit_name", Subject: "单位名称", Expected: "台州市统计局", Actual: "台州市统计局民意电话调查CATI系统"}
	text, err := normalizeStructuredFinding(&mismatch)
	if err != nil || !strings.Contains(text, "单位名称不一致") || !strings.Contains(text, "台州市统计局") {
		t.Fatalf("不一致发现生成失败：%q %v", text, err)
	}
	typo := aiFinding{FindingType: "typo", Wrong: "民意电话调查CATI系统", Correct: "民意电话调查CATI系统", Location: "表二01"}
	text, err = normalizeStructuredFinding(&typo)
	if err != nil || !strings.Contains(text, "错别词") {
		t.Fatalf("错别词发现生成失败：%q %v", text, err)
	}
	if _, err := normalizeStructuredFinding(&aiFinding{FindingType: "mismatch", Subject: "单位名称"}); err == nil {
		t.Fatal("缺少 expected/actual 的不一致发现应拒绝")
	}
	if _, err := normalizeStructuredFinding(&aiFinding{FindingType: "typo", Wrong: "x"}); err == nil {
		t.Fatal("缺少正确词的错别词发现应拒绝")
	}
}

// TestHistoryItemsStructuredOmitsMessage 验证有结构化发现时不再回传自由文本。
func TestHistoryItemsStructuredOmitsMessage(t *testing.T) {
	source := preparedSource{Prompt: promptSource{ID: "S1", Text: "单位名称：台州市统计局"},
		Ref: Evidence{AttachmentID: "form", Location: "第 1 段", Quote: "单位名称：台州市统计局"}}
	check := Result{RuleID: UnitInformationRuleID, Status: "fail", Message: "自由文本不应回传",
		findings: []reviewFinding{{Kind: "defect", CheckKey: "unit_information.filing_unit_name",
			FindingType: "mismatch", Field: "filing_unit_name", Subject: "单位名称",
			Expected: "台州市统计局", Actual: "其他单位", Text: "单位名称不一致",
			Evidence: []Evidence{source.Ref}}}}
	items := historyItems([]Result{check}, []preparedSource{source})
	if len(items) != 1 || items[0].Message != "" || len(items[0].Findings) != 1 ||
		items[0].Findings[0].FindingType != "mismatch" {
		t.Fatalf("历史上下文应只携带结构化发现：%+v", items)
	}
}
