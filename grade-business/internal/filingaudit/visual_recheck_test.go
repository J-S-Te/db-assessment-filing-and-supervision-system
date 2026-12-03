package filingaudit

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
)

// TestVisualRecheckSendsOnlyTheSelectedCrop 用途 验证单图补审跳过旧局部线索并只发送选中的批准裁切。
// 参数 t 为含两张合成裁切、回环模型及受限检查点的测试上下文。
// 返回值 无，若补审重发另一张图、丢失图文双证或重复提交完成阶段则失败。
func TestVisualRecheckSendsOnlyTheSelectedCrop(t *testing.T) {
	const visual = "核心交换机 2 台"
	const written = "正文记载核心交换机 3 台。"
	const issue = "核心交换机的图文数量不一致，图中为 2 台，正文为 3 台。"
	var images, assets atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request completionInput
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Error(err)
			w.WriteHeader(400)
			return
		}
		user, _ := json.Marshal(request.Messages[1].Content)
		response := `{"status":"observed","value":"` + visual + `"}`
		if strings.Contains(string(user), "image_url") {
			images.Add(1)
			if !strings.Contains(string(user), base64.StdEncoding.EncodeToString([]byte("target crop"))) ||
				strings.Contains(string(user), base64.StdEncoding.EncodeToString([]byte("unselected crop"))) {
				t.Errorf("仅可发送选中的实际裁切：%s", user)
			}
		} else {
			assets.Add(1)
			input, _ := request.Messages[1].Content.(string)
			var decoded summaryInput
			if json.Unmarshal([]byte(input), &decoded) != nil ||
				len(decoded.Rules) != 1 || decoded.Rules[0].ID != "assets" {
				t.Errorf("终审只应重核这一处资产图文：%+v", decoded.Rules)
			}
			ref := []aiCitation{{SourceID: "V1", Quote: visual}, {SourceID: "TS1", Quote: written}}
			raw, _ := json.Marshal(map[string][]aiItem{"items": {{
				RuleID: "assets", Status: "fail", Message: issue, Evidence: ref,
				Findings: []aiFinding{{Kind: "defect", Code: "R02", Field: topologyAssetCountField,
					Subject: "核心交换机", Text: issue, Evidence: ref}},
			}}})
			response = string(raw)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{
			"finish_reason": "stop", "message": map[string]string{"content": response},
		}}})
	}))
	defer server.Close()
	model := newDeepSeek(defaultDeepSeekConfig(), "合成测试凭据")
	model.endpoint = server.URL
	doc, target := recheckTestDocument(written)
	store := strictRecheckStore{memoryReviewCheckpoints{results: make(map[string]BatchResult)}}
	key, _, err := model.visualCheckpoint(t.Context(), store, doc, doc.Images[0], true)
	if err != nil {
		t.Fatal(err)
	}
	partial := imageObservationSource(doc, doc.Images[0], 0,
		visualObservation{Status: topologyPartial, Value: "旧的 OCR 标签"})
	if err := saveVisualObservation(t.Context(), store, key, partial, topologyFocusFinished); err != nil {
		t.Fatal(err)
	}

	result, err := model.RecheckVisualGap(t.Context(), []Document{doc}, Unit{}, target, "job", store)
	if err != nil || !result.Compared || result.Assets == nil ||
		result.Assets.Status != "fail" || result.Observation.Quote != visual {
		t.Fatalf("应保留目标图像并证实数量差异：%+v，%v", result, err)
	}
	found := result.Assets.findings
	if len(found) != 1 || len(found[0].Evidence) != 2 ||
		found[0].Evidence[0] != result.Observation || found[0].Evidence[1].Quote != written ||
		found[0].Evidence[1].Location != "第 8 段" {
		t.Fatalf("数量差异必须保留当前原图和正文实填数字：%+v", found)
	}
	again, err := model.RecheckVisualGap(t.Context(), []Document{doc}, Unit{}, target, "job", store)
	if err != nil || !again.Compared || images.Load() != 1 || assets.Load() != 1 {
		t.Fatalf("同一子批恢复时不应重发已保存阶段，视觉 %d，资产 %d：%+v，%v",
			images.Load(), assets.Load(), again, err)
	}
	other := target
	other.Location += " 不同裁切"
	if _, err := model.RecheckVisualGap(t.Context(), []Document{doc}, Unit{}, other, "job", store); !errors.Is(err, ErrVisualRecheckUnavailable) || images.Load() != 1 {
		t.Fatalf("找不到的范围必须在外送前拒绝：%v", err)
	}

	var coverage Coverage
	for _, image := range doc.Images {
		coverage.add(doc, image.Location, approvedImageCoverageReason, "assets", visualRegionID(image))
	}
	if coverage.Gaps[0].VisualRecheck != "topology" {
		t.Fatalf("批准的拓扑区域应有明确的补审标识：%+v", coverage.Gaps[0])
	}
	prior := []Result{{RuleID: "assets", Status: "fail", Message: "已有独立缺陷"}}
	issues, applied := ApplyVisualRecheck(prior, &coverage, AuditIssues(nil, &coverage), target, result)
	if !applied || len(coverage.Gaps) != 1 || coverage.Gaps[0].Location != doc.Images[1].Location ||
		len(prior[0].TopologyComparisons) != 1 || !strings.Contains(prior[0].Message, "已有独立缺陷") ||
		!slices.ContainsFunc(issues, func(item Issue) bool { return item.Status == "confirmed" && item.Message == issue }) {
		t.Fatalf("应关闭一处缺口并发布真实资产差异，继续保留其它结论：%+v %+v %+v", coverage, prior, issues)
	}
}

