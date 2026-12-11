package filingaudit

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

// TestWordEvidenceLogicalAndRawPositions 用途 验证行列展开与纵向合并后的实填值和两套坐标。
// 参数 t 为 Word 表格回归上下文。
// 返回值 无。
func TestWordEvidenceLogicalAndRawPositions(t *testing.T) {
	const body = `<w:tbl><w:tr><w:trPr><w:tblHeader/></w:trPr><w:tc><w:p><w:r><w:t>数据名称</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>数据规模</w:t></w:r></w:p></w:tc></w:tr>
<w:tr><w:tc><w:tcPr><w:gridSpan w:val="2"/><w:vMerge w:val="restart"/></w:tcPr><w:p><w:r><w:t>业务数据</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>八万条</w:t></w:r></w:p></w:tc></w:tr>
<w:tr><w:tc><w:tcPr><w:gridSpan w:val="2"/><w:vMerge/></w:tcPr><w:p/></w:tc><w:tc><w:p><w:r><w:t>投入运行日期：2026年10月13日</w:t></w:r></w:p></w:tc></w:tr>
<w:tr><w:tc><w:p><w:r><w:t>数据名称</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>数据规模</w:t></w:r></w:p></w:tc></w:tr></w:tbl>`
	var buf bytes.Buffer
	archive := zip.NewWriter(&buf)
	part, err := archive.Create("word/document.xml")
	if err != nil {
		t.Fatal(err)
	}
	_, err = part.Write([]byte(`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>` +
		body + `</w:body></w:document>`))
	if err != nil {
		t.Fatal(err)
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	lines, err := Parse(t.Context(), "备案表.docx", bytes.NewReader(buf.Bytes()), int64(buf.Len()), nil)
	if err != nil || len(lines) != 8 || lines[5].Text != "投入运行日期：2026年10月13日" || lines[6].Text != "" {
		t.Fatalf("实填值或续页重复表头处理错误：%+v，%v", lines, err)
	}
	doc := Document{AttachmentID: "form", FileName: "备案表.docx", Kind: form, Lines: lines}
	result := LocateEvidence([]Document{doc}, []Result{{Evidence: []Evidence{doc.evidenceAt(lines[5].Location, lines[5].Text)}}})
	data, err := json.Marshal(result[0].Evidence[0])
	if err != nil || !strings.Contains(string(data), `"column":3,"tableIndex":1,"rawRow":3,"rawCol":2`) ||
		!strings.Contains(string(data), `"highlightSnippet":"2026年10月13日"`) {
		t.Fatalf("逻辑列、物理格或高亮文本错误：%s，%v", data, err)
	}
}

// TestWordBilateralEvidencePublication 用途 验证同归档的双边角色、物理格去重及阅读顺序。
// 参数 t 为同归档双边证据的测试上下文。
// 返回值 无。
func TestWordBilateralEvidencePublication(t *testing.T) {
	origin := Document{AttachmentID: "zip", FileName: "乙备案表.docx", Kind: form}
	target := Document{AttachmentID: "zip", FileName: "甲报告.docx", Kind: report}
	sourceRef := origin.evidenceAt("第 10 段", "2026年10月13日")
	sourceRef.WordAnchor = WordEvidenceAnchor{Paragraph: 10, Table: 1, Row: 2, Column: 2}
	earlier := sourceRef
	earlier.Location, earlier.WordAnchor.Paragraph = "第 2 段", 2
	earlier.WordAnchor.Row = 1
	duplicate := sourceRef
	duplicate.Location, duplicate.WordAnchor.Paragraph, duplicate.Quote = "第 11 段", 11, "另一引文"
	targetRef := target.evidenceAt("第 2 段", "2026年10月15日")
	issues := []Issue{{ID: "cross-doc", RuleID: "classification_date", Status: "confirmed", Kind: "defect",
		Message: "定级日期不一致", Evidence: []Evidence{targetRef, duplicate, sourceRef, earlier}}}
	got := BuildAuditConclusions(&Coverage{}, issues, origin, target)
	if len(got) != 1 || len(got[0].Evidence) != 3 {
		t.Fatalf("应保留三处独立位置：%+v", got)
	}
	refs := got[0].Evidence
	if refs[0].AnchorRole != "source" || refs[0].Location != earlier.Location ||
		refs[1].AnchorRole != "source" || refs[1].Location != sourceRef.Location || refs[2].AnchorRole != "target" {
		t.Fatalf("角色和阅读顺序错误：%+v", refs)
	}
}

// TestWordAuditCheckboxBoundaries 用途 验证连续的多选框文字按标记逐项切分。
// 参数 t 为连续选项的测试上下文。
// 返回值 无。
func TestWordAuditCheckboxBoundaries(t *testing.T) {
	options := branchSelectedOptions("□IaaS√PaaS☑SaaS", "IaaS|PaaS|SaaS")
	if strings.Join(options, ",") != "paas,saas" {
		t.Fatalf("多选框的勾选结果错误：%q", options)
	}
}

// TestWordQualityHighlightUsesOnlyTheActualTypo 用途 验证正文错字只高亮回查命中的原词。
// 参数 t 为精确错词与模型虚构错词测试上下文。
// 返回值 无。
func TestWordQualityHighlightUsesOnlyTheActualTypo(t *testing.T) {
	const quote = "应用通过统一入口提供服务，采用 laaS 模式部署在云平台。"
	if got := qualityWrongHighlight(quote, "laaS"); got != "laaS" {
		t.Fatalf("应只提取原件英文错字，得到 %q", got)
	}
	if got := qualityWrongHighlight(quote, "PaaSS"); got != "" {
		t.Fatalf("引文未出现的值不得作为精确高亮，得到 %q", got)
	}
}
