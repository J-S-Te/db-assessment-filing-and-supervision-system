package filingaudit

import (
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
)

// TestDocumentWindowReviewsOnlyUncoveredRules 验证补审跳过已审业务原文并保留未读长段。
// 参数 t 提供模型替身和两份不同业务范围的合成报告。
// 返回值 无。
func TestDocumentWindowReviewsOnlyUncoveredRules(t *testing.T) {
	for _, test := range []struct {
		name         string
		businessTail bool
		genericTail  bool
	}{
		{name: "已审业务原文不再发送同一规则"},
		{name: "原文长段前缀已审但新尾段仍补审", businessTail: true},
		{name: "未知段落存在数据关键词仍保留业务复核", genericTail: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			doc := Document{AttachmentID: "window-report", FileName: "定级报告.docx", Kind: report}
			business := "承载业务：电子档案管理"
			if test.businessTail {
				business += strings.Repeat("前", 1000) + "补充业务功能尾段"
			}
			doc.Lines = append(doc.Lines, Line{Location: "业务处", Text: business})
			for i := range 16 {
				doc.Lines = append(doc.Lines, Line{Location: fmt.Sprintf("矩阵处%d", i),
					Text: "矩阵" + strings.Repeat("损害程度", 105), Matrix: &matrixCell{Table: 1, X: i + 1}})
			}
			if test.genericTail {
				doc.Lines = append(doc.Lines, Line{Location: "未知段落", Text: "档案提交后，数据经人工审批生成正式回执。"})
			}
			var windows [][]Rule
			var sawTail bool
			var turn sync.Mutex
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var request struct {
					Reasoning string `json:"reasoning_effort"`
					Messages  []struct{ Content json.RawMessage }
				}
				if err := json.NewDecoder(r.Body).Decode(&request); err != nil || len(request.Messages) != 2 {
					t.Errorf("无法读取模型载荷：%v", err)
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				payload := readWindowCoverageFixture(t, request.Messages[1].Content)
				if payload.Window != nil {
					if request.Reasoning != "high" {
						t.Errorf("分段缩小规则范围后仍应保持原档位，实际 %q", request.Reasoning)
					}
					turn.Lock()
					windows = append(windows, payload.Rules)
					sawTail = sawTail || slices.ContainsFunc(payload.Sources, func(source promptSource) bool {
						return strings.Contains(source.Text, "补充业务功能尾段")
					})
					turn.Unlock()
				}
				writeWindowCoverageFixture(w, payload)
			}))
			defer server.Close()
			config := defaultDeepSeekConfig()
			config.DocumentReasoningEffort = "max"
			model := newDeepSeek(config, "fixture-key")
			model.endpoint = server.URL
			if _, err := model.AssessBatch(t.Context(), []Document{doc}, Unit{}, nil); err != nil {
				t.Fatal(err)
			}
			turn.Lock()
			defer turn.Unlock()
			var matrix, businessRequested bool
			for _, rules := range windows {
				matrix = matrix || slices.ContainsFunc(rules, func(rule Rule) bool { return rule.ID == "protection_level" })
				businessRequested = businessRequested || slices.ContainsFunc(rules, func(rule Rule) bool {
					return rule.ID == "business_description"
				})
			}
			if !matrix || businessRequested != (test.businessTail || test.genericTail) || sawTail != test.businessTail {
				t.Errorf("分段规则范围不符：矩阵=%t 业务=%t 业务尾段=%t", matrix, businessRequested, sawTail)
			}
		})
	}
}

// TestDocumentWindowCoverageCheckpointJSON 验证单件检查点只存摘要，并兼容旧记录。
// 参数 t 为原文覆盖、序列化及旧检查点的测试上下文。
// 返回值 无。
func TestDocumentWindowCoverageCheckpointJSON(t *testing.T) {
	const rawText = "承载业务：审批归档专用合成原文"
	doc := Document{AttachmentID: "window-checkpoint", FileName: "合成报告.docx", Kind: report,
		Lines: []Line{{Location: "业务原文位置", Text: rawText}}}
	sources, _ := prepareAISources(doc)
	rules := slices.DeleteFunc(Rules(), func(rule Rule) bool { return rule.ID != "business_description" })
	coverage := make(documentWindowCoverage)
	coverage.record(sources, []Result{{RuleID: "business_description", Status: "pass", Evidence: []Evidence{
		doc.evidenceAt("业务原文位置", "审批归档"),
	}}})
	data, err := json.Marshal(BatchResult{WindowCoverage: coverage})
	if err != nil || strings.Contains(string(data), rawText) || strings.Contains(string(data), "合成报告.docx") {
		t.Fatalf("检查点应只保存摘要和规则：%s，%v", data, err)
	}
	var stored BatchResult
	if err := json.Unmarshal(data, &stored); err != nil || len(stored.WindowCoverage) == 0 {
		t.Fatalf("未恢复分段覆盖检查点：%s，%v", data, err)
	}
	for key, ids := range stored.WindowCoverage {
		if digest, err := hex.DecodeString(key); err != nil || len(digest) != 32 || !slices.Equal(ids, []string{"business_description"}) {
			t.Fatalf("预期存储 SHA-256 摘要及规则编号：%q，%v", key, ids)
		}
	}
	if pending := uncoveredWindowRules(stored.WindowCoverage, sources, rules); len(pending) != 0 {
		t.Fatalf("读回检查点后不应补审同一原文：%v", pending)
	}
	if err := json.Unmarshal([]byte(`{"Checks":[]}`), &stored); err != nil {
		t.Fatal(err)
	}
	if pending := uncoveredWindowRules(stored.WindowCoverage, sources, rules); len(pending) != 1 {
		t.Fatalf("旧检查点无位置记录，应保守补审：%v", pending)
	}
}

