package wordtext

import (
	"slices"
	"strings"
	"testing"
)

// TestConvertedParagraphAnchors 用途 验证统一 DOCX 段号保留空段及重复文字。
// 参数 t 为转换后 Word 正文片段的测试上下文。
// 返回值 无。
func TestConvertedParagraphAnchors(t *testing.T) {
	part := `<w:document xmlns:w="` + wordNamespace + `"><w:body>
<w:p><w:r><w:t>选项</w:t></w:r></w:p><w:p/><w:p><w:r><w:t>选项</w:t></w:r></w:p>
<w:tbl><w:tr><w:tc><w:p><w:r><w:t>物理单元格</w:t></w:r></w:p></w:tc></w:tr></w:tbl>
</w:body></w:document>`
	prefix, marked, err := anchorParagraphs([]byte(part))
	if err != nil || prefix == "" {
		t.Fatalf("书签不可用：%v", err)
	}
	for _, number := range []string{"1", "3", "4"} {
		if !strings.Contains(string(marked), prefix+number) {
			t.Errorf("缺少转换后正文及表格段号 %s", number)
		}
	}
}

// TestNormalizeLegacyCheckboxRuns 用途 核对转换器输出的字体字形和普通数字各自保留语义。
// 参数 t 为测试上下文，样本包含直接底纹、复选框字体和其他文字。
// 返回值 无。
func TestNormalizeLegacyCheckboxRuns(t *testing.T) {
	part := `<w:document xmlns:w="` + wordNamespace + `"><w:body><w:tbl><w:tr><w:tc>
<w:tcPr><w:shd w:val="clear" w:fill="A6A6A6"/></w:tcPr>
<w:p><w:r><w:rPr><w:rFonts w:ascii="Wingdings 2"/></w:rPr><w:t>0R</w:t></w:r>
<w:r><w:t>0一般</w:t></w:r></w:p></w:tc></w:tr></w:tbl></w:body></w:document>`
	normalized, err := normalizeLegacyCheckboxRuns([]byte(part))
	if err != nil {
		t.Fatal(err)
	}
	var tables tableReader
	paragraphs, err := readParagraphs(normalized, &tables, nil)
	if err != nil || !slices.Equal(paragraphs, []string{"□☑0一般"}) {
		t.Fatalf("勾选状态或相邻数字改变：%v，%v", paragraphs, err)
	}
	if fill := tables.tables[0].Rows[0][0].DirectFill; fill != "A6A6A6" {
		t.Fatalf("归一化改变了底纹：%s", fill)
	}
}
