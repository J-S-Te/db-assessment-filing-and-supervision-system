package filingaudit

import (
	"encoding/json"
	"slices"
	"testing"
)

// TestIssueNavigationResolvesDOCXSummaryParagraphs 用途 验证摘要引述可定位到原件的多个独立段落。
// 参数 t 为合成 DOCX、正确引述和错误段号的测试上下文。
// 返回值 无。
func TestIssueNavigationResolvesDOCXSummaryParagraphs(t *testing.T) {
	doc := parseSyntheticFilingDocx(t, `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">
<w:body><w:p><w:r><w:t>合成定级报告</w:t></w:r></w:p>
<w:p><w:r><w:t>系统服务涉及公共利益以及法人合法权益。</w:t></w:r></w:p>
<w:p><w:r><w:t>对另一个侵害客体暂不考虑。</w:t></w:r></w:p>
<w:p><w:r><w:t>公共服务受到一般损害。</w:t></w:r></w:p>
<w:p><w:r><w:t>其它章节的技术说明。</w:t></w:r></w:p></w:body></w:document>`)
	doc.Kind, doc.FileName = report, "合成定级报告.docx"
	item := Issue{ID: "existing", Source: "summary", Status: "pending", RuleID: "protection_level",
		Message: "定级报告第2段列明“公共利益”和“法人合法权益”，第3段写“另一个侵害客体暂不考虑。”，第4段是“公共服务受到一般损害”，第5段写“法人合法权益”。"}
	item.ReviewLocations = []IssueReviewLocation{{Evidence: doc.evidenceAt("", ""), Label: "查阅定级报告"}}
	issues := []Issue{item}
	AttachWordEvidenceAnchors([]Document{doc}, nil, nil, issues)
	got := issues[0]
	var places []string
	for _, ref := range got.ReviewLocations {
		if ref.Quote != "" || ref.WordAnchor.Paragraph == 0 || ref.AttachmentID != doc.AttachmentID {
			t.Fatalf("复核位置须保留原件坐标并与审核引文独立：%+v", ref)
		}
		places = append(places, ref.Location)
	}
	if !slices.Equal(places, []string{"第 2 段", "第 3 段", "第 4 段"}) {
		t.Fatalf("应跳转到片段匹配的三处实际原件段落：%v", places)
	}
	if got.ID != item.ID || got.Status != item.Status || len(got.Evidence) != 0 {
		t.Fatalf("导航补写不应改变历史意见归属与原始结论：%+v", got)
	}
}

