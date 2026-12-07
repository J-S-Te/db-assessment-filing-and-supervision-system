package main

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"grade-business/internal/filingaudit"
)

// TestLocalTopologyKeepsMissingDependencyAtOriginalLocation 验证 OCR 失败时保留可见原图及实际原因。
// 参数 t 为合成定级报告和无 Tesseract 环境的测试。
// 返回值 无。
func TestLocalTopologyKeepsMissingDependencyAtOriginalLocation(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	payload := filingWordFixture(t,
		`<w:p><w:r><w:t>网络结构拓扑图</w:t></w:r></w:p>`+filingPictureParagraph("rId1"))
	source := bytes.NewReader(payload)
	lines, err := filingaudit.Parse(t.Context(), "材料.docx", source, int64(len(payload)), nil)
	if err != nil {
		t.Fatal(err)
	}
	// 同一媒体较早的不完整引用不能遮蔽后面的可见原图。
	lines[0].TopologyImages = []string{"image1.png"}
	budget := 3
	items := readLocalTopologyText(t.Context(), lines, source, int64(len(payload)), &budget)
	if len(items) != 1 || items[0].Location != "第 2 段 · 内嵌图像 image1.png" ||
		items[0].Text != "" || !strings.Contains(items[0].Failure, "Tesseract") || budget != 2 {
		t.Fatalf("已定位但 OCR 依赖缺失时应报告原图和实际原因：%+v", items)
	}
}

// TestParseKeepsVerifiedWordImageOutsideTopology 验证非拓扑图也保留可用于归属的已核实正文锚点。
// 参数 t 为绘图和同媒体非正文绘图引用的合成材料测试。
// 返回值 无。
func TestParseKeepsVerifiedWordImageOutsideTopology(t *testing.T) {
	payload := filingWordFixture(t, filingPictureParagraph("rId1")+
		`<w:p><w:r><a:blip r:embed="rId2"/></w:r></w:p>`)
	source := bytes.NewReader(payload)
	lines, err := filingaudit.Parse(t.Context(), "材料.docx", source, int64(len(payload)), nil)
	if err != nil || len(lines) != 2 {
		t.Fatalf("未解析两段原文：%+v，%v", lines, err)
	}
	if len(lines[0].WordImages) != 1 || lines[0].WordImages[0] != "image1.png" ||
		len(lines[0].TopologyImages) != 0 || len(lines[1].WordImages) != 0 {
		t.Fatalf("批准归属只能使用已核实的正文绘图锚点：%+v", lines)
	}
}

// TestFilingEvidenceRoutesOriginalOCRToMatchingTopology 用途 验证管理入口按报告图像锚点准备 OCR 原图。
// 参数 t 为含拓扑图和普通插图的合成 Word 原件及识别配置。
// 返回值 无。
func TestFilingEvidenceRoutesOriginalOCRToMatchingTopology(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	payload := filingWordFixture(t,
		`<w:p><w:r><w:t>网络结构拓扑图</w:t></w:r></w:p>`+filingPictureParagraph("rId1")+
			`<w:p><w:r><w:t>其他附件说明</w:t></w:r></w:p>`+filingPictureParagraph("rId2"))
	source := bytes.NewReader(payload)
	lines, err := filingaudit.Parse(t.Context(), "报告.docx", source, int64(len(payload)), nil)
	if err != nil {
		t.Fatal(err)
	}
	regions := []filingaudit.VisionRegion{
		{RuleID: "assets", Question: "核对拓扑设备名称", WordImage: "image1.png", OCROriginalImage: true},
		{RuleID: "assets", Question: "核对图中文字", WordImage: "image2.png", OCROriginalImage: true},
	}
	model := filingVisionTestModel(t, payload, regions)
	model, err = model.WithImageTextRecognizer("original-fixture-v1", func(context.Context, []byte) (string, error) {
		t.Error("材料读取阶段只准备识别输入")
		return "", nil
	})
	if err != nil {
		t.Fatal(err)
	}
	docs := []filingaudit.Document{{Kind: "classification_report", Lines: lines}}
	budget := 3
	readFilingEvidence(t.Context(), docs, lines, "报告.docx", source, int64(len(payload)), model, &budget)
	images := docs[0].Images
	original, ok := filingaudit.FilingWordImage(source, int64(len(payload)), "image1.png")
	if !ok || len(images) != 1 || !images[0].Approved || !images[0].Topology ||
		len(images[0].Data) != 0 || images[0].OCRImageDigest != fmt.Sprintf("%x", sha256.Sum256(original.Data)) ||
		images[0].Location != "第 2 段 · 内嵌图像 image1.png" {
		t.Fatalf("应仅保留真实拓扑原图的识别入口和原件位置，区域 %d，取得原图 %t", len(images), ok)
	}
}

