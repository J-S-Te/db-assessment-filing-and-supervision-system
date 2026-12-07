package main

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"grade-business/internal/filingaudit"
	"grade-business/internal/wordtext"
)

// convertedTopologyInput 用途 为旧 DOC 入口提供固定的 LibreOffice 输出并保留原件摘要身份。
// 参数 t 为测试上下文，root 为安放替身的独立工具目录。
// 返回值 入库原件、转换后的内容流、大小以及解析出的带锚点正文。
func convertedTopologyInput(t *testing.T, root string) ([]byte, io.ReaderAt, int64, []filingaudit.Line) {
	t.Helper()
	t.Setenv("PATH", root)
	original, err := os.ReadFile("testdata/legacy-topology.doc")
	if err != nil {
		t.Fatal(err)
	}
	body := `<w:p><w:r><w:t>定级报告</w:t></w:r></w:p><w:p/>
<w:p><w:r><w:t>图 1 网络结构拓扑图</w:t></w:r></w:p>` + filingPictureParagraph("rId1") +
		`<w:p/><w:p><w:r><w:t>其他说明</w:t></w:r></w:p><w:p/>` + filingPictureParagraph("rId2")
	converted := filepath.Join(root, "fixture.docx")
	if err := os.WriteFile(converted, filingWordFixture(t, body), 0600); err != nil {
		t.Fatal(err)
	}
	visionTestExecutable(t, root, "soffice", fmt.Sprintf("/bin/cp %q material.docx", converted))
	source, size, cleanup, err := wordtext.OpenWordDOCX(t.Context(), "原件.DOC", bytes.NewReader(original), int64(len(original)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(cleanup)
	lines, err := filingaudit.Parse(t.Context(), "副本.docx", source, size, nil)
	if err != nil || len(lines) != 8 || lines[2].Text != "图 1 网络结构拓扑图" {
		t.Fatalf("转换后的同一正文应保留图题和两个图片段：%v，%v", lines, err)
	}
	return original, source, size, lines
}

// TestLegacyReportUsesAnchoredTopologyForLocalOCR 用途 验证转换后的 DOC 仅将正文中匹配的图像用于本机 OCR。
// 参数 t 为合成原件、DOCX 转换和本机 OCR 替身。
// 返回值 无。
func TestLegacyReportUsesAnchoredTopologyForLocalOCR(t *testing.T) {
	root := t.TempDir()
	_, source, size, lines := convertedTopologyInput(t, root)
	visionTestExecutable(t, root, "tesseract", `if [ "$1" = "--list-langs" ]; then
  printf 'chi_sim\neng\n'
else
  printf '核心交换机'
fi`)
	docs := []filingaudit.Document{{Kind: "classification_report", Lines: lines}}
	budget := 3
	readFilingEvidence(t.Context(), docs, lines, "原件.docx", source, size, nil, &budget)
	got := docs[0]
	if len(got.LocalTopologyText) != 1 || got.LocalTopologyText[0].Text != "核心交换机" ||
		got.LocalTopologyText[0].Location != "第 4 段 · 内嵌图像 image1.png" || len(got.Images) != 0 || budget != 2 {
		t.Fatalf("仅图题关联的正文图片可进行本机 OCR：%+v，剩余额度 %d", got, budget)
	}
}

// TestLegacyVisionApprovalUsesExactEmbeddedTopology 用途 验证原件摘要和准确的新图片审批，旧段号保持待核。
// 参数 t 为转换原件与匹配及不匹配的审批。
// 返回值 无。
func TestLegacyVisionApprovalUsesExactEmbeddedTopology(t *testing.T) {
	original, source, size, lines := convertedTopologyInput(t, t.TempDir())
	for _, test := range []struct {
		name, media string
		paragraph   int
		wrongHash   bool
		wrongImage  bool
		want        bool
	}{
		{name: "新审批绑定上传原件和图片", media: "image1.png", want: true},
		{name: "旧段号须重审", paragraph: 4},
		{name: "缺少可核实图片", media: "missing.png"},
		{name: "其他原件摘要", media: "image1.png", wrongHash: true},
		{name: "转换后同名图片摘要不同", media: "image1.png", wrongImage: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			approvedSource := original
			if test.wrongHash {
				approvedSource = []byte("another source")
			}
			var imageDigest string
			if image, ok := filingaudit.FilingWordImage(source, size, test.media); ok {
				imageDigest = fmt.Sprintf("%x", sha256.Sum256(image.Data))
			}
			if test.wrongImage {
				imageDigest = fmt.Sprintf("%x", sha256.Sum256([]byte("other image")))
			}
			model := filingVisionTestModel(t, approvedSource, []filingaudit.VisionRegion{{
				RuleID: "assets", Question: "对照报告中的网络拓扑", DOCParagraph: test.paragraph, WordImage: test.media,
				WordImageSHA256: imageDigest,
				ImageWidth:      24, ImageHeight: 24, Crop: filingaudit.VisionRect{Width: 24, Height: 24},
			}})
			docs := []filingaudit.Document{{Kind: "classification_report", Lines: lines}}
			budget := 1
			readFilingEvidence(t.Context(), docs, lines, "原件.docx", source, size, model, &budget)
			images := docs[0].Images
			if !test.want {
				if len(images) != 0 {
					t.Fatal("无效审批不得生成待发送图片")
				}
				if test.paragraph != 0 && (len(docs[0].VisualGaps) == 0 ||
					!strings.Contains(docs[0].VisualGaps[0].Reason, "重新审批")) {
					t.Fatalf("旧段号不能静默丢失：%+v", docs[0].VisualGaps)
				}
				return
			}
			if len(images) != 1 || !images[0].Approved || !images[0].Topology ||
				!strings.HasPrefix(images[0].Location, "第 4 段 · 内嵌图像") {
				t.Fatalf("应生成新审批图片的拓扑图：%+v", images)
			}
			crop, err := png.Decode(bytes.NewReader(images[0].Data))
			if err != nil || crop.Bounds().Dx() != 24 || crop.Bounds().Dy() != 24 {
				t.Fatalf("审批全图应保持原始像素范围：%v，%v", crop, err)
			}
		})
	}
}

// TestLegacyReportLeavesTopologyGapWithoutOwnedImage 用途 验证转换后图题不能关联其它材料范围的图片。
// 参数 t 为合订材料被划分为报告和备案表的测试。
// 返回值 无。
func TestLegacyReportLeavesTopologyGapWithoutOwnedImage(t *testing.T) {
	_, source, size, lines := convertedTopologyInput(t, t.TempDir())
	docs := []filingaudit.Document{
		{Kind: "classification_report", ScopeID: "classification_report", Lines: lines[:3]},
		{Kind: "filing_form", ScopeID: "filing_form", Lines: lines[3:]},
	}
	budget := 3
	readFilingEvidence(t.Context(), docs, lines, "原件.docx", source, size, nil, &budget)
	got := docs[0]
	if len(got.LocalTopologyText) != 0 || len(got.VisualGaps) != 1 || got.VisualGaps[0].Location != "第 3 段" ||
		!strings.Contains(got.VisualGaps[0].Reason, "无法确认") || budget != 3 {
		t.Fatalf("跨材料找不到已确认图像时应保留待核：%+v", got)
	}
}

// TestApprovedPDFAssetsRequiresPhysicalTopologyCaption 验证只有原审批页的明确图题会关联拓扑审核。
// 参数 t 提供 PDF 渲染替身、已批准物理页和存在或缺少明确图题的正文。
// 返回值 无。
func TestApprovedPDFAssetsRequiresPhysicalTopologyCaption(t *testing.T) {
	root := t.TempDir()
	t.Setenv("PATH", root)
	var picture bytes.Buffer
	if err := jpeg.Encode(&picture, image.NewRGBA(image.Rect(0, 0, 24, 24)), nil); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "pdftoppm.jpg"), picture.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	visionTestExecutable(t, root, "pdftoppm", `[ "$3" = 2 ] && [ "$5" = 2 ] && exec /bin/cat "$0.jpg"`)
	payload := []byte("source for the controlled PDF renderer")
	model := filingVisionTestModel(t, payload, []filingaudit.VisionRegion{filingTestVisionRegion("assets", "", 2)})
	for _, test := range []struct {
		name, page, text string
		topology         bool
	}{
		{"审批的同一页", "第 2 页", "图 2-1 网络结构拓扑图", true},
		{"紧邻的其他物理页", "第 1 页", "图 2-1 网络结构拓扑图", false},
		{"正文叙述", "第 2 页", "本节说明如何审核网络拓扑图。", false},
	} {
		t.Run(test.name, func(t *testing.T) {
			docs := []filingaudit.Document{{Kind: "classification_report", Lines: []filingaudit.Line{
				{Location: test.page, Text: test.text},
			}}}
			budget := 3
			readFilingEvidence(t.Context(), docs, nil, "报告.pdf", bytes.NewReader(payload), int64(len(payload)), model, &budget)
			if images := docs[0].Images; len(images) != 1 || !images[0].Approved || images[0].Topology != test.topology {
				t.Fatalf("审批的同一物理页存在明确图题时才标记拓扑：%+v", images)
			}
		})
	}
}
