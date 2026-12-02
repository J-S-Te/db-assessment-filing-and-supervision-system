package main

import (
	"bytes"
	"image"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"grade-business/internal/filingaudit"
)

// TestLegacyReportUsesAnchoredTopologyForLocalOCR 验证 DOC 的正文图题和真实内嵌图像只进入本机核验。
// 参数 t 提供带正文图片锚点的合成 DOC 和本机 OCR 替身。
// 返回值 无。
func TestLegacyReportUsesAnchoredTopologyForLocalOCR(t *testing.T) {
	root := t.TempDir()
	t.Setenv("PATH", root)
	visionTestExecutable(t, root, "tesseract", `if [ "$1" = "--list-langs" ]; then
  printf 'chi_sim\neng\n'
else
  printf '核心交换机'
fi`)
	payload, err := os.ReadFile("testdata/legacy-topology.doc")
	if err != nil {
		t.Fatal(err)
	}
	source := bytes.NewReader(payload)
	lines, err := filingaudit.Parse(t.Context(), "原件.doc", source, int64(len(payload)), nil)
	if err != nil || len(lines) < 8 || lines[2].Text != "图 1 网络结构拓扑图" {
		t.Fatalf("合成原件应保留图题和两个正文图片段：%v，%v", lines, err)
	}
	docs := []filingaudit.Document{{Kind: "classification_report", Lines: lines}}
	budget := 3
	readFilingEvidence(t.Context(), docs, nil, "原件.doc", source, int64(len(payload)), nil, &budget)
	got := docs[0]
	if len(got.LocalTopologyText) != 1 || got.LocalTopologyText[0].Text != "核心交换机" ||
		got.LocalTopologyText[0].Location != "第 4 段 · 旧版内嵌图像" || len(got.Images) != 0 || budget != 2 {
		t.Fatalf("仅图题关联的正文图片可进行本机 OCR：%+v，剩余额度 %d", got, budget)
	}
}

// TestLegacyVisionApprovalUsesExactEmbeddedTopology 验证审批绑定 DOC 摘要和定位后仅交付选中图片。
// 参数 t 提供合成原件以及相符和不相符的审批。
// 返回值 无。
func TestLegacyVisionApprovalUsesExactEmbeddedTopology(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	payload, err := os.ReadFile("testdata/legacy-topology.doc")
	if err != nil {
		t.Fatal(err)
	}
	source := bytes.NewReader(payload)
	lines, err := filingaudit.Parse(t.Context(), "原件.doc", source, int64(len(payload)), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name      string
		paragraph int
		wrongHash bool
		want      bool
	}{
		{name: "原审批文件及图像", paragraph: 4, want: true},
		{name: "同原件非拓扑图片", paragraph: 8},
		{name: "其他原件摘要", paragraph: 4, wrongHash: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			original := payload
			if test.wrongHash {
				original = []byte("another source")
			}
			model := filingVisionTestModel(t, original, []filingaudit.VisionRegion{{
				RuleID: "assets", Question: "对照报告中的网络拓扑", DOCParagraph: test.paragraph,
				ImageWidth: 96, ImageHeight: 48, Crop: filingaudit.VisionRect{Width: 96, Height: 48},
			}})
			docs := []filingaudit.Document{{Kind: "classification_report", Lines: lines}}
			budget := 1
			readFilingEvidence(t.Context(), docs, nil, "原件.doc", source, int64(len(payload)), model, &budget)
			images := docs[0].Images
			if !test.want {
				if len(images) != 0 {
					t.Fatal("不相符的审批不得生成待送检图片")
				}
				return
			}
			if len(images) != 1 || !images[0].Approved || !images[0].Topology ||
				!strings.HasPrefix(images[0].Location, "第 4 段 · 旧版内嵌图像") {
				t.Fatalf("应生成原审批段落的拓扑图：%+v", images)
			}
			crop, err := png.Decode(bytes.NewReader(images[0].Data))
			if err != nil || crop.Bounds().Dx() != 96 || crop.Bounds().Dy() != 48 {
				t.Fatalf("审批全图应保持原始像素范围：%v，%v", crop, err)
			}
		})
	}
}

// TestLegacyReportLeavesTopologyGapWithoutOwnedImage 验证图题和图像来自不同范围时不会引用邻份文件的图片。
// 参数 t 提供同一原件图题和范围被切分的测试。
// 返回值 无。
func TestLegacyReportLeavesTopologyGapWithoutOwnedImage(t *testing.T) {
	payload, err := os.ReadFile("testdata/legacy-topology.doc")
	if err != nil {
		t.Fatal(err)
	}
	source := bytes.NewReader(payload)
	lines, err := filingaudit.Parse(t.Context(), "原件.doc", source, int64(len(payload)), nil)
	if err != nil || len(lines) < 4 {
		t.Fatalf("无法读取测试原件：%v", err)
	}
	docs := []filingaudit.Document{
		{Kind: "classification_report", ScopeID: "classification_report", Lines: lines[:3]},
		{Kind: "filing_form", ScopeID: "filing_form", Lines: lines[3:]},
	}
	budget := 3
	readFilingEvidence(t.Context(), docs, lines, "原件.doc", source, int64(len(payload)), nil, &budget)
	got := docs[0]
	if len(got.LocalTopologyText) != 0 || len(got.VisualGaps) != 1 || got.VisualGaps[0].Location != "第 3 段" ||
		!strings.Contains(got.VisualGaps[0].Reason, "无法确认") || budget != 3 {
		t.Fatalf("图题不能作为已定位图像，须保留对应待核范围：%+v", got)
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
