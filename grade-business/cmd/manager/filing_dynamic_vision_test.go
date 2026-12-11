package main

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"grade-business/internal/filingaudit"
)

// TestFilingTopologyCaptionRecognizesActualCaption 用途 验证 PDF 动态区域依照图题而非任意正文。
// 参数 t 为本地图题识别测试上下文。
// 返回值 无，漏掉实际图题或把描述误认为图题时失败。
func TestFilingTopologyCaptionRecognizesActualCaption(t *testing.T) {
	for _, text := range []string{"图 2-1 网络拓扑图", "网络结构如下。\n图三 系统架构图\n其他说明"} {
		if !filingTopologyCaption(text) {
			t.Errorf("未识别图题 %q", text)
		}
	}
	if filingTopologyCaption("本节用于说明设备出入口，可参考附件中的系统架构图，内容仅供说明。") {
		t.Fatal("正文不是图题")
	}
}

// TestDynamicVisionExtractionRedactsBeforeExternalCall 用途 验证未命中静态区域的报告拓扑图会被动态提取并在外发前遮盖。
// 参数 t 为合成 DOCX 和本机 Tesseract 替身测试环境。
// 返回值 无。
func TestDynamicVisionExtractionRedactsBeforeExternalCall(t *testing.T) {
	root := t.TempDir()
	t.Setenv("PATH", root)
	visionTestExecutable(t, root, "tesseract", `if [ "$1" = "--list-langs" ]; then
  printf 'chi_sim\neng\n'
  exit 0
fi
printf '5\t1\t1\t1\t1\t1\t2\t2\t12\t8\t90\t13800138000\n'
`)
	payload := filingWordFixture(t, `<w:p><w:r><w:t>网络拓扑图</w:t></w:r></w:p>`+filingPictureParagraph("rId1"))
	source := bytes.NewReader(payload)
	lines, err := filingaudit.Parse(t.Context(), "报告.docx", source, int64(len(payload)), nil)
	if err != nil || len(lines) == 0 {
		t.Fatalf("解析合成报告失败：%v", err)
	}
	for i := range lines {
		if len(lines[i].WordImages) > 0 {
			lines[i].TopologyImages = lines[i].WordImages
		}
	}
	doc := &filingaudit.Document{Kind: "classification_report", Lines: lines}
	prepareFilingImageEvidence(filingaudit.WithTargetImageAuthorization(context.Background()), doc, ".docx", source, int64(len(payload)), true, true)
	if len(doc.TargetImages) != 1 {
		t.Fatalf("未命中静态区域时应动态提取一张目标图：%+v", doc.TargetImages)
	}
	image := doc.TargetImages[0]
	if !image.Dynamic || !image.PixelRedacted || image.MaskedRegions == 0 || len(image.Data) == 0 ||
		!strings.HasPrefix(image.MIME, "image/png") {
		t.Fatalf("动态图未完成本机遮盖：%+v", image)
	}
}
