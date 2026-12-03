package filingaudit

import (
	"encoding/json"
	"strings"
	"testing"
)

// TestCoverageSeparatesTableAndCrossMaterialDates 用途 验证落款日期不能替代跨材料实填日期。
// 参数 t 为当前测试上下文。
// 返回值 无，表内和跨材料核验失去各自状态或位置时失败。
func TestCoverageSeparatesTableAndCrossMaterialDates(t *testing.T) {
	docs := []Document{
		{AttachmentID: "form", FileName: "备案表.docx", Kind: form, Lines: []Line{
			{Location: "第 1 段", Text: "定级对象名称：城市档案系统"},
			{Location: "第 2 段", Text: "表三 定级对象情况"},
			{Location: "第 3 段", Text: "定级时间：2026年10月22日", Structure: &wordLocation{Table: 3, Row: 4, Column: 2}},
			{Location: "第 4 段", Text: "填表日期：2026年10月22日", Structure: &wordLocation{Table: 3, Row: 9, Column: 2}},
			{Location: "第 5 段", Text: "投入运行日期：2026年8月12日"},
		}},
		{AttachmentID: "report", FileName: "定级报告.docx", Kind: report, Lines: []Line{
			{Location: "第 1 段", Text: "定级对象名称：城市档案系统"},
			{Location: "第 2 段", Text: "报告落款：2026年10月23日"},
		}},
	}
	coverage := AuditCoverage(docs, BatchResult{}, nil, true)
	AttachWordEvidenceAnchors(docs, nil, coverage, nil)
	raw, err := json.Marshal(coverage)
	if err != nil {
		t.Fatal(err)
	}
	var view struct {
		Subchecks []struct {
			Key, Status string
			Evidence    []struct {
				WordAnchor struct{ Paragraph, Table, Row, Column int }
			}
		}
	}
	if err := json.Unmarshal(raw, &view); err != nil {
		t.Fatal(err)
	}
	if len(view.Subchecks) != 4 {
		t.Fatalf("表内一项和跨材料两项应独立入账，实得 %d", len(view.Subchecks))
	}
	if view.Subchecks[0].Key != "filing_form_dates" || view.Subchecks[0].Status != "checked" ||
		len(view.Subchecks[0].Evidence) != 2 {
		t.Fatalf("表三两项均已核验：%+v", view.Subchecks[0])
	}
	cell := view.Subchecks[0].Evidence[0].WordAnchor
	if cell.Paragraph != 3 || cell.Table != 3 || cell.Row != 4 || cell.Column != 2 {
		t.Fatalf("表三日期应保留 Word 结构锚点：%+v", cell)
	}
	for _, check := range view.Subchecks[1:3] {
		if check.Status != "insufficient_evidence" {
			t.Fatalf("报告落款不足以结清跨材料子项：%+v", check)
		}
	}
}

// TestTopologySubcheckReportsUnverifiedScope 用途 验证一个设备已核对仍保留该图的覆盖缺口和安全展示。
// 参数 t 为只返回一个设备的合成图文核验结果。
// 返回值 无。设备子项、范围待核和脱敏原图定位缺一不可。
func TestTopologySubcheckReportsUnverifiedScope(t *testing.T) {
	const phone = "13812345678"
	doc := Document{AttachmentID: "zip", FileName: "材料.zip / " + phone + "/定级报告.docx", Kind: report,
		Lines: []Line{{Location: "第 3 段", TopologyImages: []string{"image1.png"}}}}
	ref := doc.evidenceAt("第 3 段 · 内嵌图像 image1.png", "防火墙 2 台")
	ref.Kind = "image"
	finding := reviewFinding{Field: topologyCountSubcheck, Kind: "checked", Subject: "防火墙", Evidence: []Evidence{ref}}
	coverage := AuditCoverage([]Document{doc}, BatchResult{}, []Result{{RuleID: "assets", findings: []reviewFinding{finding}}}, true)
	AttachWordEvidenceAnchors([]Document{doc}, nil, coverage, nil)
	var checked, uncovered bool
	for _, check := range coverage.Subchecks {
		for _, evidence := range check.Evidence {
			if strings.Contains(evidence.FileName, phone) {
				t.Fatalf("新增覆盖台账不应显示完整个人号码：%+v", check)
			}
		}
		if check.Key == topologyCountSubcheck {
			checked = checked || check.Status == "checked"
			uncovered = uncovered || check.Status == "insufficient_evidence" && len(check.Evidence) == 1 &&
				check.Evidence[0].WordAnchor.Paragraph == 3
		}
	}
	if !checked || !uncovered {
		t.Fatalf("单设备已核对，未枚举图源范围仍需待核：%+v", coverage.Subchecks)
	}
}
