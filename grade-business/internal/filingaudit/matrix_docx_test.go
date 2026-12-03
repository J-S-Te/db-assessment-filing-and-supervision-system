package filingaudit

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

// TestBusinessMatrixSendsCellTextAndShading 用途 验证真实的 DOCX 单元格文字、坐标和底纹进入 AI 证据。
// 参数 t 提供带有修改文字、单元格底纹及段落底纹的合成定级报告。
// 返回值 无。
func TestBusinessMatrixSendsCellTextAndShading(t *testing.T) {
	var document bytes.Buffer
	archive := zip.NewWriter(&document)
	part, err := archive.Create("word/document.xml")
	if err != nil {
		t.Fatal(err)
	}
	_, err = fmt.Fprint(part, `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>
<w:p><w:r><w:t>表 一 业务信息安全保护等级矩阵表</w:t></w:r></w:p><w:tbl>`)
	if err != nil {
		t.Fatal(err)
	}
	rows := [][]string{
		{"业务信息安全被破坏时所侵害的客体", "对相应客体的侵害程度"},
		{"", "一般损害", `严重损害|000000`, "特别严重损害"},
		{"公民、法人和其他组织的合法权益", "第一级", "第二级", "第二级"},
		{`社会秩序、公共利益|000000`, "第二级", `已改文字|FFFF00`, "第四级"},
		{"国家安全或地区安全、国计民生", "第四级", "第五级", "第五级"},
	}
	for _, row := range rows {
		if _, err := fmt.Fprint(part, `<w:tr>`); err != nil {
			t.Fatal(err)
		}
		for _, cell := range row {
			value, fill, _ := strings.Cut(cell, "|")
			properties := ""
			if fill != "" {
				properties = `<w:tcPr><w:shd w:val="clear" w:fill="` + fill + `" w:themeFill="background1" w:themeFillShade="A6"/></w:tcPr>`
			}
			if _, err := fmt.Fprintf(part, `<w:tc>%s<w:p><w:pPr><w:shd w:fill="FF0000"/></w:pPr><w:r><w:t>%s</w:t></w:r></w:p></w:tc>`, properties, value); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := fmt.Fprint(part, `</w:tr>`); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := fmt.Fprint(part, `</w:tbl></w:body></w:document>`); err != nil {
		t.Fatal(err)
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	lines, err := Parse(t.Context(), "定级报告.docx", bytes.NewReader(document.Bytes()), int64(document.Len()), nil)
	if err != nil {
		t.Fatal(err)
	}
	sources, _ := prepareAISources(Document{Kind: report, Lines: lines})
	markedAxes := 0
	for _, source := range sources {
		cell := source.Prompt.Matrix
		if cell == nil {
			continue
		}
		if cell.DirectFill == "FF0000" {
			t.Fatal("段落底纹不能作为单元格底纹")
		}
		if cell.DirectFill == "000000" && (cell.X == 0 || cell.Y == 0) {
			markedAxes++
		}
	}
	if markedAxes != 2 {
		t.Fatalf("应同时保留行轴和列轴上的两个底纹标记，得到 %d 个", markedAxes)
	}
	for _, source := range sources {
		if source.Prompt.Text != "已改文字" {
			continue
		}
		encoded, err := json.Marshal(source.Prompt)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(encoded), `"matrixCell":{"table":1,"x":2,"y":2,"actualText":"已改文字","directFill":"FFFF00"}`) ||
			!strings.HasSuffix(source.Ref.Location, " 段") {
			t.Fatalf("矩阵证据应保留单元格文字、行列坐标、直接底纹及原文定位：%s", encoded)
		}
		return
	}
	t.Fatal("未找到表一改动过的单元格文字")
}

// TestGrayMatrixMarksDisagreement 用途为复现正文写严重损害但灰色底纹标一般损害的情形。
// 参数 t 为带三处已渲染灰底文字的合成定级报告。
// 返回值 无。
func TestGrayMatrixMarksDisagreement(t *testing.T) {
	var file bytes.Buffer
	docx := zip.NewWriter(&file)
	part, err := docx.Create("word/document.xml")
	if err != nil {
		t.Fatal(err)
	}
	paragraph := func(text string) string { return `<w:p><w:r><w:t>` + text + `</w:t></w:r></w:p>` }
	fmt.Fprint(part, `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>`)
	for _, line := range []string{
		"业务信息受到破坏时侵害的客体", "公民、法人和其他组织的合法权益",
		"业务信息受到破坏时侵害程度", "会对公民、法人和其他组织的合法权益造成严重损害",
		"业务信息安全保护等级为第二级", "表一 业务信息安全保护等级矩阵表",
	} {
		fmt.Fprint(part, paragraph(line))
	}
	fmt.Fprint(part, `<w:tbl>`)
	for row, values := range [][]string{
		{"业务信息安全被破坏时所侵害的客体", "对相应客体的侵害程度"},
		{"一般损害", "严重损害", "特别严重损害"},
		{"公民、法人和其他组织的合法权益", "第一级", "第二级", "第二级"},
		{"社会秩序、公共利益", "第二级", "第三级", "第四级"},
		{"国家安全或地区安全、国计民生", "第四级", "第五级", "第五级"},
	} {
		fmt.Fprint(part, `<w:tr>`)
		for column, value := range values {
			color := "FFFFFF"
			if row == 1 && column == 0 || row == 2 && column < 2 {
				color = "A6A6A6"
			}
			fmt.Fprintf(part, `<w:tc><w:tcPr><w:shd w:val="clear" w:fill="%s" w:themeFill="background1"/></w:tcPr>%s</w:tc>`, color, paragraph(value))
		}
		fmt.Fprint(part, `</w:tr>`)
	}
	fmt.Fprint(part, `</w:tbl></w:body></w:document>`)
	if err := docx.Close(); err != nil {
		t.Fatal(err)
	}
	lines, err := Parse(t.Context(), "合成定级报告.docx", bytes.NewReader(file.Bytes()), int64(file.Len()), nil)
	if err != nil {
		t.Fatal(err)
	}
	doc := Document{Kind: report, Lines: lines}
	checks := Evaluate([]Document{doc}, Unit{}, time.Time{})
	result := filingRuleResult(t, checks, "protection_level")
	ai := []Result{{RuleID: "protection_level", Status: "manual", Message: "表一涂黑情况无法核验"}}
	preserveReportGradeConflicts(ai, []reviewedDocument{{doc: doc}})
	if ai[0].Status != "fail" || strings.Count(ai[0].Message, "【前后不一致】") != 1 ||
		!strings.Contains(ai[0].Message, "底色 #A6A6A6") {
		t.Fatalf("终审应保留本地已确认的底纹等级矛盾：%+v", ai[0])
	}
	for _, required := range []string{"底纹标为", "一般损害", "第一级", "严重损害", "第二级"} {
		if result.Status != "fail" || !strings.Contains(result.Message, required) {
			t.Fatalf("正文和灰底应分别显示并报告矛盾：%+v", result)
		}
	}
	for _, ref := range result.Evidence {
		if strings.Contains(ref.Quote, "第一级") && strings.Contains(ref.Location, "段") {
			return
		}
	}
	t.Fatal("等级底纹标记应定位到灰底单元格")
}