// TestFilingEvidenceRoutesApprovedWordRegionsToTheirScopes 验证报告 OCR 及裁切元数据按原段落入链。
// 参数 t 为含备案证明和定级报告拓扑图的合成 DOCX 测试。
// 返回值 无。
func TestFilingEvidenceRoutesApprovedWordRegionsToTheirScopes(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	payload := filingWordFixture(t, `<w:tbl><w:tr><w:tc><w:p><w:r><w:t>云平台的备案证明</w:t></w:r></w:p></w:tc><w:tc>`+
		filingPictureParagraph("rId1")+`</w:tc></w:tr></w:tbl><w:p><w:r><w:t>网络安全等级保护定级报告</w:t></w:r></w:p>
<w:p><w:r><w:t>网络结构拓扑图</w:t></w:r></w:p>`+filingPictureParagraph("rId2"))
	source := bytes.NewReader(payload)
	lines, err := filingaudit.Parse(t.Context(), "合订.docx", source, int64(len(payload)), nil)
	if err != nil || len(lines) != 5 {
		t.Fatalf("未构造出原件的两份正文：%+v，%v", lines, err)
	}
	docs := []filingaudit.Document{
		{Kind: "filing_form", ScopeID: "filing_form", Lines: lines[:2]},
		{Kind: "classification_report", ScopeID: "classification_report", Lines: lines[2:]},
	}
	model := filingVisionTestModel(t, payload, []filingaudit.VisionRegion{
		filingTestVisionRegion("filing_certificate", "image1.png", 0),
		filingTestVisionRegion("assets", "image2.png", 0),
	})
	budget := 3
	readFilingEvidence(t.Context(), docs, lines, "合订.docx", source, int64(len(payload)), model, &budget)
	form, report := docs[0], docs[1]
	if len(form.Images) != 1 || !form.Images[0].Approved || form.Images[0].Topology ||
		form.Images[0].CertificateTechnology != "cloud" || !strings.HasPrefix(form.Images[0].Location, "第 2 段 ·") {
		t.Fatalf("备案证明图没有在备案表范围按原段落归属：%+v", form.Images)
	}
	if len(report.Images) != 1 || !report.Images[0].Approved || !report.Images[0].Topology ||
		report.Images[0].CertificateTechnology != "" || !strings.HasPrefix(report.Images[0].Location, "第 5 段 ·") {
		t.Fatalf("拓扑图没有在报告范围按原段落归属：%+v", report.Images)
	}
	crop, err := png.Decode(bytes.NewReader(report.Images[0].Data))
	if err != nil || crop.Bounds().Dx() != 2 || crop.Bounds().Dy() != 2 {
		t.Fatalf("批准裁切尺寸不符：%v，%v", crop, err)
	}
	if color.RGBAModel.Convert(crop.At(0, 0)) != (color.RGBA{A: 255}) ||
		color.RGBAModel.Convert(crop.At(1, 1)) != color.RGBAModel.Convert(color.White) {
		t.Fatalf("应只遮盖裁切区域中获准覆盖的指定像素：%v", crop)
	}
	if len(form.LocalTopologyText) != 0 || len(report.LocalTopologyText) != 1 ||
		report.LocalTopologyText[0].Location != "第 5 段 · 内嵌图像 image2.png" || budget != 2 {
		t.Fatalf("只应由报告图片使用本机 OCR 额度：%+v，%+v，额度 %d", form.LocalTopologyText, report.LocalTopologyText, budget)
	}
}

