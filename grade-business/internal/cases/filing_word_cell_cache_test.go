package cases

import (
	"archive/zip"
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"grade-business/internal/wordtext"
)

// TestFilingWordRebuildsLayoutFromOldDOCX 用途 验证旧 DOC 缓存就地生成格位书签且保持同一段号前缀。
// 参数 t 为仅提供历史缓存的测试上下文。
// 返回值 无。
func TestFilingWordRebuildsLayoutFromOldDOCX(t *testing.T) {
	const xml = `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>
<w:tbl><w:tr><w:tc><w:p><w:r><w:t>实填值</w:t></w:r></w:p></w:tc></w:tr></w:tbl>
</w:body></w:document>`
	var raw bytes.Buffer
	archive := zip.NewWriter(&raw)
	part, err := archive.Create("word/document.xml")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(part, xml); err != nil {
		t.Fatal(err)
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "normalized.docx"), raw.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	_, prefix, err := wordtext.AnchoredDOCX(bytes.NewReader(raw.Bytes()), int64(raw.Len()))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "prefix"), []byte(prefix), 0600); err != nil {
		t.Fatal(err)
	}
	if err := ensureFilingWordLayout(dir); err != nil {
		t.Fatal(err)
	}
	preview, size, gotPrefix, err := readFilingWordArtifact(dir, true)
	if err != nil {
		t.Fatal(err)
	}
	defer preview.Close()
	result, err := zip.NewReader(preview, size)
	if err != nil {
		t.Fatal(err)
	}
	content, err := result.Open("word/document.xml")
	if err != nil {
		t.Fatal(err)
	}
	defer content.Close()
	marked, err := io.ReadAll(content)
	if err != nil || gotPrefix != prefix || !strings.Contains(string(marked), prefix+"cell_1_1_1") {
		t.Fatalf("历史 Word 缓存没有恢复原件格位书签：%v", err)
	}
}
