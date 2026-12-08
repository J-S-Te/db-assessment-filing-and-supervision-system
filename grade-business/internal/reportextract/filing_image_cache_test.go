package reportextract

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

// TestFilingImageOCRReusesPixelsByMode 用途 验证同图本机 OCR 的结果复用及取证模式隔离。
// 参数 t 为独立 Tesseract 替身和合成原图测试上下文。
// 返回值 无；重复执行识别、不同模式混用或缓存被调用方修改时测试失败。
func TestFilingImageOCRReusesPixelsByMode(t *testing.T) {
	root := t.TempDir()
	counter := filepath.Join(root, "calls")
	mock := fmt.Sprintf(`#!/bin/sh
if [ "$1" = --list-langs ]; then
  printf 'chi_sim\neng\n'
  exit 0
fi
for arg do
  if [ "$arg" = tsv ]; then
    printf 'tsv\n' >> %q
    printf '5\t1\t1\t1\t1\t1\t9\t9\t30\t18\t98\t涉密\n'
    exit 0
  fi
done
printf 'text\n' >> %q
printf '设备\n'
`, counter, counter)
	if err := os.WriteFile(filepath.Join(root, "tesseract"), []byte(mock), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", root+string(os.PathListSeparator)+os.Getenv("PATH"))
	img := image.NewRGBA(image.Rect(0, 0, 48, 48))
	draw.Draw(img, img.Bounds(), image.NewUniform(color.White), image.Point{}, draw.Src)
	var source bytes.Buffer
	if err := png.Encode(&source, img); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		text, err := FilingImageText(t.Context(), bytes.Clone(source.Bytes()))
		if text != "设备" || err != nil {
			t.Fatalf("拓扑图文字应保持原识别内容：%q，%v", text, err)
		}
	}
	first, count, err := RedactFilingImage(t.Context(), source.Bytes())
	if count != 1 || err != nil {
		t.Fatalf("视觉候选图应返回遮盖结果：%d，%v", count, err)
	}
	first[0] = 0
	second, count, err := RedactFilingImage(t.Context(), source.Bytes())
	if count != 1 || err != nil || len(second) == 0 || second[0] == 0 {
		t.Fatalf("视觉候选图缓存必须隔离输出切片：%d，%v", count, err)
	}
	calls, err := os.ReadFile(counter)
	if err != nil || string(calls) != "text\ntsv\n" {
		t.Fatalf("同图每种识别模式仅能运行一次，记录：%q，%v", calls, err)
	}
}
