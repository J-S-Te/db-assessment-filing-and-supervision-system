package filingaudit

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

// TestTopologyOCRRunsOnlyAfterPartialVision 验证读不清时才向 OCR 发送同一已批准局部。
// 参数 t 提供回环模型和 OCR 替身，使用合成数据。
// 返回值 无。
func TestTopologyOCRRunsOnlyAfterPartialVision(t *testing.T) {
	var order []string
	var orderLock sync.Mutex
	var complete atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		orderLock.Lock()
		order = append(order, r.URL.Path)
		orderLock.Unlock()
		if r.URL.Path == "/v1/tools/ocr" {
			file, _, err := r.FormFile("file")
			if err != nil || r.FormValue("purpose") != "text_recognition" {
				t.Error("OCR 未收到同一个已批准区域")
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			defer file.Close()
			pixels, _ := io.ReadAll(file)
			if string(pixels) != "approved-crop" {
				t.Error("OCR 只可使用已批准裁切区域")
			}
			fmt.Fprint(w, `{"object":"ocr.result","page_count":1,"pages":[{"index":0,"text":"平台标签A","finish_reason":"stop"}]}`)
			return
		}
		if complete.Load() {
			fmt.Fprint(w, `{"choices":[{"finish_reason":"stop","message":{"content":"{\"status\":\"observed\",\"value\":\"区域、节点和连线均可见\"}"}}]}`)
			return
		}
		fmt.Fprint(w, `{"choices":[{"finish_reason":"stop","message":{"content":"{\"status\":\"partial\",\"value\":\"两节点通过边界设备连接\"}"}}]}`)
	}))
	defer server.Close()
	model := newDeepSeek(defaultDeepSeekConfig(), "fixture-key")
	model.endpoint = server.URL + "/chat/completions"
	doc := Document{Kind: report, FileName: "报告.docx"}
	image := Image{Approved: true, RuleID: "assets", Question: "读网络拓扑图", Location: "第 11 段",
		MIME: "image/png", Data: []byte("approved-crop")}
	source, err := model.observeImage(t.Context(), doc, image, 0, nil)
	complete.Store(true)
	readable, readableErr := model.observeImage(t.Context(), doc, image, 0, nil)
	orderLock.Lock()
	defer orderLock.Unlock()
	if err != nil || source == nil || !strings.Contains(source.Ref.Quote, "两节点") ||
		!strings.Contains(source.Ref.Quote, "平台标签A") || source.VisualStatus != topologyPartial ||
		source.Ref.Kind != "image_location" ||
		readableErr != nil || readable == nil || readable.VisualStatus != topologyObserved ||
		readable.Ref.Kind != "image" ||
		strings.Join(order, ",") != "/chat/completions,/v1/tools/ocr,/chat/completions,/chat/completions" {
		t.Fatalf("图像理解和补 OCR 的次序或合并内容有误，调用 %v，依据 %+v，错误 %v", order, source, err)
	}
}

// TestPartialSealObservationLeavesCoverageGap 验证签章的局部观察保留核验缺口。
// 参数 t 为回环模型替身和合成图像的测试上下文。
// 返回值 无。
func TestPartialSealObservationLeavesCoverageGap(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `{"choices":[{"finish_reason":"stop","message":{"content":"{\"status\":\"partial\",\"value\":\"仅看到印章边缘\"}"}}]}`)
	}))
	defer server.Close()
	model := newDeepSeek(defaultDeepSeekConfig(), "fixture-key")
	model.endpoint = server.URL
	image := Image{Approved: true, RuleID: "seals", Question: "读签章",
		Location: "第 2 页", MIME: "image/png", Data: []byte("approved-crop")}
	doc := Document{Kind: form, AttachmentID: "synthetic", FileName: "备案表.pdf",
		Lines: []Line{{Location: "第 2 页", Text: "备案单位盖章"}}, Images: []Image{image}}
	observed, err := model.observeImage(t.Context(), doc, image, 0, nil)
	if err != nil || observed == nil {
		t.Fatalf("局部图像观察失败：%v", err)
	}
	checks := []Result{{RuleID: "seals", Status: "manual", Evidence: []Evidence{observed.Ref}}}
	if observed.Ref.Kind != "image_location" || hasVisualEvidence(doc, image.Location, image.RuleID, checks) {
		t.Fatalf("局部读到的印章边缘不能作为完整图像核验：%+v", observed)
	}
	coverage := &Coverage{Status: "complete"}
	review := MaterialReview{AttachmentID: doc.AttachmentID, FileName: doc.FileName, Status: "reviewed"}
	recordMaterialCoverage(coverage, doc, BatchResult{Materials: []MaterialReview{review}}, checks)
	if len(coverage.Gaps) == 0 || coverage.Gaps[0].Location != image.Location {
		t.Fatalf("缺少签章所在页的核验缺口：%+v", coverage)
	}
}

