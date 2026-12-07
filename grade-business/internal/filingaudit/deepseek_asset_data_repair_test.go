package filingaudit

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
)

// TestAssetDataRepairsOnlyUnverifiedCrossMaterialField 用途 复现承载数据单项证据失效后整份上下文重发。
// 参数 t 为通过回环接口记录请求和检查双边引用的测试上下文。
// 返回值 无。
func TestAssetDataRepairsOnlyUnverifiedCrossMaterialField(t *testing.T) {
	formType := Line{Location: "第 3 段", Text: "数据类型：合成业务记录"}
	formFlow := Line{Location: "第 4 段", Text: "数据流转：本单位内部使用"}
	reportType := Line{Location: "第 3 段", Text: "数据类型：合成日志"}
	reportFlow := Line{Location: "第 4 段", Text: "数据流转：调用范围尚未明确"}
	docs := checkpointDocuments()
	docs[1].Lines[0].Text = docs[0].Lines[0].Text
	docs[0].Lines = append(docs[0].Lines, formType, formFlow)
	docs[1].Lines = append(docs[1].Lines, reportType, reportFlow)
	file := reviewedDocument{doc: docs[1]}
	forms := []reviewedDocument{{doc: docs[0], checks: []Result{{RuleID: "carried_data", Status: "pass",
		Message: "已读取备案数据摘录", Evidence: []Evidence{
			docs[0].evidenceAt(formType.Location, formType.Text), docs[0].evidenceAt(formFlow.Location, formFlow.Text),
		}}}}}
	rules := slices.DeleteFunc(Rules(), func(rule Rule) bool { return rule.ID != "carried_data" })
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempt := calls.Add(1)
		var request completionInput
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil || len(request.Messages) == 0 {
			t.Errorf("无法读取实际请求：%v", err)
			return
		}
		var input reviewFollowup
		body, _ := request.Messages[len(request.Messages)-1].Content.(string)
		if err := json.Unmarshal([]byte(body), &input); err != nil {
			t.Error(err)
			return
		}
		left := assetDataFixtureCitation(t, input.Sources, form, formType.Text)
		right := assetDataFixtureCitation(t, input.Sources, report, reportType.Text)
		comparison := aiItem{RuleID: "carried_data", Status: "conflict", Message: "备案表与报告的数据类型不同。",
			Evidence: []aiCitation{left, right}}
		var items []aiItem
		if attempt == 1 {
			flow := assetDataFixtureCitation(t, input.Sources, report, reportFlow.Text)
			items = []aiItem{{RuleID: "carried_data", Status: "fail", Message: "报告未明确数据调用范围。",
				Evidence: []aiCitation{flow}}}
			comparison.Evidence = []aiCitation{right}
		} else {
			if len(request.Messages) != 2 || len(input.Sources) != 2 || !strings.Contains(body, `"focusField":"data_category"`) ||
				strings.Contains(body, reportFlow.Text) || strings.Contains(body, formFlow.Text) {
				t.Errorf("纠错只应携带数据类型的双方原文，实际 %d 条消息、%d 个来源",
					len(request.Messages), len(input.Sources))
			}
			items = []aiItem{}
		}
		raw, _ := json.Marshal(map[string][]aiItem{"items": items, "comparisons": {comparison}})
		fmt.Fprintf(w, `{"choices":[{"finish_reason":"stop","message":{"content":%q}}]}`, raw)
	}))
	t.Cleanup(server.Close)
	d := newDeepSeek(defaultDeepSeekConfig(), "fixture-key")
	d.endpoint = server.URL
	var usage []Usage
	ctx := WithUsageObserver(t.Context(), func(_ context.Context, event Usage) { usage = append(usage, event) })
	checks, err := d.requestFollowupGroup(ctx, file, forms, Unit{}, nil, ComparingMaterials, nil,
		selectedAuditRuleGroups(rules)[0], rules)
	if err != nil || calls.Load() != 2 || len(checks) != 1 || checks[0].Status != "fail" ||
		!checks[0].CrossMaterial || !strings.Contains(checks[0].Message, "报告未明确数据调用范围") ||
		!slices.ContainsFunc(checks[0].Evidence, func(ref Evidence) bool { return ref.Quote == reportFlow.Text }) ||
		!slices.ContainsFunc(checks[0].Evidence, func(ref Evidence) bool { return ref.Quote == formType.Text }) ||
		!slices.ContainsFunc(checks[0].Evidence, func(ref Evidence) bool { return ref.Quote == reportType.Text }) {
		t.Fatalf("应合并已核单件问题和新的双边引文，实际 %+v，%v", checks, err)
	}
	if len(usage) != 2 || usage[0].ReasoningEffort != usage[1].ReasoningEffort || usage[1].Trace == nil {
		t.Fatalf("实际计量应记录定向字段并保持档位：%+v", usage)
	}
	trace, _ := json.Marshal(usage[1].Trace)
	if !strings.Contains(string(trace), `"focusField":"data_category"`) {
		t.Fatalf("未记录定向补审字段：%s", trace)
	}
}

