package filingaudit

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
)

// TestSemanticBundleAIsolatesDateRoles 用途 验证 A 包只把错用建设日期的投运项保留待核。
// 参数 t 为覆盖紧凑和旧协议及续审检查点的测试上下文。
// 返回值 无。任一协议丢失正确的定级或建设原文，或续审重复送审时失败。
func TestSemanticBundleAIsolatesDateRoles(t *testing.T) {
	const classification, commission = "report_classification_date", "report_commission_date"
	const construction = "report_construction_month"
	const constructionText, classificationText = "建设时间：2025年11月17日", "定级日期：2026年10月13日"
	doc := Document{Kind: report, AttachmentID: "report", FileName: "合成报告.docx",
		Lines: wordLines([]string{"R01 责任主体", constructionText, "R14 定级结论", classificationText})}
	for _, test := range []struct {
		name    string
		compact bool
	}{{"紧凑", true}, {"旧协议", false}} {
		t.Run(test.name, func(t *testing.T) {
			model := newDeepSeek(defaultDeepSeekConfig(), "fixture")
			job := semanticJob{compact: test.compact, bundle: bundleA, owner: "object-a", docs: []Document{doc},
				checks: []checkpointRegistration{
					{"classification_date", classification, aiExtract, bundleA, onReport, "R14"},
					{"responsible_entity", construction, aiExtract, bundleA, onReport, "R01-01"},
					{"classification_date", commission, aiExtract, bundleA, onReport, "R01"},
				}}
			job.sources = model.semanticSources(doc, job.owner)
			truth := true
			built := semanticFact{"2025年11月17日", &truth, constructionText, job.sources[1].Prompt.ID}
			rated := semanticFact{"2026年10月13日", &truth, classificationText, job.sources[3].Prompt.ID}
			factsKey := "facts"
			if !test.compact {
				factsKey = "Facts"
			}
			raw, err := json.Marshal(map[string]any{factsKey: map[string]any{
				classification: []any{built, rated},
				construction:   []any{built},
				commission:     []any{built},
				"unknown":      false,
			}, "checks": map[string]any{"unknown": "坏格式"}})
			if err != nil {
				t.Fatal(err)
			}
			sent := serveSemanticCheckpointReply(t, model, raw)
			store := memoryReviewCheckpoints{results: map[string]BatchResult{}}
			ctx := expectSemanticValidation(t, "valid", "evidence_needs_review")
			for range 2 {
				outcome := model.requestSemanticJob(ctx, job, Unit{}, store)
				if outcome.err != nil || len(outcome.receipts) != 3 {
					t.Fatalf("A 包未保留三项独立回执：%+v", outcome)
				}
				rated := outcome.receipts[0].result
				if rated.Status != "pass" || len(rated.Evidence) != 1 || rated.Evidence[0].Quote != classificationText {
					t.Fatalf("定级应只采用同角色的实填原文：%+v", rated)
				}
				built := outcome.receipts[1].result
				if built.Status != "pass" || len(built.Evidence) != 1 || built.Evidence[0].Quote != constructionText {
					t.Fatalf("建设检查应保留实际建设时间：%+v", built)
				}
				operating := outcome.receipts[2].result
				if operating.Status != "manual" || len(operating.Evidence) != 0 {
					t.Fatalf("建设日期不能当作实际投运回执：%+v", operating)
				}
			}
			if len(sent) != 2 {
				t.Fatalf("应收到两次请求，实际 %d 次", len(sent))
			}
			first, resumed := <-sent, <-sent
			if !slices.Equal(first, []string{classification, construction, commission}) ||
				!slices.Equal(resumed, []string{commission}) {
				t.Fatalf("续审应复用定级和建设回执，发送范围分别为 %v 和 %v", first, resumed)
			}
		})
	}
}

