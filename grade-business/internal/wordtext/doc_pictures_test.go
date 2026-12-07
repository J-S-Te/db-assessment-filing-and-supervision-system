package wordtext

import (
	"archive/zip"
	"bytes"
	"image"
	"image/png"
	"os"
	"slices"
	"strings"
	"testing"
)

// TestLegacyFilingFormEmbeddedProof 用途 验证制式 DOC 转换后保留实际勾选和图片所在单元格。
// 参数 t 为显式提供含图片原件的可选集成测试上下文。
// 返回值 无。
func TestLegacyFilingFormEmbeddedProof(t *testing.T) {
	fixture := os.Getenv("FILING_WORD_PICTURE_TEST_DOC")
	if fixture == "" {
		t.Skip("未提供含合成证明图片的旧版 Word 备案表")
	}
	source, size, cleanup := convertedIntegrationWord(t, fixture)
	defer cleanup()
	rows, _, pictures, _, err := DOCXWithTablesAndPictures(source, size)
	if err != nil {
		t.Fatal(err)
	}
	text := strings.Join(rows, " ")
	if !strings.Contains(text, "☑是") || !strings.Contains(text, "□否") {
		t.Fatal("表四实际勾选及未勾选项未按原位置保留")
	}
	if !slices.ContainsFunc(pictures, func(p Picture) bool {
		return p.VerifiedImage && p.Paragraph > 0 && p.Paragraph < len(rows) &&
			strings.Contains(strings.Join(rows[max(0, p.Paragraph-2):p.Paragraph+1], " "), "云平台的备案证明")
	}) {
		t.Fatalf("云平台备案证明缺少可定位的图片：%+v", pictures)
	}
}

// TestConvertedWordPicturesRequireVisibleEmbeddedShape 用途 覆盖正文段号、外链、非正文及损坏图像边界。
// 参数 t 为模拟 LibreOffice 转换产物的测试上下文。
// 返回值 无。
func TestConvertedWordPicturesRequireVisibleEmbeddedShape(t *testing.T) {
	var raster bytes.Buffer
	if err := png.Encode(&raster, image.NewRGBA(image.Rect(0, 0, 16, 16))); err != nil {
		t.Fatal(err)
	}
	var document bytes.Buffer
	archive := zip.NewWriter(&document)
	parts := map[string][]byte{
		"word/document.xml": []byte(`<w:document xmlns:w="` + wordNamespace + `"
	xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main"
	xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"><w:body>
<w:p><w:r><w:t>🙂</w:t></w:r></w:p>
<w:p><w:r><w:instrText>code</w:instrText><w:t>值</w:t><w:drawing><a:blip r:embed="embedded"/></w:drawing></w:r></w:p>
<w:p><w:r><w:t>无</w:t><a:blip r:embed="embedded"/><w:drawing><a:blip r:embed="linked"/><a:blip r:embed="bad"/></w:drawing></w:r></w:p>
</w:body></w:document>`),
		"word/_rels/document.xml.rels": []byte(`<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">
<Relationship Id="embedded" Target="media/picture.png" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/image"/>
<Relationship Id="linked" TargetMode="External" Target="https://example.invalid/image.png" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/image"/>
<Relationship Id="bad" Target="media/bad.png" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/image"/>
</Relationships>`),
		"word/media/picture.png": raster.Bytes(), "word/media/bad.png": []byte("not an image"),
	}
	for name, body := range parts {
		part, err := archive.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := part.Write(body); err != nil {
			t.Fatal(err)
		}
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	rows, _, pictures, _, err := DOCXWithTablesAndPictures(bytes.NewReader(document.Bytes()), int64(document.Len()))
	if err != nil || !slices.Equal(rows, []string{"🙂", "值", "无"}) {
		t.Fatalf("字段指令不能遮蔽原文与图片段号：%+v，%v", rows, err)
	}
	var verified []Picture
	for _, picture := range pictures {
		if picture.VerifiedImage {
			verified = append(verified, picture)
		}
	}
	if len(verified) != 1 || verified[0].Paragraph != 1 || verified[0].Name != "picture.png" {
		t.Fatalf("仅真实可见的内嵌图可成为证据：%+v", verified)
	}
}