// TestAssetDataOutputLimitDoesNotResendCombinedComparison 用途 验证双规则跨材料截断后直接拆组。
// 参数 t 为使用真实请求组装和合成截断响应的回环测试上下文。
// 返回值 无。
func TestAssetDataOutputLimitDoesNotResendCombinedComparison(t *testing.T) {
	var combined, separate atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request completionInput
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil || len(request.Messages) != 4 {
			t.Errorf("无法读取跨材料请求：%v", err)
			return
		}
		var input reviewFollowup
		text, _ := request.Messages[3].Content.(string)
		if err := json.Unmarshal([]byte(text), &input); err != nil {
			t.Error(err)
			return
		}
		if len(input.Rules) == 2 {
			combined.Add(1)
			fmt.Fprint(w, `{"choices":[{"finish_reason":"length","message":{"content":""}}]}`)
			return
		}
		separate.Add(1)
		writeScopedFixture(w, input.Rules, true)
	}))
	t.Cleanup(server.Close)
	config := defaultDeepSeekConfig()
	config.RetryMaxTokens = 32768
	d := newDeepSeek(config, "fixture-key")
	d.endpoint = server.URL
	file, forms, _ := parallelComparisonInputs()
	rules := slices.DeleteFunc(Rules(), func(rule Rule) bool { return rule.ID != "assets" && rule.ID != "carried_data" })
	checks, err := assessSplittableGroup(t.Context(), selectedAuditRuleGroups(rules)[0], rules, "合组输出截断", nil, true,
		func(ctx context.Context, group ruleGroup, rules []Rule) ([]Result, error) {
			return d.requestFollowupGroup(ctx, file, forms, Unit{}, nil, ComparingMaterials, nil, group, rules)
		})
	if err != nil || !reusableRuleChecks(checks, rules) || combined.Load() != 1 || separate.Load() != 2 {
		t.Fatalf("达到输出上限后应直接拆为两个单项，实发合组 %d 次、单项 %d 次，错误 %v",
			combined.Load(), separate.Load(), err)
	}
}

// TestAssetDataRepairKeepsSinglePassWhenComparisonUnresolved 用途 保留独立已核结论及待核跨材料比较。
// 参数 t 用于校验并列展示的文字和证据。
// 返回值 无。
func TestAssetDataRepairKeepsSinglePassWhenComparisonUnresolved(t *testing.T) {
	ref := Evidence{AttachmentID: "合成报告", Location: "第 3 段", Quote: "已明确数据存储在本地机房"}
	check := Result{RuleID: "carried_data", Status: "pass", Message: "报告写明数据存储位置", Evidence: []Evidence{ref}}
	comparison := Result{RuleID: "carried_data", Status: "manual", Message: "备案表未确认同范围存储位置"}
	result := mergeAssetDataRepair(check, comparison)
	if result.Status != "manual" || !strings.Contains(result.Message, check.Message) ||
		!strings.Contains(result.Message, comparison.Message) || !slices.Contains(result.Evidence, ref) {
		t.Fatalf("应保留报告已核结论和跨材料待核：%+v", result)
	}
}

