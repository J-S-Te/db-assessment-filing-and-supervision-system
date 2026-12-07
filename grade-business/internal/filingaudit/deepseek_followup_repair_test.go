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

// TestSingleRuleObjectEvidenceCorrection 用途 验证对象名称纠错只重送双方对应原文并保留独立缺陷。
// 参数 t 为合成 Word 原件和回环模型替身的测试上下文。
// 返回值 无。
func TestSingleRuleObjectEvidenceCorrection(t *testing.T) {
	scenarios := []struct {
		name               string
		localized          bool
		rejectUnsentSource bool
	}{
		{name: "可定位到双方实际名称", localized: true},
		{name: "首轮比较无法定位对象字段"},
		{name: "纠错回复引用了范围外来源", localized: true, rejectUnsentSource: true},
	}
	for _, scenario := range scenarios {
		t.Run(scenario.name, func(t *testing.T) {
			assertObjectEvidenceCorrection(t, scenario.localized, scenario.rejectUnsentSource)
		})
	}
}

// assertObjectEvidenceCorrection 用途 在实际分组请求和核验链路中检查纠错发包及合并。
// 参数 t 为子测试上下文，localized 表示首轮比较引用能否指向具体对象字段。
// 参数 rejectUnsentSource 表示纠错回包是否模拟引用了未发送的来源标识。
// 返回值 无。
func assertObjectEvidenceCorrection(t *testing.T, localized, rejectUnsentSource bool) {
	const otherNameText = "系统名称：合成报告其他名称"
	const defect = "报告正文与结论表的定级对象名称不一致"
	reportDoc, _, nameCell := reportConclusionNameFixture(t, "合成系统")
	reportDoc.Lines = append(reportDoc.Lines, Line{Location: "正文名称实填段", Text: otherNameText})
	formDoc := objectFieldsFixture(t)
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request completionInput
		var scope reviewFollowup
		if json.NewDecoder(r.Body).Decode(&request) != nil || len(request.Messages) < 2 {
			t.Error("未收到有效的分组比较会话")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		body, _ := request.Messages[len(request.Messages)-1].Content.(string)
		if json.Unmarshal([]byte(body), &scope) != nil || len(scope.Rules) != 1 ||
			scope.Rules[0].ID != SystemInformationRuleID {
			t.Error("本轮应只核对系统信息")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		var own, other, otherName aiCitation
		for _, source := range scope.Sources {
			switch {
			case source.Category == report && source.Location == nameCell.Location && source.Text == "合成系统":
				own = aiCitation{source.ID, "合成系统"}
			case source.Category == form && source.Text == "合成系统":
				other = aiCitation{source.ID, "合成系统"}
			case source.Category == report && strings.Contains(source.Text, otherNameText):
				otherName = aiCitation{source.ID, otherNameText}
			}
		}
		if own.SourceID == "" || other.SourceID == "" {
			t.Error("请求缺少表二01或报告R14实际名称格")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		items := []aiItem{{RuleID: SystemInformationRuleID, Status: "fail", Message: defect,
			Evidence: []aiCitation{otherName}, Findings: []aiFinding{
				{Kind: "defect", Field: "system_name", Text: defect, Evidence: []aiCitation{otherName}},
			}}}
		comparison := aiItem{RuleID: SystemInformationRuleID, Status: "match", Message: "核对双方对象名称",
			Evidence: []aiCitation{own, other}}
		if calls.Add(1) == 1 {
			if otherName.SourceID == "" || len(scope.Sources) <= 2 {
				t.Error("首轮应保有正文与结论表系统名称的独立依据")
			}
			comparison.Evidence = []aiCitation{own}
			if localized {
				comparison.Findings = []aiFinding{{Kind: "compare", Field: "report_conclusion_object_name",
					Text: "核对结论表与备案表实填对象名称", Evidence: comparison.Evidence}}
			} else {
				comparison.Evidence = []aiCitation{otherName}
			}
		} else if localized {
			if len(request.Messages) != 2 || len(scope.Sources) != 2 || otherName.SourceID != "" ||
				len(scope.FormFacts) != 0 || len(scope.FormReviews) != 0 {
				t.Errorf("定向纠错仍包含对象名称以外的材料，来源数 %d", len(scope.Sources))
			}
			items = []aiItem{}
			if rejectUnsentSource {
				comparison.Evidence[1].SourceID = "FS-未发送"
			}
		} else if otherName.SourceID == "" || len(scope.Sources) <= 2 {
			t.Error("首轮无法定位字段时应继续使用完整证据纠错")
		}
		result, err := json.Marshal(map[string]any{"items": items, "comparisons": []aiItem{comparison}})
		if err != nil {
			t.Error(err)
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		fmt.Fprintf(w, `{"choices":[{"finish_reason":"stop","message":{"content":%q}}]}`, result)
	}))
	t.Cleanup(server.Close)
	model := newDeepSeek(defaultDeepSeekConfig(), "fixture-key")
	model.endpoint = server.URL
	rules := []Rule{{ID: SystemInformationRuleID}}
	retained := make(map[string]Result)
	ctx := context.WithValue(t.Context(), followupFindingsKey{}, retained)
	var usage []Usage
	ctx = WithUsageObserver(ctx, func(_ context.Context, call Usage) { usage = append(usage, call) })
	got, err := model.requestFollowupGroup(ctx, reviewedDocument{doc: reportDoc},
		[]reviewedDocument{{doc: formDoc}}, Unit{}, nil, ComparingMaterials, nil, auditRuleGroups[0], rules)
	if len(usage) != 2 || usage[0].Trace.ScopeKey != usage[1].Trace.ScopeKey ||
		usage[0].Trace.InputDigest == usage[1].Trace.InputDigest || usage[1].Trace.Attempt != 2 ||
		usage[1].Trace.RetryReason != "evidence" || usage[1].Trace.MaxTokens != usage[0].Trace.MaxTokens {
		t.Fatalf("两次实发请求应关联同一范围，沿用证据纠错和原输出预算：%+v", usage)
	}
	if rejectUnsentSource {
		partial := retained[SystemInformationRuleID]
		if !errors.Is(err, modelIncomplete) || reusableRuleChecks(got, rules) || calls.Load() != 2 ||
			partial.Status != "fail" || !strings.Contains(partial.Message, defect) {
			t.Fatalf("越界引用应保持比较缺项并保留独立缺陷：调用 %d 次、结果 %+v、保留 %+v、错误 %v",
				calls.Load(), got, partial, err)
		}
		return
	}
	if err != nil || len(got) != 1 || calls.Load() != 2 {
		t.Fatalf("应在原有两次请求内完成规则核验，实际 %d 次、结果 %+v、错误 %v", calls.Load(), got, err)
	}
	if got[0].Status != "fail" || !strings.Contains(got[0].Message, defect) ||
		!slices.ContainsFunc(got[0].findings, func(finding reviewFinding) bool {
			return finding.Kind == "defect" && finding.Field == "system_name"
		}) {
		t.Fatalf("定向纠错丢失首轮已核验的独立的报告名称缺陷：%+v", got[0])
	}
	if localized && !slices.ContainsFunc(got[0].findings, func(finding reviewFinding) bool {
		return finding.Kind == "checked" && finding.Field == "report_conclusion_object_name" &&
			len(finding.Evidence) == 2 && finding.Evidence[0].Location == nameCell.Location &&
			finding.Evidence[1].AttachmentID == formDoc.AttachmentID
	}) {
		t.Fatalf("纠错结果应留下双方实填名称的原件定位：%+v", got[0])
	}
}

// TestObjectNameComparisonKeepsUnresolvedIdentity 用途 验证有真实名称但对象归属未证实时给出双边待核回执。
// 参数 t 为合成 Word 与回环模型服务的测试上下文。
// 返回值 无。
func TestObjectNameComparisonKeepsUnresolvedIdentity(t *testing.T) {
	for _, scenario := range []struct {
		variant   string
		completes bool
	}{
		{"名称配对无证据", true},
		{"两次返回失效的引用编号", true},
		{"报告缺乏单件证据", false},
		{"比较涉及其他名称字段", false},
	} {
		t.Run(scenario.variant, func(t *testing.T) {
			assertObjectNameComparisonKeepsUnresolvedIdentity(t, scenario.variant, scenario.completes)
		})
	}
}

// assertObjectNameComparisonKeepsUnresolvedIdentity 用途 通过实际续审链路核对回执及原件归属。
// 参数 t、variant、completes 为测试环境、模型回包场景及预期能否结清执行回执。
// 返回值 无。
func assertObjectNameComparisonKeepsUnresolvedIdentity(t *testing.T, variant string, completes bool) {
	t.Helper()
	const conclusionName = "合成档案系统专网"
	const independent = "报告正文与结论表的定级对象名称不一致"
	reportDoc, _, nameCell := reportConclusionNameFixture(t, conclusionName)
	reportDoc.Lines = append(reportDoc.Lines, Line{Location: "正文名称实填段", Text: "系统名称：合成报告正文名称"})
	formDoc := objectFieldsFixture(t)
	model, calls := unresolvedNameComparisonModel(t, nameCell.Location, conclusionName, independent, variant)
	rules := []Rule{{ID: SystemInformationRuleID}}
	checks, err := model.requestFollowupGroup(t.Context(), reviewedDocument{doc: reportDoc},
		[]reviewedDocument{{doc: formDoc}}, Unit{}, nil, ComparingMaterials, nil, auditRuleGroups[0], rules)
	if !completes {
		if !errors.Is(err, modelIncomplete) || reusableRuleChecks(checks, rules) {
			t.Fatalf("缺少独立依据或要求不同子项时不能结清，实际 %+v，错误 %v", checks, err)
		}
		return
	}
	if err != nil || !reusableRuleChecks(checks, rules) || calls.Load() != 2 {
		t.Fatalf("两次无效引文后应返回可复查的对象归属待核, 实际 %d 次，结果 %+v，错误 %v", calls.Load(), checks, err)
	}
	_, sources := summarySources([]reviewedDocument{{doc: formDoc}, {doc: reportDoc, checks: checks}})
	finalizeFilingResults(checks, sources)
	if checks[0].Status != "fail" || checks[0].CrossMaterial || !strings.Contains(checks[0].Message, independent) ||
		!slices.ContainsFunc(checks[0].findings, func(finding reviewFinding) bool {
			return finding.Kind == "pending" && finding.Field == reportConclusionNameField &&
				len(finding.Evidence) == 2 && finding.Evidence[0].Location == nameCell.Location &&
				finding.Evidence[1].AttachmentID == formDoc.AttachmentID
		}) {
		t.Fatalf("只保留有证据的独立报告缺陷及双边待核，实际 %+v", checks[0])
	}
}

// unresolvedNameComparisonModel 用途 模拟模型反复以单方结论表引文主张已证实名称冲突。
// 参数 t、location、name、independent、variant 为测试环境、原格、名称、单件缺陷和回包变体。
// 返回值 回环模型和实际请求计数。
func unresolvedNameComparisonModel(t *testing.T, location, name, independent, variant string) (*DeepSeek, *atomic.Int32) {
	t.Helper()
	calls := new(atomic.Int32)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request completionInput
		var scope reviewFollowup
		if json.NewDecoder(r.Body).Decode(&request) != nil || len(request.Messages) < 2 {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		body, _ := request.Messages[len(request.Messages)-1].Content.(string)
		if json.Unmarshal([]byte(body), &scope) != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		var own, bodyName aiCitation
		for _, source := range scope.Sources {
			if source.Category == report && source.Location == location && source.Text == name {
				own = aiCitation{source.ID, name}
			}
			if source.Category == report && strings.Contains(source.Text, "系统名称：合成报告正文名称") {
				bodyName = aiCitation{source.ID, "系统名称：合成报告正文名称"}
			}
		}
		if own.SourceID == "" || bodyName.SourceID == "" {
			t.Error("合成请求未发送报告真实依据")
		}
		calls.Add(1)
		items := []aiItem{{RuleID: SystemInformationRuleID, Status: "fail", Message: independent,
			Evidence: []aiCitation{bodyName}, Findings: []aiFinding{
				{Kind: "defect", Field: "system_name", Text: independent, Evidence: []aiCitation{bodyName}},
			}}}
		comparison := aiItem{RuleID: SystemInformationRuleID, Status: "conflict",
			Message: "R14 结论表和表二 01 的定级对象名称不一致", Evidence: []aiCitation{own},
			Findings: []aiFinding{{Kind: "cross_defect", Field: reportConclusionNameField,
				Text: "R14 结论表和表二 01 的定级对象名称不一致", Evidence: []aiCitation{own}}}}
		if variant == "两次返回失效的引用编号" {
			invalid := []aiCitation{{SourceID: "非原件编号", Quote: "无效模型引文"}}
			comparison.Evidence = invalid
			comparison.Findings[0].Evidence = invalid
		}
		if variant == "报告缺乏单件证据" {
			items[0] = aiItem{RuleID: SystemInformationRuleID, Status: "manual", Message: "报告内容待核实"}
		}
		if variant == "比较涉及其他名称字段" {
			comparison.Evidence = []aiCitation{bodyName}
			comparison.Findings = nil
			comparison.Message = "报告正文的系统名称与备案系统名称不同"
		}
		response, err := json.Marshal(map[string]any{"items": items, "comparisons": []aiItem{comparison}})
		if err != nil {
			t.Error(err)
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		fmt.Fprintf(w, `{"choices":[{"finish_reason":"stop","message":{"content":%q}}]}`, response)
	}))
	t.Cleanup(server.Close)
	model := newDeepSeek(defaultDeepSeekConfig(), "fixture-key")
	model.endpoint = server.URL
	return model, calls
}
