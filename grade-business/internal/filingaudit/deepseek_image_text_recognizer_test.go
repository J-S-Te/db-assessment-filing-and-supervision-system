package filingaudit

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
)

// TestCustomImageTextRecognizerUsesApprovedOriginal 用途 验证可注入的图文识别实现接入现有视觉补读。
// 参数 t 为回环视觉模型和合成脱敏图像测试上下文。
// 返回值 无。
func TestCustomImageTextRecognizerUsesApprovedOriginal(t *testing.T) {
	var vision, ocr, providerCalls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/tools/ocr" {
			ocr.Add(1)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		vision.Add(1)
		fmt.Fprint(w, `{"choices":[{"finish_reason":"stop","message":{"content":"{\"status\":\"partial\",\"value\":\"可见核心区边框\"}"}}]}`)
	}))
	defer server.Close()
	base := newDeepSeek(defaultDeepSeekConfig(), "fixture-key")
	base.endpoint = server.URL + "/chat/completions"
	crop := []byte("synthetic-approved-original")
	doc, image := imageTextTestRegion(crop)
	d := withTestImageTextRecognizer(t, base, "mineru-fixture-v1", func(ctx context.Context, png []byte) (string, error) {
		providerCalls.Add(1)
		if _, ok := ctx.Deadline(); !ok || !bytes.Equal(crop, png) {
			t.Error("适配器应收到同一张有期限的批准原图")
		}
		png[0] = 'X'
		return "设备标签：交换机甲 联系电话13800001234", nil
	})
	var events []Usage
	ctx := WithUsageObserver(t.Context(), func(ctx context.Context, usage Usage) {
		if usage.Model == "mineru-fixture-v1" {
			tokens, reserved := ModelRequestReservation(ctx)
			if tokens != 0 || !reserved {
				t.Error("图像文字补读应结算为一次请求，保留 OCR 的计量口径")
			}
			events = append(events, usage)
		}
	})
	ctx = WithModelRequestGate(ctx, func(context.Context, int64) error { return nil })
	source, err := d.observeImage(ctx, doc, image, 0, nil)
	if err != nil || source == nil || providerCalls.Load() != 1 || vision.Load() != 2 || ocr.Load() != 0 {
		t.Fatalf("应复用现有视觉路线并仅调用注入实现补读，图像 %d，补读 %d，默认 OCR %d，错误 %v",
			vision.Load(), providerCalls.Load(), ocr.Load(), err)
	}
	if source.Ref.Kind != "image_location" || source.VisualStatus != topologyPartial ||
		!strings.Contains(source.Ref.Quote, "交换机甲") || !strings.Contains(source.Ref.Quote, "138****1234") ||
		strings.Contains(source.Ref.Quote, "13800001234") || crop[0] != 's' {
		t.Fatalf("补读文字须脱敏并只作为局部线索，原裁切内容保持一致：%+v", source.Ref)
	}
	if len(events) != 1 || events[0].Outcome != "success" || events[0].Trace == nil ||
		events[0].Trace.RuleGroup != "topology-ocr" || events[0].Trace.ImageCount != 1 {
		t.Fatalf("缺少可追踪的补读调用元数据：%+v", events)
	}
}

// TestCustomImageTextRecognizerRespectsApprovalAndBudget 用途 验证未获批准、租约失效和额度不足均不能调用适配器。
// 参数 t 为独立任务门禁和合成图像的测试上下文。
// 返回值 无。
func TestCustomImageTextRecognizerRespectsApprovalAndBudget(t *testing.T) {
	_, image := imageTextTestRegion([]byte("synthetic-approved-crop"))
	d := withTestImageTextRecognizer(t, newDeepSeek(defaultDeepSeekConfig(), "fixture-key"), "ocr-fixture-v1",
		func(context.Context, []byte) (string, error) {
			t.Error("未通过出站门禁时不应调用适配器")
			return "", nil
		})
	unapproved := image
	unapproved.Approved = false
	if text, err := d.readTopologyOCR(t.Context(), unapproved, nil); text != "" || err != nil {
		t.Fatalf("未批准图应跳过：%q，%v", text, err)
	}
	ctx := WithModelRequestGate(t.Context(), func(context.Context, int64) error { return ErrModelBatchBudget })
	if _, err := d.readTopologyOCR(ctx, image, nil); !errors.Is(err, ErrModelBatchBudget) {
		t.Fatalf("应保留真实预算错误：%v", err)
	}
	store := blockedImageTextCheckpoint{memoryReviewCheckpoints{results: make(map[string]BatchResult)}}
	if _, err := d.readTopologyOCR(t.Context(), image, store); !errors.Is(err, ErrReviewCheckpoint) {
		t.Fatalf("应保留真实租约检查错误：%v", err)
	}
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := d.readTopologyOCR(cancelled, image, store); !errors.Is(err, context.Canceled) {
		t.Fatalf("应保留真实任务取消：%v", err)
	}
	admitted, stop := context.WithCancel(t.Context())
	defer stop()
	admitted = WithModelRequestGate(admitted, func(context.Context, int64) error {
		stop()
		return nil
	})
	if _, err := d.readTopologyOCR(admitted, image, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("预留额度后取消也须在识别前停止：%v", err)
	}
}

