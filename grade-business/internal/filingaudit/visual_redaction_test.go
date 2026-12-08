package filingaudit

import (
	"bytes"
	"context"
	"errors"
	"testing"
)

// TestVisualInputRequiresLocalRedaction 用途 验证旧静态裁切及原图 OCR 两条输入都必须完成遮盖。
// 参数 t 为独立替身和已授权图像的测试上下文。
// 返回值 无，任何原始图字节逃逸时失败。
func TestVisualInputRequiresLocalRedaction(t *testing.T) {
	const private = "待遮盖的原始图"
	var calls int
	model := (&DeepSeek{}).WithImageRedaction(func(_ context.Context, data []byte) ([]byte, int, error) {
		calls++
		if !bytes.Equal(data, []byte(private)) {
			return nil, 0, errors.New("不支持该图")
		}
		return []byte("已遮盖 PNG"), 1, nil
	})
	image := Image{Data: []byte(private), originalOCRImage: []byte(private), MIME: "image/jpeg"}
	safe, err := model.sealVisualInput(t.Context(), image)
	if err != nil || calls != 2 || safe.MIME != "image/png" || !safe.PixelRedacted ||
		bytes.Equal(safe.Data, image.Data) || bytes.Equal(safe.originalOCRImage, image.originalOCRImage) {
		t.Fatalf("两处图像数据都应脱敏：calls=%d，err=%v", calls, err)
	}
	if visualRegionID(safe) != visualRegionID(image) {
		t.Fatal("图像脱敏不能改变该原件裁切在前端和覆盖账本中的定位身份")
	}
	image.originalOCRImage = []byte("OCR 不可读图像")
	if safe, err = model.sealVisualInput(t.Context(), image); err == nil || len(safe.Data) != 0 || len(safe.originalOCRImage) != 0 {
		t.Fatalf("无法脱敏时应拦截该视觉请求，err=%v", err)
	}
}