// TestFilingEvidenceRejectsSharedAndUnverifiedWordRegions 验证同原件媒体归属不明时保留覆盖缺口。
// 参数 t 为重复引用、范围遗漏和没有绘图引用的合成 Word 材料测试。
// 返回值 无。
func TestFilingEvidenceRejectsSharedAndUnverifiedWordRegions(t *testing.T) {
	payload := filingWordFixture(t, filingPictureParagraph("rId1")+filingPictureParagraph("rId1"))
	source := bytes.NewReader(payload)
	lines, err := filingaudit.Parse(t.Context(), "合订.docx", source, int64(len(payload)), nil)
	if err != nil || len(lines) != 2 {
		t.Fatalf("未得到独立的原始段落：%+v，%v", lines, err)
	}
	form := filingaudit.Document{Kind: "filing_form", ScopeID: "filing_form", Lines: lines[:1]}
	report := filingaudit.Document{Kind: "classification_report", ScopeID: "classification_report", Lines: lines[1:]}
	for _, tt := range []struct {
		name, media, reason string
		docs                []filingaudit.Document
	}{
		{"两范围共用同一媒体", "image1.png", "多个审核范围", []filingaudit.Document{form, report}},
		{"媒体只有归档成员", "image2.png", "缺少可核实", []filingaudit.Document{form, report}},
		{"仅保留一个已确认范围", "image1.png", "未确认或未读取", []filingaudit.Document{
			{Kind: report.Kind, Lines: report.Lines, UnreadableReason: "另一份材料待核实"},
		}},
		{"没有可靠锚点的逻辑范围", "image1.png", "缺少可核实", []filingaudit.Document{
			{Kind: report.Kind, ScopeID: report.ScopeID, UnreadableReason: "未取得正文"},
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			model := filingVisionTestModel(t, payload, []filingaudit.VisionRegion{
				filingTestVisionRegion("assets", tt.media, 0),
			})
			budget := 3
			readFilingEvidence(t.Context(), tt.docs, lines, "合订.docx", source, int64(len(payload)), model, &budget)
			for _, doc := range tt.docs {
				if len(doc.Images) != 0 || len(doc.VisualGaps) != 1 ||
					doc.VisualGaps[0].Location != "内嵌图像 "+tt.media ||
					!strings.Contains(doc.VisualGaps[0].Reason, tt.reason) {
					t.Fatalf("审核范围 %q 应保留具体未覆盖原因：%+v", doc.ScopeID, doc)
				}
			}
		})
	}
}

// TestFilingEvidenceKeepsVisualFallbackAfterSingleDocumentParseFailure 验证已知分件保留批准的视觉回退。
// 参数 t 为无正文、但有既有明确分类的单份合成报告测试。
// 返回值 无。
func TestFilingEvidenceKeepsVisualFallbackAfterSingleDocumentParseFailure(t *testing.T) {
	payload := filingWordFixture(t, filingPictureParagraph("rId1"))
	docs := []filingaudit.Document{{Kind: "classification_report", UnreadableReason: "原件正文无法解析"}}
	model := filingVisionTestModel(t, payload, []filingaudit.VisionRegion{
		filingTestVisionRegion("assets", "image1.png", 0),
	})
	budget := 3
	readFilingEvidence(t.Context(), docs, nil, "分件.docx", bytes.NewReader(payload), int64(len(payload)), model, &budget)
	if len(docs[0].Images) != 1 || !docs[0].Images[0].Approved || len(docs[0].VisualGaps) != 0 ||
		docs[0].UnreadableReason != "原件正文无法解析" || budget != 3 {
		t.Fatalf("已登记类型的原件应保留批准视觉回退和正文缺口：%+v", docs[0])
	}
}