// TestSemanticBundleDIsolatesCausalEntries 用途 验证因果项证据无效时同包三种有效回执均可结清和复用。
// 参数 t 为本地模拟模型及生产回执核验的测试上下文。
// 返回值 无。坏项误通过或合法通过码、事实和显式检查未被保存时失败。
func TestSemanticBundleDIsolatesCausalEntries(t *testing.T) {
	const coded, extracted = "service_impact_subject", "business_subject"
	const checked, bad = "business_impact_reason", "service_impact_reason"
	doc := Document{Kind: report, AttachmentID: "report", FileName: "合成报告.docx", Lines: wordLines([]string{
		"R07 业务信息受到破坏时所侵害客体的确定",
		"所侵害的客体是社会秩序、公共利益。",
		"调查信息丢失导致无法核对真实调查结果。",
		"R08 业务信息受到破坏时的侵害程度",
		"上述业务后果表现为一般损害。",
		"R11 系统服务受到破坏时所侵害客体的确定",
		"服务中断将影响公民合法权益，导致无法提交调查结果。",
		"R12 系统服务受到破坏时的侵害程度",
		"上述服务后果表现为一般损害。",
	})}
	model := newDeepSeek(defaultDeepSeekConfig(), "fixture").WithDefaultSemanticBundles()
	job := semanticJob{compact: true, bundle: bundleD, owner: "object-d", docs: []Document{doc},
		checks: []checkpointRegistration{
			{"protection_level", coded, aiSemantic, bundleD, onReport, "R11-02"},
			{"protection_level", extracted, aiExtract, bundleD, onReport, "R07"},
			{"protection_level", checked, aiSemantic, bundleD, onReport, "R08-03"},
			{"protection_level", bad, aiSemantic, bundleD, onReport, "R12-02"},
		}}
	job.sources = model.semanticSources(doc, job.owner)
	var refs []aiCitation
	for _, src := range job.sources {
		refs = append(refs, aiCitation{SourceID: src.Prompt.ID, Quote: src.Prompt.Text})
	}
	truth := true
	fact := semanticFact{"社会秩序", &truth, refs[1].Quote, refs[1].SourceID}
	raw, err := json.Marshal(map[string]any{
		"passed_codes": []any{coded, 12, "unknown"},
		"facts":        map[string]any{extracted: []semanticFact{fact}, "unknown": 72},
		"checks": map[string]any{
			checked: map[string]any{"status": "pass", "causal": causalEvidenceSlots{
				Subject: refs[1], Degree: refs[4], Consequence: refs[2],
			}},
			bad: map[string]any{"status": "pass", "causal": causalEvidenceSlots{
				Subject: refs[6], Degree: refs[8], Consequence: refs[6],
			}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	sent := serveSemanticCheckpointReply(t, model, raw)
	store := memoryReviewCheckpoints{results: map[string]BatchResult{}}
	ctx := expectSemanticValidation(t, "valid")
	for range 2 {
		outcome := model.requestSemanticJob(ctx, job, Unit{}, store)
		if outcome.err != nil || len(outcome.receipts) != 4 {
			t.Fatalf("D 包应保留四条独立结果：%+v", outcome)
		}
		for i, n := range []int{1, 1, 3} {
			result := outcome.receipts[i].result
			if result.Status != "pass" || len(result.Evidence) != n {
				t.Errorf("%s 未按原文独立保留：%+v", job.checks[i].CheckpointID, result)
			}
		}
		if result := outcome.receipts[3].result; result.Status != "manual" || len(result.Evidence) != 0 {
			t.Fatalf("复用同一原文不能充当两个因果槽位：%+v", result)
		}
		var coverage Coverage
		if _, err := reconcileSemanticJobs([]semanticJob{job}, []semanticOutcome{outcome}, &coverage, true); err != nil {
			t.Fatal(err)
		}
		for _, key := range []string{coded, extracted, checked} {
			if !slices.ContainsFunc(coverage.Subchecks, func(check AuditSubcheck) bool {
				return check.Key == key && check.Status == "checked" && len(check.Evidence) > 0
			}) {
				t.Errorf("合法回执 %s 没有进入覆盖台账", key)
			}
		}
		if len(coverage.Gaps) != 1 || coverage.Gaps[0].SubcheckKey != bad {
			t.Errorf("覆盖台账应只登记坏因果项的缺口：%+v", coverage.Gaps)
		}
	}
	if len(sent) != 2 {
		t.Fatalf("应收到两次请求，实际 %d 次", len(sent))
	}
	first, resumed := <-sent, <-sent
	if !slices.Equal(first, []string{coded, extracted, checked, bad}) ||
		!slices.Equal(resumed, []string{bad}) {
		t.Fatalf("续审两次发送范围错误：%v 和 %v", first, resumed)
	}
}

// TestSemanticBundleInvalidRequiresUnreadableJSON 用途 验证合法 JSON 的字段缺失或类型错误仅产生待核项。
// 参数 t 为捕获单次模型回包与用量验收状态的测试上下文。
// 返回值 无。可解码回包进入模型格式错误，或真正截断被当成成功时失败。
func TestSemanticBundleInvalidRequiresUnreadableJSON(t *testing.T) {
	doc := Document{Kind: report, AttachmentID: "report", FileName: "合成报告.docx",
		Lines: wordLines([]string{"R01 责任主体", "建设时间：2025年11月17日"})}
	for _, test := range []struct {
		name, raw, validation string
	}{
		{"空对象", "{}", "valid"},
		{"字段类型不符", `{"facts":99,"checks":[],"passed_codes":{}}`, "valid"},
		{"外层类型不符", `["无回执"]`, "valid"},
		{"真正截断", `{"facts":`, "invalid"},
	} {
		t.Run(test.name, func(t *testing.T) {
			model := newDeepSeek(defaultDeepSeekConfig(), "fixture").WithDefaultSemanticBundles()
			job := semanticJob{compact: true, bundle: bundleA, owner: "object-a", docs: []Document{doc},
				checks: []checkpointRegistration{
					{"classification_date", "report_commission_date", aiExtract, bundleA, onReport, "R01"},
				}}
			job.sources = model.semanticSources(doc, job.owner)
			serveSemanticCheckpointReply(t, model, []byte(test.raw))
			outcome := model.requestSemanticJob(expectSemanticValidation(t, test.validation), job, Unit{}, nil)
			if len(outcome.receipts) != 1 || outcome.receipts[0].result.Status != "manual" {
				t.Fatalf("投运时间缺少证据应待核：%+v", outcome)
			}
			if test.validation == "invalid" && !errors.Is(outcome.err, modelInvalid) ||
				test.validation != "invalid" && outcome.err != nil {
				t.Fatalf("回包级错误归类错误：%v", outcome.err)
			}
		})
	}
}

// serveSemanticCheckpointReply 用途 提供固定的本机回包并记录实际收到的检查点。
// 参数 t、model、raw 为测试上下文、模型客户端和模拟回复内容。
// 返回值 按请求顺序写入实际检查点的通道。
func serveSemanticCheckpointReply(t *testing.T, model *DeepSeek, raw []byte) <-chan []string {
	t.Helper()
	sent := make(chan []string, 6)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req completionInput
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		body, _ := req.Messages[1].Content.(string)
		var payload struct{ Checkpoints []checkpointRegistration }
		if err := json.Unmarshal([]byte(body), &payload); err != nil {
			t.Error(err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		var ids []string
		for _, check := range payload.Checkpoints {
			ids = append(ids, check.CheckpointID)
		}
		sent <- ids
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{
			map[string]any{"message": map[string]string{"content": string(raw)}, "finish_reason": "stop"},
		}})
	}))
	t.Cleanup(server.Close)
	model.endpoint = server.URL
	return sent
}

// expectSemanticValidation 用途 检查模型调用的实际回包状态。
// 参数 t、allowed 为测试上下文及该业务场景允许的状态。
// 返回值 附带用量观察器的测试上下文。
func expectSemanticValidation(t *testing.T, allowed ...string) context.Context {
	t.Helper()
	return WithUsageObserver(t.Context(), func(_ context.Context, usage Usage) {
		if !slices.Contains(allowed, usage.Validation) {
			t.Errorf("模型回包状态为 %q，预期 %v", usage.Validation, allowed)
		}
	})
}
