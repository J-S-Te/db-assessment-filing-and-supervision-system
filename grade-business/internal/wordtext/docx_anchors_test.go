package wordtext

import (
	"errors"
	"slices"
	"testing"
)

// TestLegacyAnchorNumbers 用途 核对旧版段号映射、重复选项和不安全的候选。
// 参数 t 为测试上下文，样本模拟转换前后的空段与勾选符号。
// 返回值 无。
func TestLegacyAnchorNumbers(t *testing.T) {
	original := []string{"", "(1同名选项", "", "R1同名选项", "0第二项"}
	converted := []string{"□1同名选项", "", "☑1同名选项", "□第二项", ""}
	numbers, err := legacyAnchorNumbers(original, converted)
	if err != nil || !slices.Equal(numbers, []int{2, 0, 4, 5, 0}) {
		t.Fatalf("段号错位：%v，%v", numbers, err)
	}
	converted[2] = "☑1其他选项"
	if numbers, err := legacyAnchorNumbers(original, converted); !errors.Is(err, ErrInvalid) || numbers != nil {
		t.Fatalf("发生实质变化时不应返回书签映射：%v，%v", numbers, err)
	}
}

// TestLegacyPreviewHandlesRepeatedTextBox 用途 跳过重复的文本框段且保留后续表格定位。
// 参数 t 为测试上下文。
// 返回值 无。
func TestLegacyPreviewHandlesRepeatedTextBox(t *testing.T) {
	numbers, err := legacyAnchorNumbers([]string{"编号", "", "选项"},
		[]string{"编号编号", "选项"})
	if err != nil || !slices.Equal(numbers, []int{0, 3}) {
		t.Fatalf("重复文本框影响了后续段号：%v，%v", numbers, err)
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
