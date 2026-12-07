package filingaudit

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

// TestOriginalImageTextOnlyUsesApprovedJPEG 用途 验证无需裁切配置即可把获批 JPEG 原字节交给注入的识别器。
// 参数 t 为合成 JPEG、摘要审批和本地视觉替身的测试上下文。
// 返回值 无。
func TestOriginalImageTextOnlyUsesApprovedJPEG(t *testing.T) {
	original := originalImageTextJPEG(t)
	material := []byte("synthetic-topology-document")
	base := originalImageTextModel(t, material, false)
	var visionCalls, recognizerCalls, reads atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		visionCalls.Add(1)
		w.WriteHeader(http.StatusBadRequest)
	}))
	defer server.Close()
	base.endpoint = server.URL
	read := func(context.Context, VisionRegion) (Image, bool) {
		reads.Add(1)
		return Image{Topology: true, MIME: "image/jpeg", Data: original, Location: "第 3 段 · 原始拓扑图"}, true
	}
	custom := withTestImageTextRecognizer(t, base, "original-fixture-v1", func(_ context.Context, data []byte) (string, error) {
		recognizerCalls.Add(1)
		if !bytes.Equal(data, original) {
			t.Error("OCR 接入须取得字节完全相同的原始 JPEG")
		}
		return "核心交换机", nil
	})
	if got := base.ApprovedVisualImages(t.Context(), bytes.NewReader(material), int64(len(material)), read); len(got) != 0 {
		t.Fatal("仅批准 OCR 原图时，默认视觉客户端不得接收或发送整图")
	}
	wrong := []byte("changed")
	if got := custom.ApprovedVisualImages(t.Context(), bytes.NewReader(wrong), int64(len(wrong)), read); len(got) != 0 || reads.Load() != 0 {
		t.Fatal("摘要不匹配不能进入原图读取")
	}
	images := custom.ApprovedVisualImages(t.Context(), bytes.NewReader(material), int64(len(material)), read)
	if len(images) != 1 || len(images[0].Data) != 0 || reads.Load() != 1 {
		t.Fatalf("原图 OCR 应取得单独的批准图，且不给通用视觉负载放入原图，区域 %d，读取 %d", len(images), reads.Load())
	}
	doc := Document{Kind: report, AttachmentID: "fixture", FileName: "合成定级报告.docx", Images: images}
	selected := pendingVisualImages(reviewedDocument{doc: doc})
	observed, state, err := custom.observeImages(t.Context(), doc, selected, nil, func(string) error { return nil })
	if err != nil || len(observed) != 1 || observed[0].Ref.Kind != "image_location" ||
		state != topologyPartial || visionCalls.Load() != 0 || recognizerCalls.Load() != 1 {
		t.Fatalf("仅有原图时应直接补读且保留视觉待核，状态 %q，视觉 %d 次，OCR %d 次，错误 %v",
			state, visionCalls.Load(), recognizerCalls.Load(), err)
	}
	wire, _ := json.Marshal(images[0])
	if bytes.Contains(wire, []byte(base64.StdEncoding.EncodeToString(original))) {
		t.Fatal("原图字节不得进入图像结构的 JSON")
	}
}

// TestOriginalImageTextDoesNotReplaceVisionCrop 用途 验证同时配置两种用途时视觉端仍接收裁切版。
// 参数 t 为不同原图和视觉裁切的合成测试上下文。
// 返回值 无。
func TestOriginalImageTextDoesNotReplaceVisionCrop(t *testing.T) {
	original := originalImageTextJPEG(t)
	material := []byte("synthetic-topology-document")
	base := originalImageTextModel(t, material, true)
	custom := withTestImageTextRecognizer(t, base, "original-fixture-v1", func(_ context.Context, data []byte) (string, error) {
		if !bytes.Equal(data, original) {
			t.Error("OCR 接入须保留完整 JPEG")
		}
		return "设备标签甲", nil
	})
	images := custom.ApprovedVisualImages(t.Context(), bytes.NewReader(material), int64(len(material)), func(context.Context, VisionRegion) (Image, bool) {
		return Image{Topology: true, MIME: "image/jpeg", Location: "第 3 段", Data: original}, true
	})
	if len(images) != 1 || len(images[0].Data) == 0 || bytes.Equal(images[0].Data, original) {
		t.Fatal("应独立保留供默认视觉流程使用的裁切 PNG")
	}
	wire, err := custom.visualObservationWire(images[0], visualPrompt)
	if err != nil || !bytes.Contains(wire, []byte(base64.StdEncoding.EncodeToString(images[0].Data))) ||
		bytes.Contains(wire, []byte(base64.StdEncoding.EncodeToString(original))) {
		t.Fatalf("视觉请求应只包含已有的裁切 PNG，错误 %v", err)
	}
	if text, err := custom.readTopologyOCR(t.Context(), images[0], nil); err != nil || text != "设备标签甲" {
		t.Fatalf("应能从同一原件的未处理图像补读文字：%q，%v", text, err)
	}
}

