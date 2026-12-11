package filingaudit

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

// TestTargetTopologyPreservesStructuredMatches 用途 验证视觉服务只返回设备与分区时仍保存可核实的图文证据。
// 参数 t 为回环模型与合成 R02 材料的测试上下文。
// 返回值 无。
func TestTargetTopologyPreservesStructuredMatches(t *testing.T) {
	job := topologyReceiptFixture("业务应用区部署工单接口服务器。")
	var usage Usage
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []any{map[string]any{"finish_reason": "stop", "message": map[string]string{
				"content": `{"zones":["业务应用区"],"devices":[{"name":"工单接口服务器","count":0,"explicit_count":false,"category":"server"}]}`,
			}}},
		})
	}))
	defer provider.Close()
	model := newDeepSeek(DeepSeekConfig{Model: "fixture", TimeoutSeconds: 2}, "fixture-key")
	model.endpoint = provider.URL
	ctx := WithUsageObserver(WithTargetImageAuthorization(t.Context()), func(_ctx context.Context, item Usage) {
		usage = item
	})
	_, checks, outcomes, err := model.runSemanticJobs(ctx, nil, []targetVisionJob{job}, Unit{}, nil)
	if err != nil || !slices.ContainsFunc(checks, func(item AuditSubcheck) bool {
		return item.Key == topologyAssetIdentityField && item.Status == "checked" && len(item.Evidence) == 2
	}) {
		t.Fatalf("独立设备回执未能入账：%+v，%v", checks, err)
	}
	if usage.Validation != "evidence_needs_review" {
		t.Fatalf("有部分回执时调用不能标为全面核验：%q", usage.Validation)
	}
	coverage := &Coverage{}
	model.recordTargetVisionGaps(coverage, []targetVisionJob{job}, outcomes)
	mergeTargetVisionReceipts(nil, coverage, checks)
	if !settleTopologyImageCoverage(coverage, job.doc, job.image) || len(coverage.Gaps) != 1 ||
		strings.Contains(coverage.Gaps[0].Reason, "未返回可核验") ||
		!strings.Contains(coverage.Gaps[0].Reason, "设备连线") {
		t.Fatalf("应保留连线待核并收回无回执占位：%+v", coverage.Gaps)
	}
}

// TestTopologyWireRequestsCitableDimensions 用途 验证请求明确要求后端整图验收所需的字段。
// 参数 t 为回包契约测试上下文。
// 返回值 无。
func TestTopologyWireRequestsCitableDimensions(t *testing.T) {
	job := topologyReceiptFixture("业务应用区部署工单接口服务器。")
	model := newDeepSeek(defaultDeepSeekConfig(), "fixture")
	wire, err := model.targetVisionWire(job)
	if err != nil || !strings.Contains(string(wire), `\"items\"`) ||
		!strings.Contains(string(wire), `\"sourceId\"`) {
		t.Fatal("图文核验需要同一响应内的维度和原文引文")
	}
}

// TestStructuredTopologyRequiresExplicitConnection 用途 验证仅同时出现两个设备名时不认定正文记载了连线。
// 参数 t 为拓扑连接及报告正文的测试上下文。
// 返回值 无。
func TestStructuredTopologyRequiresExplicitConnection(t *testing.T) {
	const visual = `{"connections":["核心交换机->应用服务器"]}`
	for _, sample := range []struct {
		report string
		pass   bool
	}{
		{"机房设备包括核心交换机和应用服务器。", false},
		{"核心交换机不连接应用服务器。", false},
		{"核心交换机和应用服务器分别接入政务外网。", false},
		{"应用服务器与核心交换机相连。", true},
		{"核心交换机连接应用服务器。", true},
	} {
		job := topologyReceiptFixture(sample.report)
		outcome := verifyTargetVision(job, []byte(visual))
		got := slices.ContainsFunc(outcome.details, func(item AuditSubcheck) bool {
			return item.Key == topologyDimensionKey("links") && item.Status == "checked"
		})
		if got != sample.pass {
			t.Errorf("正文 %q 的连线核验通过=%t，应为 %t", sample.report, got, sample.pass)
		}
	}
}

// topologyReceiptFixture 用途 构造同一份报告及其可定位的拓扑图片和 R02 文字。
// 参数 prose 为本例 R02 段落。
// 返回值 带同一原件范围的最小视觉任务。
func topologyReceiptFixture(prose string) targetVisionJob {
	doc := Document{Kind: report, AttachmentID: "report", FileName: "报告.docx"}
	image := Image{RuleID: "assets", Topology: true, Location: "第 12 段 · 内嵌图像 image1.png",
		MIME: "image/png", Data: []byte("fixture")}
	source := preparedSource{
		Prompt: promptSource{ID: "r02-10", Text: prose, Metadata: &sourceMetadata{DocType: report, SectionCode: "R02"}},
		Ref:    doc.evidenceAt("第 10 段", prose),
	}
	return targetVisionJob{doc: doc, image: image, sources: []preparedSource{source}}
}

// TestStructuredTopologyRequiresBoundaryRole 用途 验证设备清单本身不能证明边界部署。
// 参数 t 为边界设备及报告原文的测试上下文。
// 返回值 无。
func TestStructuredTopologyRequiresBoundaryRole(t *testing.T) {
	const visual = `{"boundaries":["防火墙"]}`
	for _, sample := range []struct {
		report string
		pass   bool
	}{
		{"中心机房内设备包括防火墙。", false},
		{"业务区与办公区边界设置防火墙。", true},
	} {
		outcome := verifyTargetVision(topologyReceiptFixture(sample.report), []byte(visual))
		got := slices.ContainsFunc(outcome.details, func(item AuditSubcheck) bool {
			return item.Key == topologyDimensionKey("boundary") && item.Status == "checked"
		})
		if got != sample.pass {
			t.Errorf("正文 %q 的边界核验通过=%t，应为 %t", sample.report, got, sample.pass)
		}
	}
}

// TestTargetTopologyDoesNotCountNegatedDevice 用途 验证正文明确未部署时不因命中设备名而自动通过。
// 参数 t 为图像设备及报告中的否定陈述测试上下文。
// 返回值 无。
func TestTargetTopologyDoesNotCountNegatedDevice(t *testing.T) {
	job := topologyReceiptFixture("业务应用区未部署工单接口服务器。")
	reply := []byte(`{"devices":[{"name":"工单接口服务器"}]}`)
	outcome := verifyTargetVision(job, reply)
	if slices.ContainsFunc(outcome.details, func(item AuditSubcheck) bool {
		return item.Key == topologyAssetIdentityField && item.Status == "checked"
	}) {
		t.Fatal("否定陈述不支持图文设备名称一致")
	}
}
