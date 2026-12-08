package reportextract

import (
	"image"
	"image/color"
	"math"
	"testing"
)

// TestFilingImageMasksSensitiveTokens 用途 验证相邻 OCR 词块组成的手机号会被定位遮盖。
// 参数 t 为独立像素坐标测试上下文。
// 返回值 无，漏检号码或误遮盖备案编号时失败。
func TestFilingImageMasksSensitiveTokens(t *testing.T) {
	tsv := "5\t1\t1\t1\t1\t1\t20\t4\t18\t8\t90\t138\n" +
		"5\t1\t1\t1\t1\t2\t50\t4\t32\t8\t90\t00138000\n" +
		"5\t1\t1\t1\t2\t1\t20\t24\t70\t8\t90\t33001102030-11234\n"
	boxes := filingImageMasks([]byte(tsv), image.Rect(0, 0, 100, 100))
	if len(boxes) != 1 || !image.Pt(50, 8).In(boxes[0]) || image.Pt(50, 28).In(boxes[0]) {
		t.Fatalf("遮盖像素范围不正确：%v", boxes)
	}
}

// TestRedSealRegionRejectsRedBanner 用途 核对圆形印迹的形状判定与横幅排除。
// 参数 t 为合成落款页测试上下文。
// 返回值 无，候选框错误时失败。
func TestRedSealRegionRejectsRedBanner(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 320, 320))
	for y := range 320 {
		for x := range 320 {
			radius := math.Hypot(float64(x-160), float64(y-180))
			if radius >= 53 && radius <= 58 || y < 14 {
				img.Set(x, y, color.RGBA{R: 223, G: 30, B: 34, A: 255})
			}
		}
	}
	box := redStampRegion(img)
	if !image.Pt(160, 180).In(box) || image.Pt(160, 7).In(box) {
		t.Fatalf("检测范围应只包含印章圆环：%v", box)
	}
}