// TestImageLocationAloneCannotProveDefect 验证只有图像位置时明确缺陷应转人工。
// 参数 t 为原件引文和图像位置的合成对照测试上下文。
// 返回值 无。
func TestImageLocationAloneCannotProveDefect(t *testing.T) {
	index := map[string]preparedSource{
		"location": {Prompt: promptSource{Text: "仅看到印章边缘", RuleID: "seals"},
			Ref: Evidence{Kind: "image_location"}},
		"text": {Prompt: promptSource{Text: "报告声明用章无效", RuleID: "seals"}},
	}
	item := aiItem{RuleID: "seals", Status: "fail", Message: "报告用章无效",
		Evidence: []aiCitation{{SourceID: "location", Quote: "仅看到印章边缘"}}}
	if result := verifyBaseAIItem(item, index); result.Status != "manual" || len(result.Evidence) != 1 {
		t.Fatalf("定位应保留作人工核验，但不得单独证实问题：%+v", result)
	}
	item.Evidence = append(item.Evidence, aiCitation{SourceID: "text", Quote: "报告声明用章无效"})
	if result := verifyBaseAIItem(item, index); result.Status != "fail" {
		t.Fatalf("补齐独立原文后应保留明确缺陷：%+v", result)
	}
}

// TestScanCoverageNamesPhysicalPages 验证纯扫描材料按缺少文字层的物理页追踪覆盖。
// 参数 t 为合成两页扫描件的测试上下文。
// 返回值 无。
func TestScanCoverageNamesPhysicalPages(t *testing.T) {
	coverage := &Coverage{Status: "complete"}
	doc := Document{Kind: form, AttachmentID: "synthetic", FileName: "扫描备案表.pdf",
		Lines: []Line{{Location: "第 1 页"}, {Location: "第 2 页"}}}
	recordMaterialCoverage(coverage, doc, BatchResult{}, nil)
	if len(coverage.Gaps) != 2 || coverage.Gaps[0].Location != "第 1 页" ||
		coverage.Gaps[1].Location != "第 2 页" {
		t.Fatalf("应逐页记录扫描正文的覆盖缺口：%+v", coverage.Gaps)
	}
}