// TestVisualRecheckDoesNotResendUncertainAttempt 用途 验证外送后丢失响应时重新领取保持待核。
// 参数 t 为模拟未知外送状态的测试上下文。
// 返回值 无，若相同阶段再次获得发送机会则失败。
func TestVisualRecheckDoesNotResendUncertainAttempt(t *testing.T) {
	store := strictRecheckStore{memoryReviewCheckpoints{results: make(map[string]BatchResult)}}
	var reached int
	execute := func(ctx context.Context) (Result, error) {
		reached++
		before, ok := ctx.Value(modelBeforeSendKey).(func() error)
		if !ok {
			t.Fatal("没有外送前标记")
		}
		if err := before(); err != nil {
			return Result{}, err
		}
		return Result{}, modelTimeout
	}
	if _, err := runVisualRecheckStage(t.Context(), store, "scope", "image", execute); !errors.Is(err, modelTimeout) {
		t.Fatalf("应保存已外送标记和原超时结果：%v", err)
	}
	if _, err := runVisualRecheckStage(t.Context(), store, "scope", "image", execute); !errors.Is(err, errVisualRecheckSent) || reached != 1 {
		t.Fatalf("同一补审批次不能重发派发结果不明的图，发送 %d 次：%v", reached, err)
	}
}

type strictRecheckStore struct{ memoryReviewCheckpoints }

var persistedRecheckKey = regexp.MustCompile(`^[a-f0-9]{64}$`)

// Save 用途 执行与 PostgreSQL 检查约束相同的补审检查点键校验。
// 参数 ctx、key、result 为保存上下文、阶段指纹和结果。
// 返回值 非法键或测试存储错误。
func (store strictRecheckStore) Save(ctx context.Context, key string, result BatchResult) error {
	if !persistedRecheckKey.MatchString(key) {
		return fmt.Errorf("不符合数据库检查约束的键：%q", key)
	}
	return store.memoryReviewCheckpoints.Save(ctx, key, result)
}

// recheckTestDocument 用途 构造一个同报告有两处已批准拓扑裁切的测试输入。
// 参数 written 为原件中可核验的资产名称或数量原文。
// 返回值 合成报告与第一张图的选中范围。
func recheckTestDocument(written string) (Document, VisualRecheckTarget) {
	doc := Document{Kind: report, AttachmentID: "synthetic-report", FileName: "合成报告.docx", ScopeID: report,
		Lines: []Line{{Location: "第 7 段", Text: "网络拓扑描述"}, {Location: "第 8 段", Text: written}},
		Images: []Image{
			{Approved: true, RuleID: "assets", Topology: true, MIME: "image/png", Data: []byte("target crop"),
				Location: "第 11 段 · 内嵌图像 image1.png · assets 图像区域 (0,0 1620×1080)"},
			{Approved: true, RuleID: "assets", Topology: true, MIME: "image/png", Data: []byte("unselected crop"),
				Location: "第 13 段 · 内嵌图像 image2.png · assets 图像区域 (0,0 900×400)"},
		}}
	return doc, VisualRecheckTarget{AttachmentID: doc.AttachmentID, FileName: doc.FileName,
		ScopeID: doc.ScopeID, Location: doc.Images[0].Location}
}

// TestVisualRecheckAssetTimeoutDoesNotResend 用途 验证资产图文调用收到超时后保留待核。
// 参数 t 为模拟上游网关超时的本机模型测试上下文。
// 返回值 无。上游结果不明时，若同区域自动重发或恢复重发则失败。
func TestVisualRecheckAssetTimeoutDoesNotResend(t *testing.T) {
	var sent atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		sent.Add(1)
		w.WriteHeader(http.StatusGatewayTimeout)
	}))
	defer server.Close()
	model := newDeepSeek(defaultDeepSeekConfig(), "合成凭据")
	model.endpoint = server.URL
	doc, _ := recheckTestDocument("正文记载核心交换机 3 台。")
	image := doc.Images[0]
	imageRef := imageObservationSource(doc, image, 0,
		visualObservation{Status: topologyObserved, Value: "核心交换机 2 台"}).Ref
	store := strictRecheckStore{memoryReviewCheckpoints{results: make(map[string]BatchResult)}}

	result, err := model.recheckTopologyAssets(t.Context(), doc, image, imageRef, Unit{}, "timeout", store)
	if result != nil || !IsReviewTimeout(err) || sent.Load() != 1 {
		t.Fatalf("结果不明时不应发送第二次请求，实际 %d 次：%+v，%v", sent.Load(), result, err)
	}
	if _, err := model.recheckTopologyAssets(t.Context(), doc, image, imageRef, Unit{}, "timeout", store); !errors.Is(err, errVisualRecheckSent) || sent.Load() != 1 {
		t.Fatalf("同一阶段恢复后仍应保留已派发标记，实际 %d 次：%v", sent.Load(), err)
	}
}
