package filingaudit

import (
	"context"
	"log/slog"
)

// ImageRedactor 校验并在本机遮盖 OCR 命中的图像敏感像素。
type ImageRedactor func(context.Context, []byte) ([]byte, int, error)

// WithImageRedaction 用途 为正式运行的备案视觉客户端安装外发前的本机 OCR 脱敏。
// 参数 redact 为同源的本机 OCR 及像素遮盖实现。
// 返回值 保留同一模型限额且要求先完成脱敏的客户端。
func (d *DeepSeek) WithImageRedaction(redact ImageRedactor) *DeepSeek {
	if d == nil {
		return nil
	}
	ready := *d
	ready.redactImage = redact
	return &ready
}

// sealVisualInput 用途 确保模型可能收到的裁切或原图 OCR 内容都经过脱敏。
// 参数 ctx、image 为已授权区域的处理上下文和内存候选。
// 返回值 脱敏后的栅格数据；本机脱敏失败时现有核验按技术缺口收口。
func (d *DeepSeek) sealVisualInput(ctx context.Context, image Image) (Image, error) {
	if d.redactImage == nil || image.PixelRedacted {
		return image, nil
	}
	var count int
	var err error
	if len(image.Data) != 0 {
		image.visualSourceDigest = visualRegionID(image)
		image.Data, count, err = d.redactImage(ctx, image.Data)
		if err != nil || len(image.Data) == 0 {
			return Image{}, modelUnavailable
		}
		image.MIME = "image/png"
	}
	if len(image.originalOCRImage) != 0 {
		var more int
		image.originalOCRImage, more, err = d.redactImage(ctx, image.originalOCRImage)
		if err != nil || len(image.originalOCRImage) == 0 {
			return Image{}, modelUnavailable
		}
		count += more
	}
	slog.Info("备案视觉数据已脱敏", "rule", image.RuleID, "location", image.Location, "maskedRegions", count)
	image.PixelRedacted = true
	return image, nil
}