// TestTopologyLocatedWithoutExternalApproval 用途 验证报告图片可按编码的正文关系定位，送检仍须获批。
// 参数 t 为不含任何真实资料的内存 DOCX 和定位测试上下文。
// 返回值 无。
func TestTopologyLocatedWithoutExternalApproval(t *testing.T) {
	var content bytes.Buffer
	archive := zip.NewWriter(&content)
	parts := map[string]string{
		"word/document.xml": `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"
xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships">
<w:body><w:p><w:r><w:t>系统网络拓扑图如下</w:t></w:r></w:p><w:p><w:r><w:drawing><a:blip r:embed="rId1"/></w:drawing></w:r></w:p></w:body></w:document>`,
		"word/_rels/document.xml.rels": `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">
<Relationship Id="rId1" Target="media/image%201.png" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/image"/>
</Relationships>`,
		"word/media/image 1.png": "synthetic image bytes",
	}
	for name, text := range parts {
		entry, err := archive.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(entry, text); err != nil {
			t.Fatal(err)
		}
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	lines, err := Parse(t.Context(), "报告.docx", bytes.NewReader(content.Bytes()), int64(content.Len()), nil)
	if err != nil || len(lines) != 2 || len(lines[1].TopologyImages) != 1 || lines[1].TopologyImages[0] != "image 1.png" {
		t.Fatalf("没有按报告段落定位内嵌图：%+v，%v", lines, err)
	}
	doc := Document{Kind: report, FileName: "报告.docx", Lines: lines}
	file := reviewedDocument{doc: doc, checks: []Result{{RuleID: "assets", Status: "pass", Message: "已核对文字"}}}
	model := newDeepSeek(defaultDeepSeekConfig(), "fixture-key")
	model.endpoint = ""
	file.checks, err = model.followupDocument(t.Context(), file, nil, Unit{}, nil, func(stage string) error {
		t.Errorf("无批准区域时不应进入外部图片核验阶段 %s", stage)
		return nil
	})
	results := []Result{{RuleID: "assets", Status: "pass", Message: "已核对文字"}}
	preserveTopologyReviews(results, []reviewedDocument{file})
	check := results[0]
	if err != nil || check.Status != "manual" || check.TopologyStatus != topologyPending ||
		!strings.Contains(check.Message, "尚待核验图中资产名称和数量") || len(check.Evidence) != 1 ||
		check.Evidence[0].Location != "第 2 段 · 内嵌图像 image 1.png" {
		t.Fatalf("未取得图像核验结果时，应保留真实位置和资产名称、数量待核状态：%+v，%v", check, err)
	}
}

// TestDeepSeekVisualCropStaysWithinApprovedRegion 用途为验证审批绑定原件、图像裁切和会话传递的完整链路。
// 参数 t 提供本地模型替身和内存生成的虚构样张。
// 返回值 无。
func TestDeepSeekVisualCropStaysWithinApprovedRegion(t *testing.T) {
	data := []byte("synthetic-document")
	config := defaultDeepSeekConfig()
	config.VisionRegions = []VisionRegion{{
		SHA256: fmt.Sprintf("%x", sha256.Sum256(data)), RuleID: "assets", Question: "读取拓扑图节点标签",
		PDFPage: 3, ImageWidth: 4, ImageHeight: 4, Crop: VisionRect{1, 1, 2, 2},
		Redactions: []VisionRect{{0, 0, 1, 1}},
	}}
	model := newDeepSeek(config, "fixture-key")
	var reads int
	reader := func(_ context.Context, region VisionRegion) (Image, bool) {
		reads++
		if region.PDFPage != 3 {
			t.Errorf("读取了未批准页面 %d", region.PDFPage)
		}
		picture := image.NewRGBA(image.Rect(0, 0, 4, 4))
		picture.Set(0, 0, color.RGBA{R: 255, A: 255})
		picture.Set(1, 1, color.RGBA{R: 255, A: 255})
		picture.Set(2, 2, color.RGBA{G: 255, A: 255})
		var original bytes.Buffer
		if err := png.Encode(&original, picture); err != nil {
			t.Fatal(err)
		}
		return Image{Data: original.Bytes(), MIME: "image/png", Location: "第 3 页"}, true
	}
	wrong := []byte("other-document")
	if images := model.ApprovedVisualImages(t.Context(), bytes.NewReader(wrong), int64(len(wrong)), reader); len(images) != 0 || reads != 0 {
		t.Fatalf("摘要不匹配的原件不应触发图像读取：%d 次", reads)
	}
	images := model.ApprovedVisualImages(t.Context(), bytes.NewReader(data), int64(len(data)), reader)
	if len(images) != 1 || !images[0].Approved || reads != 1 {
		t.Fatalf("审批图像应生成一个裁切区域，实际 %d", len(images))
	}
	var vision, continuation atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
			return
		}
		switch {
		case bytes.Contains(raw, []byte("data:image/png;base64,")):
			vision.Add(1)
			assertVisualCropRequest(t, raw)
			fmt.Fprint(w, `{"choices":[{"finish_reason":"stop","message":{"content":"{\"status\":\"observed\",\"value\":\"拓扑图可见核心交换机\"}"}}]}`)
		case bytes.Contains(raw, []byte(`"visual_followup"`)) || bytes.Contains(raw, []byte(`\"visual_followup\"`)):
			continuation.Add(1)
			if !bytes.Contains(raw, []byte("拓扑图可见核心交换机")) {
				t.Error("视觉观察未回到原材料会话")
			}
			writeVisualCheckFixture(w, "V1", true)
		case bytes.Contains(raw, []byte("fileReviews")):
			if !bytes.Contains(raw, []byte("拓扑图可见核心交换机")) || !bytes.Contains(raw, []byte(`\"kind\":\"image\"`)) {
				t.Error("终审缺少可定位的视觉观察")
			}
			writeVisualCheckFixture(w, "S1", false)
		default:
			t.Errorf("无文字的文件不应额外发送单件文字请求")
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	defer server.Close()
	model.endpoint = server.URL
	doc := Document{AttachmentID: "approved-image", FileName: "合成报告.pdf", Kind: report, Images: images}
	result, err := model.AssessBatch(t.Context(), []Document{doc}, Unit{}, nil)
	if err != nil || vision.Load() != 1 || continuation.Load() != 1 {
		t.Fatalf("视觉请求 %d 次，续审 %d 次，错误 %v", vision.Load(), continuation.Load(), err)
	}
	for _, check := range result.Checks {
		if check.RuleID == "assets" && len(check.Evidence) == 1 && check.Evidence[0].Kind == "image" &&
			strings.Contains(check.Evidence[0].Location, "第 3 页") {
			return
		}
	}
	t.Fatal("终审未保留视觉证据的物理页")
}

// assertVisualCropRequest 用途为解码实际发送的视觉请求并检查敏感像素已遮盖。
// 参数 t、raw 为测试上下文和本地替身收到的请求。
// 返回值 无。
func assertVisualCropRequest(t *testing.T, raw []byte) {
	t.Helper()
	var request struct {
		Messages       []struct{ Content json.RawMessage }
		ResponseFormat map[string]string `json:"response_format"`
	}
	if err := json.Unmarshal(raw, &request); err != nil || len(request.Messages) != 2 {
		t.Errorf("视觉请求结构错误：%v", err)
		return
	}
	var parts []visualContent
	if err := json.Unmarshal(request.Messages[1].Content, &parts); err != nil || len(parts) != 2 ||
		parts[1].Type != "image_url" || request.ResponseFormat["type"] != "json_object" {
		t.Errorf("视觉请求没有使用标准图像及 JSON 格式：%v", err)
		return
	}
	wire, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(parts[1].ImageURL["url"], "data:image/png;base64,"))
	if err != nil {
		t.Error(err)
		return
	}
	picture, err := png.Decode(bytes.NewReader(wire))
	if err != nil {
		t.Error(err)
		return
	}
	if picture.Bounds().Dx() != 2 || picture.Bounds().Dy() != 2 ||
		color.RGBAModel.Convert(picture.At(0, 0)) != (color.RGBA{A: 255}) ||
		color.RGBAModel.Convert(picture.At(1, 1)) != (color.RGBA{G: 255, A: 255}) {
		t.Error("发送的 PNG 未按批准区域裁切或敏感像素未遮盖")
	}
}

// writeVisualCheckFixture 用途为输出带一个视觉出处的结构化审核结果。
// 参数 w、source、followup 为响应、实际出处编号及续审状态。
// 返回值 无。
func writeVisualCheckFixture(w http.ResponseWriter, source string, followup bool) {
	var items []aiItem
	for _, rule := range Rules() {
		item := aiItem{RuleID: rule.ID, Status: "manual", Message: "仍需复核"}
		if rule.ID == "assets" {
			item.Evidence = []aiCitation{{source, "拓扑图可见核心交换机"}}
		}
		items = append(items, item)
	}
	result := map[string]any{"items": items}
	if followup {
		result["comparisons"] = []aiItem{}
	}
	out, _ := json.Marshal(result)
	fmt.Fprintf(w, `{"choices":[{"finish_reason":"stop","message":{"content":%q}}]}`, out)
}
