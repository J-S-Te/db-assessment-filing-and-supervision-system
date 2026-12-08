package filingaudit

import (
	"bytes"
	"context"
	"io"
	"testing"
)

// TestPreparedParseReusesPDFBodiesAndCoordinates 用途 验证同一原件跨解析上下文时复用正文和坐标。
// 参数 t 为合成原件、可计数的文字层和坐标读取器测试上下文。
// 返回值 无；解析重新执行或审核修改污染原件缓存时失败。
func TestPreparedParseReusesPDFBodiesAndCoordinates(t *testing.T) {
	var model *DeepSeek
	payload := []byte("合成原件\x00备案预热坐标回归")
	var parseCount, anchorCount int
	pdf := func(_ context.Context, source io.ReadSeeker) ([]string, error) {
		parseCount++
		data, err := io.ReadAll(source)
		return []string{string(data)}, err
	}
	attach := func(_ context.Context, _ io.ReadSeeker, lines []Line) error {
		anchorCount++
		lines[0].PDFAnchor.Page = 1
		return nil
	}
	first, err := model.ParsePreparedReviewMaterial(t.Context(), "a.pdf", bytes.NewReader(payload), int64(len(payload)), pdf, attach)
	if err != nil || len(first) == 0 || first[0].PDFAnchor.Page != 1 {
		t.Fatalf("初次预提取解析及锚点失败：%+v，%v", first, err)
	}
	first[0].Text = "当前办件改写"
	second, err := model.ParsePreparedReviewMaterial(t.Context(), "b.PDF", bytes.NewReader(payload), int64(len(payload)), pdf, attach)
	if err != nil || len(second) == 0 || second[0].Text == first[0].Text || second[0].PDFAnchor.Page != 1 {
		t.Fatalf("缓存的原文或真实坐标丢失：%+v，%v", second, err)
	}
	if parseCount != 1 || anchorCount != 1 {
		t.Fatalf("同一份只执行一次解析及坐标读取：%d，%d", parseCount, anchorCount)
	}
}
