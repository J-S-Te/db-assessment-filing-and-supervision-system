package filingaudit

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync/atomic"
	"testing"
	"time"
)

// TestTargetVisionUsesExistingProviderAndIsolatesFailure 用途 验证签约图像请求及服务不支持视觉时的平滑降级。
// 参数 t 为回环服务及两个已授权图像的测试上下文。
// 返回值 无，同一凭据、图像协议、独立回执或降级不符时失败。
func TestTargetVisionUsesExistingProviderAndIsolatesFailure(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		count := requests.Add(1)
		if r.Header.Get("Authorization") != "Bearer fixture-key" {
			t.Error("没有复用已有密钥")
		}
		var wire struct {
			Model    string
			Messages []struct{ Content json.RawMessage }
		}
		if err := json.NewDecoder(r.Body).Decode(&wire); err != nil ||
			wire.Model != "fixture-vision" || !bytes.Contains(wire.Messages[1].Content, []byte(`"image_url":{"detail":"original","url":"data:image/png;base64,`)) {
			t.Errorf("不是标准同端点视觉请求: %s", wire.Model)
		}
		if count == 2 {
			http.Error(w, "unsupported", http.StatusBadRequest)
			return
		}
		photo := `{"name":"合成政务平台","level":"第三级","number":"ZJ12345678"}`
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{
			"message": map[string]string{"content": photo}, "finish_reason": "stop"}},
			"usage": map[string]int{"prompt_tokens": 60, "completion_tokens": 25}})
	}))
	defer server.Close()
	model := newDeepSeek(DeepSeekConfig{Model: "fixture", VisionModel: "fixture-vision", TimeoutSeconds: 2}, "fixture-key")
	model.endpoint = server.URL
	doc := Document{Kind: form, AttachmentID: "form", FileName: "备案表.docx"}
	image := Image{RuleID: "filing_certificate", CertificateTechnology: "cloud", Location: "第 5 段 · 内嵌图像 image1.png", MIME: "image/png", Data: []byte("fixture")}
	evidence := doc.evidenceAt("第 3 段", "合成政务平台；第三级；【平台备案编号已脱敏】")
	job := targetVisionJob{doc: doc, image: image, expected: [3]string{"合成政务平台", "3", "ZJ12345678"}, textEvidence: []Evidence{evidence}}
	ctx, cancel := context.WithTimeout(WithTargetImageAuthorization(t.Context()), 3*time.Second)
	defer cancel()
	receipt, err := model.runTargetVision(ctx, job, nil)
	if err != nil || receipt.Status != "checked" || len(receipt.Evidence) != 2 ||
		slices.ContainsFunc(receipt.Evidence, func(e Evidence) bool { return bytes.Contains([]byte(e.Quote), []byte("ZJ12345678")) }) {
		t.Fatalf("证明应本地比对并脱敏: %+v，%v", receipt, err)
	}
	unsupported, err := model.runTargetVision(ctx, job, nil)
	if err != nil || unsupported.Status != "" {
		t.Fatalf("不支持视觉时应由原流程保留待核: %+v，%v", unsupported, err)
	}
	if denied, _ := model.runTargetVision(t.Context(), job, nil); denied.Status != "" || requests.Load() != 2 {
		t.Fatal("无新授权不得发送完整图像")
	}
}

// TestTopologyTargetVisionChecksSameOriginal 用途 验证拓扑视觉回执要求四种维度和同一报告的真实引文。
// 参数 t 为合成拓扑和 R02 原文的测试上下文。
// 返回值 无。越界或不完整图像证据被判通过时测试失败。
func TestTopologyTargetVisionChecksSameOriginal(t *testing.T) {
	doc := Document{Kind: report, AttachmentID: "report", FileName: "报告.docx"}
	job := targetVisionJob{doc: doc, image: Image{Topology: true, RuleID: "assets",
		Location: "第 9 段 · 内嵌图像 image1.png"}}
	var items []topologyVisionItem
	for i, row := range []struct{ dim, text string }{
		{"zones", "系统分为业务区和安全管理区"},
		{"links", "业务区通过核心交换机接入管理区"},
		{"boundary", "业务区与管理区之间使用防火墙隔离"},
		{"deployment", "业务服务器部署于业务区"},
	} {
		id := row.dim
		job.sources = append(job.sources, preparedSource{Prompt: promptSource{ID: id, Text: row.text},
			Ref: doc.evidenceAt("第 "+string(rune('1'+i))+" 段", row.text)})
		items = append(items, topologyVisionItem{Dimension: row.dim, Status: "match", Observed: row.text,
			Citation: aiCitation{SourceID: id, Quote: row.text}})
	}
	all := verifyTopologyVision(job, items)
	if all.Status != "checked" || all.partial || all.Evidence[0].Kind != "image" {
		t.Fatalf("证据完备时应判通过: %+v", all)
	}
	if partial := verifyTopologyVision(job, items[:3]); partial.Status != "" {
		t.Fatal("缺少部署证据时不应判通过")
	}
	job.sources[0].Ref.AttachmentID = "other"
	if foreign := verifyTopologyVision(job, items); foreign.Status != "" {
		t.Fatal("不接受另一份报告的图文证据")
	}
}