// TestFilingEvidenceRoutesOnlyUnambiguousPhysicalPDFPage 验证 PDF 以渲染的原始物理页归属审批图像。
// 参数 t 为本机 PDF 渲染替身、已分页文字和同页切分的测试。
// 返回值 无。
func TestFilingEvidenceRoutesOnlyUnambiguousPhysicalPDFPage(t *testing.T) {
	root := t.TempDir()
	t.Setenv("PATH", root)
	jpegFile := filepath.Join(root, "pdftoppm.jpg")
	var picture bytes.Buffer
	if err := jpeg.Encode(&picture, image.NewRGBA(image.Rect(0, 0, 24, 24)), nil); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(jpegFile, picture.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	visionTestExecutable(t, root, "pdftoppm", `[ "$3" = 2 ] && [ "$5" = 2 ] && exec /bin/cat "$0.jpg"`)
	payload := []byte("source for the controlled PDF renderer")
	model := filingVisionTestModel(t, payload, []filingaudit.VisionRegion{
		filingTestVisionRegion("assets", "", 2),
	})
	for _, samePage := range []bool{false, true} {
		lines := []filingaudit.Line{{Location: "第 1 页", Text: "备案表"}, {Location: "第 2 页", Text: "定级报告"}}
		if samePage {
			lines[0].Location = "第 2 页"
		}
		docs := []filingaudit.Document{
			{Kind: "filing_form", ScopeID: "filing_form", Lines: lines[:1]},
			{Kind: "classification_report", ScopeID: "classification_report", Lines: lines[1:]},
		}
		budget := 3
		readFilingEvidence(t.Context(), docs, lines, "合订.pdf", bytes.NewReader(payload), int64(len(payload)), model, &budget)
		if samePage {
			for _, doc := range docs {
				if len(doc.Images) != 0 || len(doc.VisualGaps) != 1 || doc.VisualGaps[0].Location != "第 2 页" ||
					!strings.Contains(doc.VisualGaps[0].Reason, "多个审核范围") {
					t.Fatalf("同一物理页横跨两份材料，应标记原页范围不明：%+v", doc)
				}
			}
		} else if len(docs[0].Images) != 0 || len(docs[1].Images) != 1 ||
			!strings.HasPrefix(docs[1].Images[0].Location, "第 2 页 ·") {
			t.Fatalf("只应按原始物理页给报告取证：%+v", docs)
		}
	}
}

// TestLocalTopologySeparatesOCRFailureEmptyLabelsAndBudget 验证本机执行的可观察状态和额度上限。
// 参数 t 为合成图片、受控 Tesseract 替身和本机 OCR 测试。
// 返回值 无。
func TestLocalTopologySeparatesOCRFailureEmptyLabelsAndBudget(t *testing.T) {
	for _, tt := range []struct {
		name, command, failure, text string
		budget                       int
		corrupt, cancelled           bool
	}{
		{name: "工具执行失败", command: "exit 1", failure: "执行失败", budget: 1},
		{name: "实际空结果", command: "exit 0", failure: "未识别到可读标签", budget: 1},
		{name: "仅文字标签", command: "printf '核心交换机'", text: "核心交换机", budget: 1},
		{name: "解码失败", command: "printf '不应识别'", failure: "无法解码", budget: 1, corrupt: true},
		{name: "批次额度用尽", command: "printf '不应识别'", failure: "图片数量上限"},
		{name: "任务取消", command: "printf '不应识别'", failure: "已取消", budget: 1, cancelled: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			t.Setenv("PATH", root)
			visionTestExecutable(t, root, "tesseract", `if [ "$1" = "--list-langs" ]; then
  printf 'chi_sim\neng\n'
  exit 0
fi
`+tt.command)
			body := `<w:p><w:r><w:t>网络结构拓扑图</w:t></w:r></w:p>` + filingPictureParagraph("rId1")
			var invalid []string
			if tt.corrupt {
				invalid = []string{"word/media/image1.png"}
			}
			payload := filingWordFixture(t, body, invalid...)
			source := bytes.NewReader(payload)
			lines, err := filingaudit.Parse(t.Context(), "定级报告.docx", source, int64(len(payload)), nil)
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			if tt.cancelled {
				cancel()
			}
			budget := tt.budget
			items := readLocalTopologyText(ctx, lines, source, int64(len(payload)), &budget)
			if len(items) != 1 || items[0].Text != tt.text || !strings.Contains(items[0].Failure, tt.failure) ||
				(tt.failure == "" && items[0].Failure != "") ||
				items[0].Location != "第 2 段 · 内嵌图像 image1.png" {
				t.Fatalf("原图读取结果不符：%+v", items)
			}
			if (tt.cancelled && budget != tt.budget) || (!tt.cancelled && budget != 0) {
				t.Fatalf("额度变化不符：从 %d 变成 %d", tt.budget, budget)
			}
		})
	}
}