type blockedImageTextCheckpoint struct{ memoryReviewCheckpoints }

// BeforeRequest 用途 模拟出站前检查点访问失败。
// 参数 ctx 为等待向识别端发送请求的任务上下文。
// 返回值 检查点失败或取消错误。
func (store blockedImageTextCheckpoint) BeforeRequest(ctx context.Context) error {
	return errors.Join(ctx.Err(), ErrReviewCheckpoint)
}

// TestCustomImageTextRecognizerSanitizesProviderFailure 用途 对外只返回固定错误并保留真实任务取消。
// 参数 t 为注入模拟供应商错误的测试上下文。
// 返回值 无。
func TestCustomImageTextRecognizerSanitizesProviderFailure(t *testing.T) {
	_, image := imageTextTestRegion([]byte("synthetic-approved-crop"))
	base := newDeepSeek(defaultDeepSeekConfig(), "fixture-key")
	custom := withTestImageTextRecognizer(t, base, "ocr-fixture-v1", func(context.Context, []byte) (string, error) {
		return "不可发布的失败结果", errors.New("fake-provider-sensitive-response")
	})
	if text, err := custom.readTopologyOCR(t.Context(), image, nil); text != "" || err != modelUnavailable {
		t.Fatalf("失败结果不得透传，实际 %q，%v", text, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	custom = withTestImageTextRecognizer(t, base, "ocr-fixture-v1", func(context.Context, []byte) (string, error) {
		cancel()
		return "已经取消的识别结果", nil
	})
	if text, err := custom.readTopologyOCR(ctx, image, nil); text != "" || !errors.Is(err, context.Canceled) {
		t.Fatalf("取消后的识别结果不得发布，实际 %q，%v", text, err)
	}
}

// TestCustomImageTextRecognizerSeparatesVisualCheckpoints 用途 验证切换识别实现时旧观察不会绕过新适配器。
// 参数 t 为默认实现、两个版本和隔离检查点的测试上下文。
// 返回值 无。
func TestCustomImageTextRecognizerSeparatesVisualCheckpoints(t *testing.T) {
	doc, image := imageTextTestRegion([]byte("synthetic-approved-crop"))
	store := memoryReviewCheckpoints{results: make(map[string]BatchResult)}
	recognize := func(context.Context, []byte) (string, error) { return "", nil }
	base := newDeepSeek(defaultDeepSeekConfig(), "fixture-key")
	first := withTestImageTextRecognizer(t, base, "ocr-fixture-v1", recognize)
	second := withTestImageTextRecognizer(t, first, "ocr-fixture-v2", recognize)
	defaultKey, _, err := base.visualCheckpoint(t.Context(), store, doc, image, true)
	if err != nil {
		t.Fatal(err)
	}
	old := imageObservationSource(doc, image, 0, visualObservation{Status: topologyPartial, Value: "旧识别标签"})
	if err := saveVisualObservation(t.Context(), store, defaultKey, old, topologyFocusFinished); err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{defaultKey: true}
	baseline, single, err := base.checkpointKeys([]Document{doc}, Unit{})
	if err != nil {
		t.Fatal(err)
	}
	for _, custom := range []*DeepSeek{first, second} {
		key, observation, err := custom.visualCheckpoint(t.Context(), store, doc, image, true)
		batch, docs, batchErr := custom.checkpointKeys([]Document{doc}, Unit{})
		if err != nil || batchErr != nil || observation != nil || seen[key] || batch == baseline ||
			!slices.Equal(docs, single) || custom.Profile() == base.Profile() {
			t.Fatalf("不同 OCR 接线应隔离图像观察及整批缓存，保留单件检查点：%v，%v", err, batchErr)
		}
		seen[key] = true
	}
}

// withTestImageTextRecognizer 用途 通过公开接线点创建使用测试 OCR 实现的模型副本。
// 参数 t、base、version、recognize 为测试上下文、模型、有效的实现版本和回调。
// 返回值 已配置的模型副本。
func withTestImageTextRecognizer(t *testing.T, base *DeepSeek, version string,
	recognize func(context.Context, []byte) (string, error),
) *DeepSeek {
	t.Helper()
	model, err := base.WithImageTextRecognizer(version, recognize)
	if err != nil {
		t.Fatal(err)
	}
	if model == base {
		t.Fatal("应返回独立配置的审核客户端")
	}
	return model
}

// imageTextTestRegion 用途 构造来自报告原件的合成已批准 PNG 区域。
// 参数 png 为本次识别可见的合成裁切字节。
// 返回值 原件与同一已批准图像区域。
func imageTextTestRegion(png []byte) (Document, Image) {
	image := Image{Approved: true, Topology: true, RuleID: "assets", MIME: "image/png", Data: png,
		Location: "第 3 段 · 内嵌图片区域", originalOCRImage: png, OCRImageDigest: usageDigest(png)}
	doc := Document{Kind: report, AttachmentID: "image-text-fixture", FileName: "合成报告.docx", Images: []Image{image}}
	return doc, image
}
