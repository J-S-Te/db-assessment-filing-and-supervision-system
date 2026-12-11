package filingaudit

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
	"unicode/utf8"
)

// TestDeepSeekStageRequestTuning 用途 验证阶段配置独立控制实际协议与最低输出预算。
// 参数 t 为 Go 测试环境。
// 返回值 无。
func TestDeepSeekStageRequestTuning(t *testing.T) {
	config, err := readDeepSeekConfig(strings.NewReader(`{"semantic_request":{"thinking":"disabled","max_tokens":4096},"quality_request":{"reasoning_effort":"medium","max_tokens":8192}}`))
	if err != nil {
		t.Fatal(err)
	}
	model := newDeepSeek(config.DeepSeekConfig, "local")
	wire, err := model.semanticJobWire(semanticJob{compact: true, bundle: bundleA}, Unit{})
	if err != nil {
		t.Fatal(err)
	}
	var req struct {
		Effort string `json:"reasoning_effort"`
		Tokens int    `json:"max_tokens"`
		Mode   struct {
			Type string `json:"type"`
		} `json:"thinking"`
	}
	if err := json.Unmarshal(wire, &req); err != nil || req.Effort != "none" ||
		req.Tokens != 4096 || req.Mode.Type != "disabled" {
		t.Fatalf("实际请求策略不符：%+v，%v", req, err)
	}
	if _, err := readDeepSeekConfig(strings.NewReader(`{"quality_request":{"max_tokens":2048}}`)); err == nil {
		t.Fatal("质量输出预算不得低于 4096")
	}
}

// TestQualityWindowsRespectCharacterLimit 用途 验证全篇保留且每窗按段落切分不超 3500 字符。
// 参数 t 为 Go 测试环境。
// 返回值 无。
func TestQualityWindowsRespectCharacterLimit(t *testing.T) {
	var lines []Line
	for i := range 7 {
		lines = append(lines, Line{Location: fmt.Sprintf("第 %d 段", i+1),
			Text: strings.Repeat("段", 1170) + fmt.Sprintf("结尾%d。", i)})
	}
	chunks := qualitySourceChunks([]Document{{Kind: report, FileName: "报告.docx", Lines: lines}}, 0)
	for _, chunk := range chunks {
		if utf8.RuneCountInString(chunk) > 3500 || !strings.HasSuffix(chunk, "。") {
			t.Fatalf("窗口过长或段落结尾被截断：%d 字符", utf8.RuneCountInString(chunk))
		}
	}
	for i := range lines {
		if strings.Count(strings.Join(chunks, "\n"), fmt.Sprintf("结尾%d。", i)) != 1 {
			t.Fatalf("正文片段 %d 缺失或重复", i)
		}
	}
}

// TestSemanticTruncationSplitsCheckpoints 用途 验证供应商截断后分半重发并保留原责任。
// 参数 t 为 Go 测试环境。
// 返回值 无。
func TestSemanticTruncationSplitsCheckpoints(t *testing.T) {
	var counts []int
	var lock sync.Mutex
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		var wire completionInput
		var in struct {
			Checkpoints []checkpointRegistration `json:"checkpoints"`
		}
		if err := json.NewDecoder(req.Body).Decode(&wire); err != nil ||
			json.Unmarshal([]byte(wire.Messages[1].Content.(string)), &in) != nil {
			http.Error(w, "bad wire", 400)
			return
		}
		count := len(in.Checkpoints)
		lock.Lock()
		counts = append(counts, count)
		lock.Unlock()
		if count > 1 {
			fmt.Fprint(w, `{"choices":[{"finish_reason":"length","message":{"content":""}}]}`)
			return
		}
		fmt.Fprint(w, visualCompletionFixture(`{"checks":{}}`))
	}))
	defer server.Close()
	d := newDeepSeek(defaultDeepSeekConfig(), "fake")
	d.endpoint = server.URL
	doc := auditFixture(report, "报告.docx", "R02 定级对象构成", "确实包含部署说明")
	checks := []checkpointRegistration{
		{RuleID: "assets", CheckpointID: "report_physical_environment", Mode: aiSemantic, Bundle: bundleB, ReportCheck: "R02-02"},
		{RuleID: "assets", CheckpointID: "report_network_structure", Mode: aiSemantic, Bundle: bundleB, ReportCheck: "R02-03"},
	}
	job := semanticJob{compact: true, owner: "object", bundle: bundleB, docs: []Document{doc},
		sources: d.semanticSources(doc, "object"), checks: checks}
	outcome := d.requestSemanticJob(t.Context(), job, Unit{}, nil)
	lock.Lock()
	defer lock.Unlock()
	if outcome.err != nil || len(outcome.receipts) != 2 || !reflect.DeepEqual(counts, []int{2, 1, 1}) {
		t.Fatalf("截断恢复应拆为两项：请求=%v，回执=%d，错误=%v", counts, len(outcome.receipts), outcome.err)
	}
}