// TestAssetDataRepairRejectsDifferentFieldOrStorageUse 用途 防止用另一个字段或存储用途结案。
// 参数 t 用于构造有双边原文的错误比较并验证仍待核。
// 返回值 无。
func TestAssetDataRepairRejectsDifferentFieldOrStorageUse(t *testing.T) {
	for _, test := range []struct{ field, message, formText, reportText, left, right string }{
		{"data_category", "两份的数据显示数据级别不同", "数据类型：业务。数据级别：一般。",
			"数据类型：业务。数据级别：重要。", "数据级别：一般", "数据级别：重要"},
		{"data_category", "两份的数据类型不同", "数据类型：业务。数据级别：一般。",
			"数据类型：业务。数据级别：重要。", "数据级别：一般", "数据级别：重要"},
		{"data_storage", "两份的存储位置不同", "主库位于甲机房", "备份存储于乙机房",
			"主库位于甲机房", "备份存储于乙机房"},
		{"data_storage", "两份的存储位置不同", "主库位于甲机房", "备份存储于乙机房",
			"甲机房", "乙机房"},
		{"data_storage", "两份的存储位置不同", "主库位于甲机房，备份存储于乙机房", "主库位于丙机房",
			"乙机房", "丙机房"},
	} {
		docs := checkpointDocuments()
		left, right := aiSource(1, docs[0], "第 3 段"), aiSource(2, docs[1], "第 3 段")
		left.Prompt.Text, right.Prompt.Text = test.formText, test.reportText
		item := aiItem{RuleID: "carried_data", Status: "conflict", Message: test.message,
			Evidence: []aiCitation{{left.Prompt.ID, test.left}, {right.Prompt.ID, test.right}}}
		raw, _ := json.Marshal(map[string][]aiItem{"items": {}, "comparisons": {item}})
		field, ok := matchAssetDataField("carried_data", test.field)
		if !ok {
			t.Fatalf("未登记字段 %s", test.field)
		}
		_, err := validateAssetDataRepair(raw, "carried_data", field, []preparedSource{left, right})
		if !errors.Is(err, modelIncomplete) {
			t.Fatalf("%s 应继续待核，实际 %v", test.message, err)
		}
	}
}

// assetDataFixtureCitation 用途 从实际送出的来源中找出回环模型可返回的引用。
// 参数 t、sources、category、text 为测试、取证表、材料角色和期待原文。
// 返回值 以实际来源编号绑定的引文。
func assetDataFixtureCitation(t *testing.T, sources []promptSource, category, text string) aiCitation {
	t.Helper()
	for _, source := range sources {
		if source.Category == category && source.Text == text {
			return aiCitation{source.ID, source.Text}
		}
	}
	t.Errorf("缺少合成材料中的必要引文：%s", text)
	return aiCitation{}
}

