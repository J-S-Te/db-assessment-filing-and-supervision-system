package reportextract

import (
	"encoding/json"
	"testing"

	"grade-business/internal/filingaudit"
)

// TestFilingPDFNormalizedEvidenceJSON 用途 验证 API 可携带归一物理页坐标并保留旧坐标。
// 参数 t 为合成 PDF 版式及序列化测试上下文。
// 返回值 无。
func TestFilingPDFNormalizedEvidenceJSON(t *testing.T) {
	lines := []filingaudit.Line{{Location: "第 1 页", Text: "可定位原文"}}
	stampUniquePDFBoxes(lines, []filingPDFBoxPage{{Width: 100, Height: 200, Lines: []filingPDFBoxLine{
		{XMin: 20, YMin: 20, XMax: 40, YMax: 60, Words: []string{"可定位原文"}},
	}}})
	wire, err := json.Marshal(filingaudit.Evidence{PDFAnchor: lines[0].PDFAnchor})
	if err != nil {
		t.Fatal(err)
	}
	var evidence struct {
		PDFAnchor struct {
			Page       int
			BBox       [4]float64
			Normalized struct {
				Page int `json:"page_num"`
				BBox [4]float64
			}
		}
	}
	if err := json.Unmarshal(wire, &evidence); err != nil {
		t.Fatal(err)
	}
	anchor := evidence.PDFAnchor
	if anchor.Page != 1 || anchor.BBox != [4]float64{20, 140, 40, 180} ||
		anchor.Normalized.Page != 1 || anchor.Normalized.BBox != [4]float64{.1, .2, .3, .4} {
		t.Fatalf("PDF 出处应同时承载两种坐标：%s", wire)
	}
}

// TestFilingPDFPublishedCitationScope 用途 验证发布时补齐同件同页引文的坐标，重复文字不猜位置。
// 参数 t 为原件、批注、覆盖子项及 API 发布流程的测试上下文。
// 返回值 无。
func TestFilingPDFPublishedCitationScope(t *testing.T) {
	lines := []filingaudit.Line{
		{Location: "第 1 页", Text: "仅此处载明定级对象名称"},
		{Location: "第 1 页", Text: "另有一处定级对象名称"},
	}
	stampUniquePDFBoxes(lines, []filingPDFBoxPage{{Width: 100, Height: 200, Lines: []filingPDFBoxLine{
		{XMin: 20, YMin: 20, XMax: 80, YMax: 40, Words: []string{lines[0].Text}},
		{XMin: 20, YMin: 55, XMax: 85, YMax: 67, Words: []string{lines[1].Text}},
	}}})
	doc := filingaudit.Document{AttachmentID: "report", FileName: "报告.pdf", Lines: lines}
	good := filingaudit.Evidence{AttachmentID: doc.AttachmentID, FileName: doc.FileName,
		Location: lines[0].Location, Quote: "仅此处载明"}
	ambiguous, foreign := good, good
	ambiguous.Quote, foreign.AttachmentID = "定级对象名称", "other"
	checks := []filingaudit.Result{{Evidence: []filingaudit.Evidence{good, ambiguous, foreign}}}
	issues := []filingaudit.Issue{{Evidence: []filingaudit.Evidence{good}}}
	filingaudit.AttachWordEvidenceAnchors([]filingaudit.Document{doc}, checks, nil, issues)
	if checks[0].Evidence[0].PDFAnchor != lines[0].PDFAnchor || issues[0].Evidence[0].PDFAnchor != lines[0].PDFAnchor ||
		checks[0].Evidence[1].PDFAnchor.Page != 0 || checks[0].Evidence[2].PDFAnchor.Page != 0 {
		t.Fatal("只能为同附件、同页且唯一的原文恢复坐标")
	}
}