// TestBusinessWindowKeepsCrossSectionRules 验证新增业务段能补审资产互联及承载数据。
// 参数 t 为跨章节规则覆盖测试上下文。
// 返回值 无。
func TestBusinessWindowKeepsCrossSectionRules(t *testing.T) {
	const fragment = "新业务段"
	source := preparedSource{
		Prompt: promptSource{BusinessSection: "承载业务", Text: fragment},
		Ref:    Evidence{AttachmentID: "report", Location: "新业务段位置"},
	}
	coverage := documentWindowCoverage{
		"前序片段": {"assets", "carried_data"},
	}
	remaining := uncoveredWindowRules(coverage, []preparedSource{source}, Rules())
	for _, id := range []string{"business_description", "assets", "carried_data"} {
		if !slices.ContainsFunc(remaining, func(rule Rule) bool { return rule.ID == id }) {
			t.Errorf("未读业务段应继续核对规则 %s", id)
		}
	}
}

// TestBusinessWindowRetainsExplicitRuleClues 用途 验证业务段中新出现的跨规则线索仍会补审。
// 参数 t 为前序覆盖、当前业务片段和待审规则的测试上下文。
// 返回值 无。
func TestBusinessWindowRetainsExplicitRuleClues(t *testing.T) {
	rules := Rules()
	var previouslyChecked []string
	for _, rule := range rules {
		previouslyChecked = append(previouslyChecked, rule.ID)
	}
	coverage := documentWindowCoverage{"前序已审片段": previouslyChecked}
	for _, test := range []struct {
		name, text string
		extra      []string
	}{
		{name: "普通业务描述", text: "用于档案管理和附件查询"},
		{name: "保护等级", text: "本系统安全保护等级为第二级", extra: []string{"protection_level"}},
		{name: "责任人员", text: "网络安全责任人由信息科人员担任", extra: []string{"responsible_person"}},
		{name: "责任主体", text: "系统运行维护主体为示例技术公司", extra: []string{"responsible_entity"}},
		{name: "用章及签字", text: "报告已盖章并附专家签字", extra: []string{"seals", "responsible_person"}},
		{name: "备案证明", text: "云平台未提供备案证明", extra: []string{"filing_certificate"}},
		{name: "定级日期", text: "定级日期为 2026 年 11 月 30 日", extra: []string{"classification_date"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			source := preparedSource{
				Prompt: promptSource{BusinessSection: "承载业务", Text: test.text},
				Ref:    Evidence{AttachmentID: "report", Location: "新业务段位置"},
			}
			remaining := uncoveredWindowRules(coverage, []preparedSource{source}, rules)
			want := append([]string{"business_description", "assets", "carried_data"}, test.extra...)
			var got []string
			for _, rule := range remaining {
				got = append(got, rule.ID)
			}
			slices.Sort(got)
			slices.Sort(want)
			if !slices.Equal(got, want) {
				t.Errorf("新业务段应仅补审 %v，实际补审 %v", want, got)
			}
		})
	}
}

type windowCoverageFixture struct {
	Rules   []Rule
	Sources []promptSource
	Window  *reviewWindow
}

// readWindowCoverageFixture 解包替身实际收到的分组、分段或终审载荷。
// 参数 t、raw 为测试上下文及原始请求消息。
// 返回值 真实请求中的规则、出处与窗口范围。
func readWindowCoverageFixture(t *testing.T, raw json.RawMessage) windowCoverageFixture {
	t.Helper()
	var text string
	if json.Unmarshal(raw, &text) != nil {
		var parts []aiContent
		if err := json.Unmarshal(raw, &parts); err != nil || len(parts) != 1 {
			t.Errorf("无法读取分段输入：%v", err)
			return windowCoverageFixture{}
		}
		text = parts[0].Text
	}
	var payload windowCoverageFixture
	if err := json.Unmarshal([]byte(text), &payload); err != nil {
		t.Errorf("分段输入无效：%v", err)
	}
	return payload
}

// writeWindowCoverageFixture 以原件证据确认独立业务检查，并返回其余规则的待核结论。
// 参数 w、payload 为模型响应及本轮真实输入。
// 返回值 无。
func writeWindowCoverageFixture(w http.ResponseWriter, payload windowCoverageFixture) {
	items := make([]aiItem, 0, len(payload.Rules))
	for _, rule := range payload.Rules {
		item := aiItem{RuleID: rule.ID, Status: "manual", Message: "查阅其他字段"}
		if rule.ID == "business_description" {
			for _, source := range payload.Sources {
				if strings.Contains(source.Text, "电子档案管理") {
					item.Status = "pass"
					item.Evidence = []aiCitation{{SourceID: source.ID, Quote: "电子档案管理"}}
					break
				}
			}
		}
		items = append(items, item)
	}
	body, _ := json.Marshal(map[string]any{"items": items})
	_, _ = fmt.Fprintf(w, `{"choices":[{"finish_reason":"stop","message":{"content":%q}}]}`, body)
}
