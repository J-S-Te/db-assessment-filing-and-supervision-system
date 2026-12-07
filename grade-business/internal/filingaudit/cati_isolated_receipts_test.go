package filingaudit

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
)

// TestSemanticPartialBundleKeepsVerifiedItems 用途 验证手工待核与格式坏项不丢弃同包事实，续审只发送缺项。
// 参数 t 为回环模型和检查点存储的测试上下文。
// 返回值 无。
func TestSemanticPartialBundleKeepsVerifiedItems(t *testing.T) {
	const positive, manual, broken = "report_data_processing", "report_data_categories", "report_data_classification"
	doc := Document{AttachmentID: "r", FileName: "报告.docx", Kind: report, Lines: wordLines([]string{
		"R04 承载数据", "数据处理活动包含存储和使用。",
	})}
	model := newDeepSeek(defaultDeepSeekConfig(), "fixture").WithDefaultSemanticBundles()
	specs := []checkpointRegistration{
		{carriedDataRuleID, positive, aiSemantic, bundleE, onReport, "R04-07"},
		{carriedDataRuleID, manual, aiSemantic, bundleE, onReport, "R04-02"},
		{carriedDataRuleID, broken, aiExtract, bundleE, onReport, "R04-05"},
	}
	job := semanticJob{compact: true, owner: "a", bundle: bundleE, docs: []Document{doc}, checks: specs}
	job.sources = model.semanticSources(doc, job.owner)
	citation := map[string]string{"block_id": job.sources[1].Prompt.ID, "exact_quote": job.sources[1].Prompt.Text}
	var sent [][]string
	var sentMu sync.Mutex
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
		sentMu.Lock()
		sent = append(sent, ids)
		sentMu.Unlock()
		raw, _ := json.Marshal(map[string]any{
			"checks": map[string]any{positive: map[string]any{"status": "pass", "evidence": []any{citation}},
				manual: map[string]any{"status": "manual"}},
			"facts": map[string]any{broken: "错误字段类型"},
		})
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{
			map[string]any{"message": map[string]string{"content": string(raw)}, "finish_reason": "stop"},
		}})
	}))
	defer server.Close()
	model.endpoint = server.URL
	ctx := WithUsageObserver(t.Context(), func(_ context.Context, usage Usage) {
		if usage.Validation == "invalid" {
			t.Error("合法回包不能因同包待核项被标记为整包无效")
		}
	})
	store := memoryReviewCheckpoints{results: map[string]BatchResult{}}
	for range 2 {
		outcome := model.requestSemanticJob(ctx, job, Unit{}, store)
		if outcome.err != nil || len(outcome.receipts) != 3 || outcome.receipts[0].result.Status != "pass" ||
			outcome.receipts[1].result.Status != "manual" || !outcome.receipts[2].absent {
			t.Fatalf("合法项应保留，坏项单独待核：%v %+v", outcome.err, outcome.receipts)
		}
	}
	sentMu.Lock()
	defer sentMu.Unlock()
	if len(sent) != 2 || !slices.Equal(sent[0], []string{positive, manual, broken}) ||
		!slices.Equal(sent[1], []string{manual, broken}) {
		t.Fatalf("再次执行只应发送未结清项：%v", sent)
	}
}

// TestPreparedClassificationUsesSignedReportDate 用途 验证必要时用真实末尾落款和备案表日期双边核对。
// 参数 t 为合成 Word 锚点的测试上下文。
// 返回值 无。
func TestPreparedClassificationUsesSignedReportDate(t *testing.T) {
	left := goldenForm("26001", "甲业务系统", "第二级", [4]string{"1", "0", "0", "0"})
	left.Lines = append(left.Lines, Line{Location: "第 26 段", Text: "定级日期：2026年9月4日"})
	right := goldenReport("26001", "甲业务系统", "第二级", "", false)
	right.Lines = wordLines([]string{
		"定级对象名称：甲业务系统", "定级对象编号：26001", "R14 定级结论", "定级结论为第二级。", "合成单位（盖章）", "2026年9月4日",
	})
	coverage, _ := InitialPreparedAuditReview([]Document{left, right}, nil)
	for _, check := range coverage.Subchecks {
		if check.Key == "core_classification_date" && check.Status == "checked" && len(check.Evidence) == 2 &&
			strings.Contains(check.Message, "落款") {
			return
		}
	}
	t.Fatal("缺独立日期时应采用真实落款，并保留两份原件出处")
}