// TestSemanticSharedPrefixPrecedesJobInstructions 用途 验证同对象跨包前缀逐字一致且只共享必要背景。
// 参数 t 为 Go 测试环境。
// 返回值 无。
func TestSemanticSharedPrefixPrecedesJobInstructions(t *testing.T) {
	model := newDeepSeek(defaultDeepSeekConfig(), "fake")
	common := preparedSource{Prompt: promptSource{ID: "shared", Text: "共同业务说明",
		Metadata: &sourceMetadata{ObjectID: "owner", DocType: report, SectionCode: "R04"}}}
	foreign := common
	foreign.Prompt.ID, foreign.Prompt.Text = "foreign", "另外一个对象的文字"
	foreign.Prompt.Metadata = &sourceMetadata{ObjectID: "other", DocType: report, SectionCode: "R04"}
	summary := &semanticObjectSummary{Name: "合成系统"}
	a := semanticJob{compact: true, owner: "owner", bundle: bundleA, summary: summary,
		sources: []preparedSource{common, foreign},
		checks:  []checkpointRegistration{{RuleID: "system_information", CheckpointID: "report_system_name", ReportCheck: "R02-01"}}}
	b := a
	b.bundle = bundleE
	b.checks = []checkpointRegistration{{RuleID: "carried_data", CheckpointID: "report_data_classification", ReportCheck: "R04-05"}}
	core := sharedSemanticCore([]semanticJob{a, b}, "owner")
	if !reflect.DeepEqual(core, []string{common.Prompt.Text}) {
		t.Fatalf("共享核心越界或顺序变化：%v", core)
	}
	a.sharedCore, b.sharedCore = core, core
	var prompts, prefixes []string
	for _, job := range []semanticJob{a, b} {
		raw, err := model.semanticJobWire(job, Unit{})
		var wire completionInput
		if err != nil || json.Unmarshal(raw, &wire) != nil || len(wire.Messages) != 2 {
			t.Fatalf("请求无法读取：%v", err)
		}
		user := wire.Messages[1].Content.(string)
		prefix, _, ok := strings.Cut(user, `"semanticBundle"`)
		sources, checks := strings.Index(user, `"sources"`), strings.Index(user, `"checkpoints"`)
		if !ok || !strings.Contains(prefix, common.Prompt.Text) || sources < 0 || checks < sources {
			t.Fatalf("请求没有按共享前缀、专属原件、检查点顺序排列：%s", user)
		}
		prompts = append(prompts, wire.Messages[0].Content.(string))
		prefixes = append(prefixes, prefix)
	}
	if prompts[0] != prompts[1] || prefixes[0] != prefixes[1] {
		t.Fatal("两个章节包的静态消息和对象前缀必须一致")
	}
}