// TestFocusedFollowupDropsOutOfScopeMetadata 用途 验证定向补证不会携带目标字段之外的已核任务。
// 参数 t 为包含多个来源编号和本地比较记录的测试上下文。
// 返回值 无。
func TestFocusedFollowupDropsOutOfScopeMetadata(t *testing.T) {
	local := localAuditPromptCheck{RuleID: "carried_data", Field: "filing_data_caption",
		Status: "checked", SourceIDs: []string{"S7"}}
	docs := checkpointDocuments()
	left, right := aiSource(1, docs[0], "第 3 段"), aiSource(2, docs[1], "第 4 段")
	left.Prompt.Text, right.Prompt.Text = "数据类型：合成记录", "数据类型：合成日志"
	sources := []preparedSource{left, right}
	for _, tc := range []struct{ rule, field, prompt string }{
		{"carried_data", "data_category", assetDataComparisonRepairPrompt},
		{SystemInformationRuleID, "", objectNameRepairPrompt},
	} {
		t.Run(tc.rule, func(t *testing.T) {
			rules := slices.DeleteFunc(Rules(), func(rule Rule) bool { return rule.ID != tc.rule })
			scope, _ := json.Marshal(reviewFollowup{Stage: "cross_check", Rules: rules,
				LocalChecks: []localAuditPromptCheck{local}, ServerComparisons: []string{"responsible_person"}})
			wire, _ := json.Marshal(completionInput{Messages: []aiMessage{
				{"system", ""}, {"user", ""}, {"assistant", ""}, {"user", string(scope)},
			}})
			result := focusedEvidenceRepairWire(wire, sources, tc.prompt, tc.rule, tc.field)
			var request completionInput
			if json.Unmarshal(result, &request) != nil || len(request.Messages) != 2 {
				t.Fatal("定向请求应只携带系统指令和当前范围")
			}
			body, _ := request.Messages[1].Content.(string)
			if strings.Contains(body, "localChecks") || strings.Contains(body, "serverComparisons") ||
				strings.Contains(body, "S7") {
				t.Fatalf("定向请求仍携带与当前来源无关的已核元数据：%s", body)
			}
		})
	}
}

// TestAssetDataEvidenceRepairRequiresSameObject 用途 防止引用有效但原件对象明确不同的定向补证。
// 参数 t 为编号不同的两份材料和有效单件、缺失比较引文的测试上下文。
// 返回值 无。
func TestAssetDataEvidenceRepairRequiresSameObject(t *testing.T) {
	docs := checkpointDocuments()
	docs[0].Lines[1].Text, docs[1].Lines[1].Text = "定级对象编号：260001", "定级对象编号：260002"
	left, right := aiSource(1, docs[0], "第 3 段"), aiSource(2, docs[1], "第 3 段")
	left.Prompt.ID, left.Prompt.Text = "FS1", "数据类型：合成记录"
	right.Prompt.Text = "数据类型：合成日志"
	sources := []preparedSource{left, right}
	rules := slices.DeleteFunc(Rules(), func(rule Rule) bool { return rule.ID != "carried_data" })
	input, _ := json.Marshal(reviewFollowup{Stage: "cross_check", Rules: rules, Sources: sourcePrompts(sources)})
	wire, _ := json.Marshal(completionInput{Messages: []aiMessage{
		{"system", ""}, {"user", ""}, {"assistant", ""}, {"user", string(input)},
	}})
	citations := []aiCitation{{right.Prompt.ID, right.Prompt.Text}}
	raw, _ := json.Marshal(map[string][]aiItem{
		"items": {{RuleID: "carried_data", Status: "pass", Message: "已核对报告数据类型", Evidence: citations}},
		"comparisons": {{RuleID: "carried_data", Status: "conflict",
			Message: "备案表与报告的数据类型不同", Evidence: citations}},
	})
	var results []Result
	if repair := assetDataComparisonRepair(raw, wire, sources, docs[0], docs[1], rules, &results); repair != nil {
		t.Fatal("不同对象的原件不得进入仅补引文的比较请求")
	}
	conflict := aiItem{RuleID: "carried_data", Status: "conflict",
		Message:  "备案表与报告的数据类型不同",
		Evidence: []aiCitation{{left.Prompt.ID, left.Prompt.Text}, {right.Prompt.ID, right.Prompt.Text}}}
	got, err := checkedComparison(conflict, assetDataComparisonIndex(sources))
	if err != nil || got.Status != "manual" || got.CrossMaterial ||
		!strings.Contains(got.Message, "编号") {
		t.Fatalf("两条有效数据引文也不能覆盖定级对象编号冲突：%+v，%v", got, err)
	}
}