// TestTargetCertificateNumberPreservesPunctuation 用途 验证编号中的实际分隔符参与核对。
// 参数 t 为全半角及不同编号的测试上下文。
// 返回值 无，不同编号被归一为同一值时测试失败。
func TestTargetCertificateNumberPreservesPunctuation(t *testing.T) {
	if normalizedCertificateNumber("ＺＪ１２３４－５６") != normalizedCertificateNumber("ZJ1234-56") ||
		normalizedCertificateNumber("ZJ1234-56") == normalizedCertificateNumber("ZJ123456") {
		t.Fatal("编号应归一排版宽度并保留真实分隔符")
	}
}

// TestTargetCertificateNearMatchRequiresHuman 用途 区分疑似单字漏读和有明确依据的编号冲突。
// 参数 t 为合成表四实填及图片转录。
// 返回值 无，单字漏读不得升级为明确缺陷或自动通过。
func TestTargetCertificateNearMatchRequiresHuman(t *testing.T) {
	doc := Document{Kind: form, AttachmentID: "form", FileName: "备案表.docx"}
	job := targetVisionJob{doc: doc, image: Image{RuleID: "filing_certificate", Location: "第 5 段"},
		expected:     [3]string{"政务服务区1（智慧）", "3", "ZJ12345678"},
		textEvidence: []Evidence{doc.evidenceAt("第 3 段", "政务服务区1（智慧）")}}
	observed := []byte(`{"name":"政务服区1（智慧）","level":"第三级","number":"ZJ12345678"}`)
	if got := verifyCertificateVision(job, observed); got.Status != "insufficient_evidence" || len(got.Evidence) != 2 {
		t.Fatalf("仅相差一字且其他两项一致时保留可定位待核: %+v", got)
	}
}

// TestTargetVisionRequiresIncludeImages 用途 验证未开启图片外发时不会因存在 TargetImages 而创建视觉任务。
// 参数 t 为配置和对象计划测试上下文。
// 返回值 无。
func TestTargetVisionRequiresIncludeImages(t *testing.T) {
	doc := Document{Kind: report, AttachmentID: "report", FileName: "报告.docx", TargetImages: []Image{{
		Topology: true, RuleID: "assets", Location: "第 9 段 · 内嵌图像 image1.png", MIME: "image/png", Data: []byte("fixture")}}}
	model := newDeepSeek(defaultDeepSeekConfig(), "fixture")
	model.productionSemantic = true
	model.config.VisionModel = "fixture-vision"
	model.config.IncludeImages = false
	object := semanticObject{documents: []Document{doc}}
	if jobs := model.planTargetVision(WithTargetImageAuthorization(t.Context()), object, nil); len(jobs) != 0 {
		t.Fatalf("include_images=false 时不得创建图像任务：%+v", jobs)
	}
	model.config.IncludeImages = true
	source := preparedSource{Prompt: promptSource{ID: "r02", Category: report, File: "报告.docx", Location: "第 1 段",
		Text: "网络拓扑图明确标注业务区与安全管理区。", Metadata: &sourceMetadata{DocType: report, SectionCode: "R02"}},
		Ref: doc.evidenceAt("第 1 段", "网络拓扑图明确标注业务区与安全管理区。")}
	if jobs := model.planTargetVision(WithTargetImageAuthorization(t.Context()), object, []preparedSource{source}); len(jobs) != 1 {
		t.Fatalf("include_images=true 且授权时应创建图像任务：%+v", jobs)
	}
}

// TestRecordTargetVisionGaps 用途 验证视觉请求未返回可用回执时保留 visual_unverified 原始位置。
// 参数 t 为覆盖账本单元测试上下文。
// 返回值 无。
func TestRecordTargetVisionGaps(t *testing.T) {
	coverage := &Coverage{Status: "complete"}
	doc := Document{Kind: report, AttachmentID: "report", FileName: "报告.docx"}
	job := targetVisionJob{doc: doc, image: Image{Topology: true, RuleID: "assets", Location: "第 9 段 · 内嵌图像 image1.png"}}
	(&DeepSeek{}).recordTargetVisionGaps(coverage, []targetVisionJob{job}, []targetVisionOutcome{{}})
	if len(coverage.Gaps) != 1 || coverage.Gaps[0].Kind != GapKindVisualUnverified ||
		coverage.Gaps[0].Location != job.image.Location || coverage.Gaps[0].SubcheckKey != "report_topology_scope" {
		t.Fatalf("视觉失败应保留原图待核：%+v", coverage.Gaps)
	}
}