// TestSemanticPlanCapsChecksWithoutDroppingFromBundle 用途 验证注册表的待审项超过上限时全部规划。
// 参数 t 为 Go 测试环境。
// 返回值 无。
func TestSemanticPlanCapsChecksWithoutDroppingFromBundle(t *testing.T) {
	config := defaultDeepSeekConfig()
	config.EnableMathPrefilter = false
	model := newDeepSeek(config, "fake")
	object := semanticObject{id: "a", documents: []Document{
		auditFixture(form, "备案表.docx", "备案表原文"),
		auditFixture(report, "定级报告.docx", "R01 责任主体", "责任主体说明"),
	}}
	unit := Unit{Name: "已绑定单位"}
	seen := make(map[string]bool)
	parts := 0
	for _, job := range model.planSemanticJobs(object, nil, unit) {
		if len(job.checks) > 15 {
			t.Fatalf("章节包 %s 超过 15 项：%d", job.bundle, len(job.checks))
		}
		if job.bundle != bundleA || len(job.checks) == 0 {
			continue
		}
		parts++
		for _, check := range job.checks {
			if seen[check.CheckpointID] {
				t.Fatalf("重复下发检查点 %s", check.CheckpointID)
			}
			seen[check.CheckpointID] = true
		}
	}
	if parts < 2 || len(seen) <= 15 {
		t.Fatalf("A 包应超过上限并拆为多个请求：%d 包，%d 项", parts, len(seen))
	}
}

// TestQualityTruncationRecoversWithSamePrefix 用途 核验质量复核按完整句子拆半并复用相同背景。
// 参数 t 为 Go 测试环境。
// 返回值 无。
func TestQualityTruncationRecoversWithSamePrefix(t *testing.T) {
	var messages []string
	var lock sync.Mutex
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		var wire completionInput
		if err := json.NewDecoder(req.Body).Decode(&wire); err != nil {
			http.Error(w, "bad wire", 400)
			return
		}
		user := wire.Messages[1].Content.(string)
		lock.Lock()
		messages = append(messages, user)
		lock.Unlock()
		if strings.Contains(user, "甲句。乙句。") {
			fmt.Fprint(w, `{"choices":[{"finish_reason":"length","message":{"content":""}}]}`)
			return
		}
		fmt.Fprint(w, visualCompletionFixture(`{"findings":[]}`))
	}))
	defer server.Close()
	d := newDeepSeek(defaultDeepSeekConfig(), "fake")
	d.endpoint = server.URL
	const prefix = "共享摘要"
	_, _, err := d.reviewQualityWindow(t.Context(), prefix, "[报告 | 第1段] 甲句。乙句。", nil, nil, true)
	lock.Lock()
	defer lock.Unlock()
	if err != nil || len(messages) != 3 {
		t.Fatalf("期望一个截断请求和两个恢复请求，实际=%v，错误=%v", messages, err)
	}
	halves := messages[1] + "\n" + messages[2]
	if !strings.Contains(halves, "[报告 | 第1段] 甲句。") ||
		!strings.Contains(halves, "[报告 | 第1段] 乙句。") ||
		!strings.HasPrefix(messages[1], prefix) || !strings.HasPrefix(messages[2], prefix) {
		t.Fatalf("半切应保持原件锚点和共享前缀：%v", messages)
	}
}

// TestQualitySpellingUsesTextCategory 用途 验证实际错字不会因模型把它归入系统描述而从文字质量漏计。
// 参数 t 为 Go 测试环境。
// 返回值 无。
func TestQualitySpellingUsesTextCategory(t *testing.T) {
	doc := auditFixture(report, "定级报告.docx", "系统部署数据库服物器。")
	raw := []byte(`{"findings":[{"category":"system_description","type":"spelling_error","severity":"advisory","message":"服物器应为服务器","wrong":"服物器","correct":"服务器","evidence":[{"fileName":"定级报告.docx","location":"正文段落","quote":"数据库服物器"}]}]}`)
	review, _, err := validateQualityResponse(raw, []Document{doc}, map[string]bool{"text": true, "system_description": true})
	if err != nil || len(review.Findings) != 1 || review.Findings[0].Category != "text" {
		t.Fatalf("错字应归为文字质量：%+v，%v", review, err)
	}
}
