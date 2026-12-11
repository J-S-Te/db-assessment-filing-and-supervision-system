package wordtext

import "testing"

// TestIsVectorImageData 用途 验证 EMF/WMF 文件头识别，避免把栅格图片或伪造扩展名当矢量图。
func TestIsVectorImageData(t *testing.T) {
	if !IsVectorImageData("image1.emf", []byte{1, 0, 0, 0, 1, 2, 3}) {
		t.Fatal("EMF 文件头未被识别")
	}
	if !IsVectorImageData("image2.wmf", []byte{0xD7, 0xCD, 0xC6, 0x9A, 0}) {
		t.Fatal("WMF placeable 文件头未被识别")
	}
	if IsVectorImageData("image3.png", []byte{0x89, 'P', 'N', 'G'}) {
		t.Fatal("PNG 不应被当作矢量图")
	}
	if IsVectorImageData("image4.emf", []byte{0x89, 'P', 'N', 'G'}) {
		t.Fatal("扩展名与文件头不符时不得识别")
	}
}
