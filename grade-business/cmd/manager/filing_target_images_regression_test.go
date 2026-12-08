package main

import (
	"bytes"
	"slices"
	"testing"

	"grade-business/internal/filingaudit"
)

// TestCloudCertificateImagesUseAllPhysicalRowCells 用途 验证表四独立的证明行可从任一单元格取得可见附图。
// 参数 t 为包含左侧、远列及相邻无关图片的合成 Word 测试上下文。
// 返回值 无。
func TestCloudCertificateImagesUseAllPhysicalRowCells(t *testing.T) {
	payload := filingWordFixture(t, `
<w:p><w:r><w:t>表四 新技术新应用场景</w:t></w:r></w:p>
<w:tbl><w:tr><w:tc>`+filingPictureParagraph("rId1")+`</w:tc>
<w:tc><w:p><w:r><w:t>云平台的备案证明</w:t></w:r></w:p></w:tc><w:tc><w:p/></w:tc>
<w:tc>`+filingPictureParagraph("rId2")+filingPictureParagraph("rId1")+`</w:tc></w:tr>
<w:tr><w:tc><w:p><w:r><w:t>其他图像</w:t></w:r></w:p></w:tc><w:tc>`+
		filingPictureParagraph("rId2")+`</w:tc></w:tr></w:tbl>`)
	source := bytes.NewReader(payload)
	size := int64(len(payload))
	lines, err := filingaudit.Parse(t.Context(), "备案表.docx", source, size, nil)
	if err != nil {
		t.Fatal(err)
	}
	doc := filingaudit.Document{Kind: "filing_form", FileName: "备案表.docx", Lines: lines}
	var locations []string
	for _, image := range readTargetVisionImages(doc, source, size) {
		locations = append(locations, image.Location)
	}
	want := []string{"第 2 段 · 内嵌图像 image1.png", "第 5 段 · 内嵌图像 image2.png",
		"第 6 段 · 内嵌图像 image1.png"}
	if !slices.Equal(locations, want) {
		t.Fatalf("应仅定位同一证明行的实际图片段落，实际为 %v", locations)
	}
}