// filingVisionTestModel 通过合成原件摘要加载审批配置。
// 参数 t、payload、regions 为测试、原件字节和不含摘要的测试区域。
// 返回值 不发起远程调用的已配置模型实例。
func filingVisionTestModel(t *testing.T, payload []byte, regions []filingaudit.VisionRegion) *filingaudit.DeepSeek {
	t.Helper()
	for index := range regions {
		regions[index].SHA256 = fmt.Sprintf("%x", sha256.Sum256(payload))
	}
	data, err := json.Marshal(map[string]any{"vision_regions": regions})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "vision.json")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	model, err := filingaudit.LoadDeepSeek(path, "fixture-key")
	if err != nil {
		t.Fatal(err)
	}
	return model
}

// filingTestVisionRegion 生成带一个遮盖像素的合成审批范围。
// 参数 rule、media、page 分别表示审核项、Word 媒体名或 PDF 物理页。
// 返回值 等待根据测试原件绑定摘要的图像配置。
func filingTestVisionRegion(rule, media string, page int) filingaudit.VisionRegion {
	return filingaudit.VisionRegion{
		RuleID: rule, Question: "检查批准的图像", WordImage: media, PDFPage: page,
		ImageWidth: 24, ImageHeight: 24, Crop: filingaudit.VisionRect{X: 1, Y: 1, Width: 2, Height: 2},
		Redactions: []filingaudit.VisionRect{{Width: 1, Height: 1}},
	}
}

// visionTestExecutable 在隔离目录写入只用于测试的本机工具替身。
// 参数 t、root、name、script 为测试、目录、工具名称及 shell 主体。
// 返回值 无。
func visionTestExecutable(t *testing.T, root, name, script string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(root, name), []byte("#!/bin/sh\n"+script+"\n"), 0700); err != nil {
		t.Fatal(err)
	}
}

// filingWordFixture 为指定段落生成含两个合法媒体成员的合成 DOCX。
// 参数 t、body、invalidMedia 为测试上下文、正文片段和可选损坏的媒体文件。
// 返回值 可由正文和内嵌图读取入口处理的虚构 DOCX 字节。
func filingWordFixture(t *testing.T, body string, invalidMedia ...string) []byte {
	t.Helper()
	var payload bytes.Buffer
	archive := zip.NewWriter(&payload)
	parts := map[string]string{
		"word/document.xml": `<w:document
xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"
xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main"
xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships">
<w:body>` + body + `</w:body></w:document>`,
		"word/_rels/document.xml.rels": `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">
<Relationship Id="rId1" Target="media/image1.png" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/image"/>
<Relationship Id="rId2" Target="media/image2.png" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/image"/>
</Relationships>`,
	}
	for name, part := range parts {
		partFile, err := archive.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(partFile, part); err != nil {
			t.Fatal(err)
		}
	}
	picture := image.NewRGBA(image.Rect(0, 0, 24, 24))
	picture.Set(1, 1, color.White)
	picture.Set(2, 2, color.White)
	for _, name := range []string{"word/media/image1.png", "word/media/image2.png"} {
		entry, err := archive.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if len(invalidMedia) != 0 && invalidMedia[0] == name {
			if _, err := io.WriteString(entry, "not an image"); err != nil {
				t.Fatal(err)
			}
		} else if err := png.Encode(entry, picture); err != nil {
			t.Fatal(err)
		}
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	return payload.Bytes()
}

// filingPictureParagraph 生成含指定媒体关系的正文绘图段落。
// 参数 relation 为合成原件的媒体关系标识。
// 返回值 可嵌入测试正文的 Word XML。
func filingPictureParagraph(relation string) string {
	return `<w:p><w:r><w:drawing><a:blip r:embed="` + relation + `"/></w:drawing></w:r></w:p>`
}
