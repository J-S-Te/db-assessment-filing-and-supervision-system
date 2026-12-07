package reportextract

import (
	"os"
	"os/exec"
	"testing"

	"grade-business/internal/filingaudit"
)

// TestAuditRefactorPDFBoxes 用途 验证真实 PDF 的页面坐标与重复文字的安全降级。
// 参数 t 为当前 Go 测试上下文。
// 返回值 无。
func TestAuditRefactorPDFBoxes(t *testing.T) {
	if _, err := exec.LookPath("pdftotext"); err != nil {
		t.Skip("当前机器没有本地 PDF 提取工具")
	}
	source, err := os.Open("testdata/text.pdf")
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()
	lines := []filingaudit.Line{{Location: "第 1 页", Text: "测评结果汇总"}}
	if err := AttachFilingPDFBoxes(t.Context(), source, lines); err != nil {
		t.Fatal(err)
	}
	anchor := lines[0].PDFAnchor
	if anchor.Page != 1 || anchor.BBox != [4]float64{60, 711.6, 204, 742.8} {
		t.Fatalf("原件坐标不符：%+v", anchor)
	}
	form := filingPDFBoxLine{XMin: 1, YMin: 1, XMax: 20, YMax: 10, Words: []string{"同页重复"}}
	lines = []filingaudit.Line{{Location: "第 1 页", Text: "同页重复"}}
	stampUniquePDFBoxes(lines, []filingPDFBoxPage{{Width: 100, Height: 100, Lines: []filingPDFBoxLine{form, form}}})
	if lines[0].PDFAnchor.Page != 0 {
		t.Fatal("同页同文有多个位置时不可任选坐标")
	}
}