// TestReviewUnboundCreditChecksum 用途 验证未绑定名录时用实际编码校验区分通过和确定缺陷。
// 参数 t 为合成表一测试上下文。
// 返回值 无。
func TestReviewUnboundCreditChecksum(t *testing.T) {
	for _, test := range []struct{ code, status, message string }{
		{"91350100T0XYNTHA1X", "checked", "18位信用代码编码规则校验通过（未绑定名录库）"},
		{"91350100T0XYNTHA1Y", "issue_found", "校验位"},
	} {
		doc := identityWordFixture(t, [][]string{{"02", "统一社会信用代码", test.code}}, "合成系统")
		result := planIdentitySubchecks([]Document{doc}, Unit{DirectoryUnbound: true})
		if !slices.ContainsFunc(result, func(check AuditSubcheck) bool {
			return check.Key == unitCreditField && check.Status == test.status &&
				strings.Contains(check.Message, test.message) && len(check.Evidence) == 1
		}) {
			t.Errorf("编码规则应给出带原文的 %s 结论", test.status)
		}
	}
}

// TestSemanticCheckpointCrossSectionEvidence 用途 验证三个跨节检查点实际收取并接受必要来源。
// 参数 t 为合成报告和模型回包的测试上下文。
// 返回值 无。
func TestSemanticCheckpointCrossSectionEvidence(t *testing.T) {
	const scale = "业务信息约4万条，总量30GB，每月增长1GB。"
	const calls = "业务数据与其他系统不存在数据流转。"
	const storage = "系统部署在政务云平台，在该平台内部署了数据库服务器。"
	doc := Document{AttachmentID: "r", FileName: "报告.docx", Kind: report, Lines: wordLines([]string{
		"R02 定级对象构成", storage, "R03 承载业务", "负责业务受理。",
		"R04 承载数据", calls, "R06 业务信息", scale,
	})}
	d := newDeepSeek(defaultDeepSeekConfig(), "fixture").WithDefaultSemanticBundles()
	for _, sample := range []struct{ key, quote string }{
		{"report_business_scale", scale}, {"report_system_data_call", calls}, {"report_data_storage_location", storage},
	} {
		i := slices.IndexFunc(checkpointRegistry, func(spec checkpointRegistration) bool { return spec.CheckpointID == sample.key })
		spec := checkpointRegistry[i]
		job := semanticJob{owner: "a", compact: true, bundle: spec.Bundle, docs: []Document{doc}, checks: []checkpointRegistration{spec}}
		job.sources = compactSemanticSources(d.semanticSources(doc, job.owner), job)
		found := slices.IndexFunc(job.sources, func(src preparedSource) bool { return src.Prompt.Text == sample.quote })
		if found < 0 {
			t.Errorf("%s 未收到必要的跨节原文", sample.key)
			continue
		}
		cite := semanticQuote{BlockID: job.sources[found].Prompt.ID, ExactQuote: sample.quote}
		positive := true
		fact, _ := json.Marshal(semanticFact{Value: "政务云平台", RoleVerified: &positive, Quote: sample.quote, SourceID: cite.BlockID})
		receipt := semanticJobReceipts(job, semanticReply{
			Facts:  map[string][]json.RawMessage{sample.key: {fact}},
			Checks: map[string]semanticModelItem{sample.key: {aiItem: aiItem{Status: "pass"}, Evidence: []semanticQuote{cite}}},
		})[0]
		if receipt.result.Status != "pass" || len(receipt.result.Evidence) != 1 {
			t.Errorf("%s 的回执应接受对应跨节原文", sample.key)
		}
	}
}

