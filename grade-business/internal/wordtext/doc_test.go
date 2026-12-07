package wordtext

import (
	"errors"
	"slices"
	"testing"
)

// TestWordDocumentReadsMixedText 用途 验证统一 Word 正文保留混合文字、表格和可见域值。
// 参数 t 为模拟转换后 XML 的测试上下文。
// 返回值 无。
func TestWordDocumentReadsMixedText(t *testing.T) {
	part := `<w:document xmlns:w="` + wordNamespace + `"><w:body>
<w:p><w:r><w:t>A€</w:t></w:r></w:p>
<w:tbl><w:tr><w:tc><w:p><w:r><w:t>表格</w:t></w:r></w:p></w:tc></w:tr></w:tbl>
<w:p><w:r><w:instrText>FORMTEXT</w:instrText><w:t>选中值</w:t></w:r></w:p>
</w:body></w:document>`
	got, err := readParagraphs([]byte(part), nil, nil)
	if err != nil || !slices.Equal(got, []string{"A€", "表格", "选中值"}) {
		t.Fatalf("统一读取混合文字：%q，%v", got, err)
	}
	if _, err := readParagraphs([]byte(part[:len(part)-6]), nil, nil); !errors.Is(err, ErrInvalid) {
		t.Fatalf("应拒绝截断正文，err=%v", err)
	}
}