// TestCropOnlyApprovalDoesNotSendOriginalToAdapter 用途 防止既有裁切审批意外外送整张原图。
// 参数 t 为裁切审批、自定义适配器和默认 OCR 回环替身的测试上下文。
// 返回值 无。
func TestCropOnlyApprovalDoesNotSendOriginalToAdapter(t *testing.T) {
	original := originalImageTextJPEG(t)
	material := []byte("synthetic-topology-document")
	config := defaultDeepSeekConfig()
	config.VisionRegions = []VisionRegion{{
		SHA256: fmt.Sprintf("%x", sha256.Sum256(material)), RuleID: "assets", Question: "核对拓扑设备名称",
		WordImage: "topology.jpeg", ImageWidth: 4, ImageHeight: 4,
		Crop: VisionRect{X: 1, Y: 1, Width: 2, Height: 2},
	}}
	base := newDeepSeek(config, "fixture-key")
	custom := withTestImageTextRecognizer(t, base, "original-fixture-v1", func(context.Context, []byte) (string, error) {
		t.Error("既有裁切审批不能调用整图 OCR 适配器")
		return "", nil
	})
	images := custom.ApprovedVisualImages(t.Context(), bytes.NewReader(material), int64(len(material)), func(context.Context, VisionRegion) (Image, bool) {
		return Image{Topology: true, MIME: "image/jpeg", Location: "第 3 段", Data: original}, true
	})
	if len(images) != 1 || len(images[0].originalOCRImage) != 0 || images[0].OCRImageDigest != "" {
		t.Fatal("仅批准裁切的图片应保持原有视觉用途")
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		file, _, err := r.FormFile("file")
		if r.URL.Path != "/v1/tools/ocr" || err != nil {
			t.Errorf("应继续调用默认裁切 OCR：%s，%v", r.URL.Path, err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		defer file.Close()
		crop, err := io.ReadAll(file)
		if err != nil || !bytes.Equal(crop, images[0].Data) {
			t.Errorf("默认 OCR 应收到原已批准裁切图：%v", err)
		}
		fmt.Fprint(w, `{"page_count":1,"pages":[{"index":0,"text":"默认识别标签","finish_reason":"stop"}]}`)
	}))
	defer server.Close()
	custom.endpoint = server.URL
	if text, err := custom.readTopologyOCR(t.Context(), images[0], nil); err != nil || text != "默认识别标签" {
		t.Fatalf("应复用默认 OCR：%q，%v", text, err)
	}
}

// originalImageTextModel 用途 模拟部署配置从同一原件批准图文用途。
// 参数 t、material、withCrop 为测试上下文、合成原件和是否同时配置既有视觉裁切。
// 返回值 使用严格配置加载的预审客户端。
func originalImageTextModel(t *testing.T, material []byte, withCrop bool) *DeepSeek {
	t.Helper()
	crop := ""
	if withCrop {
		crop = `, "image_width": 4, "image_height": 4,
			"crop": {"x": 1, "y": 1, "width": 2, "height": 2},
			"redactions": [{"x": 0, "y": 0, "width": 1, "height": 1}]`
	}
	config, err := readDeepSeekConfig(strings.NewReader(fmt.Sprintf(
		`{"vision_regions":[{"sha256":"%x","rule_id":"assets",
		"question":"核对拓扑图设备标签","word_image":"topology.jpeg","ocr_original_image":true%s}]}`,
		sha256.Sum256(material), crop,
	)))
	if err != nil {
		t.Fatalf("应识别单张批准原图的识别配置：%v", err)
	}
	return newDeepSeek(config.DeepSeekConfig, "fixture-key")
}

// originalImageTextJPEG 用途 构造带不同颜色像素的原始 JPEG，便于验证原字节保留。
// 参数 t 为内存图片编码的测试上下文。
// 返回值 不经过裁切、遮盖的合成 JPEG。
func originalImageTextJPEG(t *testing.T) []byte {
	t.Helper()
	pixels := image.NewRGBA(image.Rect(0, 0, 4, 4))
	pixels.Set(0, 0, color.RGBA{R: 255, A: 255})
	pixels.Set(2, 2, color.RGBA{G: 255, A: 255})
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, pixels, nil); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}