// TestPreparedTopologyNormalizesLabelsLocally 用途 验证别名和大小写在本机匹配，单项不送模型。
// 参数 t 为合成报告和已定位 OCR 的测试上下文。
// 返回值 无。
func TestPreparedTopologyNormalizesLabelsLocally(t *testing.T) {
	model := newDeepSeek(defaultDeepSeekConfig(), "fixture").WithDefaultSemanticBundles()
	doc := Document{AttachmentID: "r", FileName: "报告.docx", Kind: report, Lines: wordLines([]string{
		"定级对象名称：甲业务系统", "R02 定级对象构成", "在安全管理区部署坐席设备、WEB服务器和数据库服务器。",
	}), LocalTopologyText: []TopologyText{{Location: "第 2 段 · 内嵌图像 image1.png",
		Text: "安全管理区\n座席设备\nWeb\n数据库服务器"}}}
	object := semanticSingleObject(doc)
	jobs := model.planSemanticJobs(object, model.semanticSources(doc, object.id), Unit{})
	for _, job := range jobs {
		if slices.ContainsFunc(job.checks, func(check checkpointRegistration) bool { return check.CheckpointID == topologyOCRCheck }) {
			t.Fatal("图文标签的本地对照不应占用模型待审项")
		}
	}
	coverage := &Coverage{}
	_, err := reconcileSemanticJobs(jobs, make([]semanticOutcome, len(jobs)), coverage, true)
	if err != nil || !slices.ContainsFunc(coverage.Subchecks, func(check AuditSubcheck) bool {
		return check.Key == topologyOCRCheck && check.Status == "checked" && len(check.Evidence) >= 2 &&
			strings.Contains(check.Message, "座席") && strings.Contains(check.Message, "Web")
	}) {
		t.Fatal("已核实的图文标签应提供原图位置和原文引文")
	}
}

// TestSemanticStorageSurvivesUnusableBundle 用途 验证整个模型回包不可读时只保留能够独立定位的存储地点。
// 参数 t 为模拟模型及合成原件测试上下文。
// 返回值 无。
func TestSemanticStorageSurvivesUnusableBundle(t *testing.T) {
	doc := Document{AttachmentID: "report", FileName: "合成报告.docx", Kind: report, Lines: wordLines([]string{
		"R02 定级对象构成", "本系统，部署在合成政务云平台。", "在服务器区，部署了WEB服务器、数据库服务器。",
		"R04 承载数据", "数据处理活动涉及存储和使用。",
	})}
	storage := checkpointRegistration{carriedDataRuleID, "report_data_storage_location", aiExtract, bundleE, onReport, "R04-03"}
	authority := checkpointRegistration{carriedDataRuleID, "report_data_responsibility", aiExtract, bundleE, onReport, "R04-04"}
	model := newDeepSeek(defaultDeepSeekConfig(), "fixture").WithDefaultSemanticBundles()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{
			map[string]any{"message": map[string]string{"content": `{"facts":`}, "finish_reason": "stop"},
		}})
	}))
	defer server.Close()
	model.endpoint = server.URL
	job := semanticJob{compact: true, owner: "object", bundle: bundleE, docs: []Document{doc},
		checks: []checkpointRegistration{storage, authority}}
	job.sources = compactSemanticSources(model.semanticSources(doc, job.owner), job)
	outcome := model.requestSemanticJob(t.Context(), job, Unit{}, nil)
	if len(outcome.receipts) != 2 || outcome.receipts[0].result.Status != "pass" ||
		len(outcome.receipts[0].result.Evidence) != 2 || !outcome.receipts[1].absent {
		t.Fatalf("只应保留同一报告明确相邻的部署地点与数据库原件：%+v", outcome.receipts)
	}

	// 仅看见部署地点，或另有明确的数据存储用途时，不能从 R02 猜测存储位置。
	for _, change := range []struct {
		paragraph int
		text      string
	}{
		{2, "在服务器区，计划部署数据库服务器。"},
		{4, "数据备份存储在独立机房。"},
	} {
		changed := doc
		changed.Lines = slices.Clone(doc.Lines)
		changed.Lines[change.paragraph].Text = change.text
		job.docs = []Document{changed}
		job.sources = compactSemanticSources(model.semanticSources(changed, job.owner), job)
		outcome = model.requestSemanticJob(t.Context(), job, Unit{}, nil)
		if len(outcome.receipts) > 0 && outcome.receipts[0].result.Status == "pass" {
			t.Fatal("不可用部署地点替代尚未证实或独立区分的数据存储地点")
		}
	}
}