// TestIssueNavigationDoesNotReplaceProof 用途 复现摘要缺少引文时仍应提供可信复核范围。
// 参数 t 为测试上下文。
// 返回值 无。
func TestIssueNavigationDoesNotReplaceProof(t *testing.T) {
	reportDoc := Document{AttachmentID: "report", FileName: "合成定级报告.docx", Kind: report,
		Lines: []Line{
			{Location: "第 2 段", Text: "合成网络安全等级保护定级报告"},
			{Location: "第 6 段", Text: "（一）责任主体"},
		}}
	formDoc := Document{AttachmentID: "form", FileName: "合成备案表.docx", Kind: form,
		Lines: []Line{{Location: "第 21 段", Text: "表二（1/1）定级对象情况"}}}
	cases := []struct {
		name, attachment, location string
		docs                       []Document
		issue                      Issue
	}{
		{"摘要标题", "report", "第 2 段", []Document{formDoc, reportDoc}, Issue{
			RuleID: SystemInformationRuleID, Message: "定级报告独立标题文本未在本轮摘录中出现，标题名称是否一致待核。"}},
		{"明确正文位置", "report", "第 6 段", []Document{formDoc, reportDoc}, Issue{
			Code: "R01", Message: "定级报告 R01 建设责任待核。"}},
		{"明确表单位置", "form", "第 21 段", []Document{formDoc, reportDoc}, Issue{
			RuleID: SystemInformationRuleID, Message: "备案表表二 01 名称待核。"}},
		{"历史材料仅有文件", "report", "", []Document{{AttachmentID: "report", FileName: reportDoc.FileName, Kind: report}}, Issue{
			RuleID: SystemInformationRuleID, Message: "定级报告独立标题文本未在本轮摘录中出现。"}},
		{"多个报告无法唯一匹配", "", "", []Document{reportDoc, {AttachmentID: "other", FileName: "另一份报告.docx", Kind: report}}, Issue{
			RuleID: SystemInformationRuleID, Message: "定级报告标题名称待核。"}},
		{"结论无原件线索", "", "", []Document{reportDoc, formDoc}, Issue{
			RuleID: SystemInformationRuleID, Message: "名称对应关系待核。"}},
		{"不同材料的同段号不能冒充报告依据", "report", "", []Document{reportDoc, {AttachmentID: "form",
			FileName: "备案表.docx", Kind: form, Lines: []Line{{Location: "第 6 段", Text: "备案表实填值"}}}},
			Issue{Place: "第 6 段", Message: "定级报告原件待核。"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tc.issue.ID, tc.issue.Source, tc.issue.Kind, tc.issue.Status = "stored-id", "summary", "pending", "pending"
			issues := []Issue{tc.issue}
			AttachWordEvidenceAnchors(tc.docs, nil, nil, issues)
			raw, err := json.Marshal(issues[0])
			if err != nil {
				t.Fatal(err)
			}
			var item struct {
				ReviewLocations []Evidence `json:"reviewLocations"`
			}
			if err := json.Unmarshal(raw, &item); err != nil {
				t.Fatal(err)
			}
			if issues[0].ID != "stored-id" || len(issues[0].Evidence) != 0 || issues[0].Status != "pending" {
				t.Fatalf("复核位置不应改变原结论、标识或证据：%+v", issues[0])
			}
			if tc.attachment == "" {
				if len(item.ReviewLocations) != 0 {
					t.Fatalf("歧义场景不应补写位置：%+v", item.ReviewLocations)
				}
				return
			}
			if len(item.ReviewLocations) != 1 || item.ReviewLocations[0].AttachmentID != tc.attachment ||
				item.ReviewLocations[0].Location != tc.location || item.ReviewLocations[0].Quote != "" {
				t.Fatalf("应定位到实际待核原件且不伪造引文，实际 %+v", item.ReviewLocations)
			}
			if tc.location != "" && item.ReviewLocations[0].WordAnchor.Paragraph == 0 {
				t.Fatalf("应附 Word 原段锚点：%+v", item.ReviewLocations[0])
			}
		})
	}
}

// TestIssueNavigationKeepsOneSidedDateEvidence 用途 为日期待核补充报告范围，无标签日期不用于定位。
// 参数 t 为测试上下文。
// 返回值 无。
func TestIssueNavigationKeepsOneSidedDateEvidence(t *testing.T) {
	formDoc := Document{AttachmentID: "form", FileName: "合成备案表.docx", Kind: form}
	reportDoc := Document{AttachmentID: "report", FileName: "合成定级报告.docx", Kind: report,
		Lines: []Line{
			{Location: "第 6 段", Text: "建设时间：2026年11月"},
			{Location: "第 127 段", Text: "2026年12月4日"},
		}}
	scenarios := []struct{ field, label string }{
		{"classification_date", "核查报告定级日期"},
		{"commission_date", "核查报告投运日期"},
	}
	for _, tc := range scenarios {
		t.Run(tc.field, func(t *testing.T) {
			proof := formDoc.evidenceAt("第 251 段", "2026年12月1日")
			issues := []Issue{{ID: "stored-id", RuleID: "classification_date", Source: "local_rules",
				Field: crossDateFieldPrefix + tc.field, Status: "pending", Kind: "pending", Evidence: []Evidence{proof}}}
			AttachWordEvidenceAnchors([]Document{formDoc, reportDoc}, nil, nil, issues)
			got := issues[0]
			if len(got.Evidence) != 1 || got.Evidence[0] != proof || got.ID != "stored-id" || got.Status != "pending" {
				t.Fatalf("复核范围改变了备案表证据、事项标识或结论：%+v", got)
			}
			if len(got.ReviewLocations) != 1 || got.ReviewLocations[0].Label != tc.label ||
				got.ReviewLocations[0].AttachmentID != reportDoc.AttachmentID ||
				got.ReviewLocations[0].Location != "" || got.ReviewLocations[0].Quote != "" {
				t.Fatalf("应补充报告原件入口，不能把建设或无标识日期当依据：%+v", got.ReviewLocations)
			}
		})
	}
}
