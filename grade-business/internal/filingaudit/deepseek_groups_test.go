package filingaudit

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

type groupFixtureRequest struct {
	Stage     string         `json:"stage"`
	RuleGroup string         `json:"ruleGroup"`
	Rules     []Rule         `json:"rules"`
	Sources   []promptSource `json:"sources"`
}

// TestLongReportResumesOnlyMissingRules 用途为验证长报告分组、证据隔离和缺项续跑的完整接口。
// 参数 t 为合成报告、备案表和本地模型测试环境。
// 返回值 无。
func TestLongReportResumesOnlyMissingRules(t *testing.T) {
	var firstGroup, missingCalls, formCalls, fullReport, failSummary atomic.Int32
	var outage atomic.Bool
	outage.Store(true)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			// 模拟故障响应发出后，尚在传输的同件请求会随该组一起取消。
			if outage.Load() && missingCalls.Load() > 0 && r.Context().Err() != nil &&
				errors.Is(err, io.ErrUnexpectedEOF) {
				return
			}
			t.Error(err)
			return
		}
		request, isGroup := readGroupFixture(t, raw)
		if isGroup {
			if len(request.Sources) == 0 || len(request.Rules) >= len(Rules()) {
				t.Error("分组请求应有实际来源及明确规则子集")
			}
			if request.RuleGroup == "business" {
				for _, source := range request.Sources {
					if strings.Contains(source.Text, "无关摆渡描述") || source.Matrix != nil {
						t.Errorf("业务组混入不相关原文：%+v", source)
					}
				}
			}
			rules := request.Rules
			if request.RuleGroup == "identity" && request.Stage == "" {
				if len(rules) > 1 && firstGroup.Add(1) == 1 {
					rules = rules[:len(rules)-1]
				} else if len(rules) == 1 {
					missingCalls.Add(1)
					if outage.Load() {
						w.WriteHeader(http.StatusServiceUnavailable)
						return
					}
				}
			}
			writeScopedFixture(w, rules, request.Stage == "cross_check")
			return
		}
		if bytes.Contains(raw, []byte(`\"window\"`)) {
			writeScopedFixture(w, request.Rules, false)
			return
		}
		if !bytes.Contains(raw, []byte("fileReviews")) && !bytes.Contains(raw, []byte("cross_check")) {
			if bytes.Contains(raw, []byte("合成定级报告.docx")) {
				fullReport.Add(1)
			}
			if bytes.Contains(raw, []byte("合成备案表.docx")) {
				formCalls.Add(1)
			}
		}
		r.Body = io.NopCloser(bytes.NewReader(raw))
		if err := writeCheckpointFixture(w, r, &failSummary); err != nil {
			t.Error(err)
		}
	}))
	defer server.Close()
	model := newDeepSeek(defaultDeepSeekConfig(), "fixture-key")
	model.endpoint = server.URL
	docs := checkpointDocuments()
	docs[1].Lines = append(docs[1].Lines,
		Line{Location: "第 3 段", Text: "（三）承载业务"},
		Line{Location: "第 4 段", Text: "系统主要提供工单受理。"},
		Line{Location: "第 5 段", Text: "（四）承载数据"})
	for n := range 120 {
		docs[1].Lines = append(docs[1].Lines, Line{Location: fmt.Sprintf("第 %d 段", n+6),
			Text: strings.Repeat("无关摆渡描述。", 16)})
	}
	store := memoryReviewCheckpoints{results: make(map[string]BatchResult)}
	failed, err := model.AssessWithCheckpoints(t.Context(), docs, Unit{}, nil, store)
	if !errors.Is(err, modelUnavailable) || len(failed.Checks) != len(Rules()) ||
		firstGroup.Load() != 1 || missingCalls.Load() != 1 {
		t.Fatalf("预期仅缺项补跑遇到上游故障，首组 %d，缺项 %d，终审 %d，错误 %v",
			firstGroup.Load(), missingCalls.Load(), len(failed.Checks), err)
	}
	outage.Store(false)
	resumed, err := model.AssessWithCheckpoints(t.Context(), docs, Unit{}, nil, store)
	if err != nil || len(resumed.Checks) != len(Rules()) || firstGroup.Load() != 1 ||
		missingCalls.Load() != 2 || fullReport.Load() != 0 || formCalls.Load() != 1 {
		t.Fatalf("续跑未复用已完成规则：首组 %d，缺项 %d，整份报告 %d，备案表 %d，错误 %v",
			firstGroup.Load(), missingCalls.Load(), fullReport.Load(), formCalls.Load(), err)
	}
}

// readGroupFixture 用途为读取文字、续审和终审请求中实际分配的规则。
// 参数 t、raw 为测试上下文及模型接收到的请求。
// 返回值 规则分组请求和分组标志。
func readGroupFixture(t *testing.T, raw []byte) (groupFixtureRequest, bool) {
	t.Helper()
	var request struct {
		Messages []struct{ Content json.RawMessage }
	}
	if err := json.Unmarshal(raw, &request); err != nil || len(request.Messages) < 2 {
		t.Errorf("无法读取审核请求：%v", err)
		return groupFixtureRequest{}, false
	}
	content := request.Messages[len(request.Messages)-1].Content
	var payload string
	if len(content) == 0 {
		return groupFixtureRequest{}, false
	}
	if content[0] == '"' {
		_ = json.Unmarshal(content, &payload)
	} else {
		var parts []aiContent
		_ = json.Unmarshal(content, &parts)
		if len(parts) != 0 {
			payload = parts[0].Text
		}
	}
	var group groupFixtureRequest
	_ = json.Unmarshal([]byte(payload), &group)
	return group, group.RuleGroup != ""
}

// writeScopedFixture 用途为输出与输入范围对应的合成审核 JSON。
// 参数 w、rules、compare 为响应、规则和是否为跨材料续审。
// 返回值 无。
func writeScopedFixture(w http.ResponseWriter, rules []Rule, compare bool) {
	items := make([]aiItem, 0, len(rules))
	for _, rule := range rules {
		items = append(items, aiItem{RuleID: rule.ID, Status: "manual", Message: "待引用原件核对"})
	}
	payload := map[string]any{"items": items}
	if compare {
		payload["comparisons"] = unresolvedComparisonFixtures(rules)
	}
	body, _ := json.Marshal(payload)
	fmt.Fprintf(w, `{"choices":[{"finish_reason":"stop","message":{"content":%q}}]}`, body)
}

// unresolvedComparisonFixtures 用途 生成已执行但缺少同口径原文的跨材料回包。
// 参数 rules 为本轮要求比较的规则。
// 返回值 每个规则恰好一条的待核比较结论。
func unresolvedComparisonFixtures(rules []Rule) []aiItem {
	comparisons := make([]aiItem, 0, len(rules))
	for _, rule := range rules {
		comparisons = append(comparisons, aiItem{RuleID: rule.ID,
			Status: "unresolved", Message: "两份原件缺少可对应的" + rule.Title + "字段"})
	}
	return comparisons
}

// TestTruncatedSummaryUsesRulesAndCurrentEvidence 用途为验证整批终审截断后直接按组汇总并限制单件上下文。
// 参数 t 提供脱敏材料和本地模型测试上下文。
// 返回值 无。
func TestTruncatedSummaryUsesRulesAndCurrentEvidence(t *testing.T) {
	var wholeSummary, groupedSummary, failSummary atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
			return
		}
		if bytes.Contains(raw, []byte("fileReviews")) {
			request, grouped := readGroupFixture(t, raw)
			if grouped {
				groupedSummary.Add(1)
				if request.RuleGroup == "business" && bytes.Contains(raw, []byte(`"ruleId\":\"protection_level\"`)) {
					t.Error("终审业务组收到等级规则结果")
				}
				writeScopedFixture(w, request.Rules, false)
				return
			}
			wholeSummary.Add(1)
			fmt.Fprint(w, `{"choices":[{"finish_reason":"length","message":{"content":"{\"items\":["}}]}`)
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(raw))
		if err := writeCheckpointFixture(w, r, &failSummary); err != nil {
			t.Error(err)
		}
	}))
	defer server.Close()
	model := newDeepSeek(defaultDeepSeekConfig(), "fixture-key")
	model.endpoint = server.URL
	got, err := model.AssessBatch(t.Context(), checkpointDocuments(), Unit{}, nil)
	if err != nil || wholeSummary.Load() != 1 || groupedSummary.Load() != int32(len(auditRuleGroups)) ||
		!reusableChecks(got.Checks) {
		t.Fatalf("无完整终审：全量 %d 次，分组 %d 次，得到 %d 项，错误 %v",
			wholeSummary.Load(), groupedSummary.Load(), len(got.Checks), err)
	}
}

// TestScopedReviewVerifiesRuleAndSourceIDs 用途为确认组内输出只采纳合法规则与真实来源。
// 参数 t 提供组内规则、已脱敏的来源和合成输出。
// 返回值 无。
func TestScopedReviewVerifiesRuleAndSourceIDs(t *testing.T) {
	const original = "该系统为测试用户提供工单受理服务。"
	source := aiSource(3, checkpointDocuments()[1], "第 4 段")
	source.Prompt.Text = original
	rules := []Rule{{ID: "business_description"}}
	raw := []byte(`{"items":[{"ruleId":"business_description","status":"pass","message":"原文支持工单受理","evidence":[{"sourceId":"S3"}]}]}`)
	got, err := validateScopedItems(raw, []preparedSource{source}, rules)
	if err != nil || len(got) != 1 || got[0].Status != "pass" || len(got[0].Evidence) != 1 ||
		got[0].Evidence[0].Quote != original || got[0].Evidence[0].Location != "第 4 段" {
		t.Fatalf("未从可信出处恢复规则证据：%+v，%v", got, err)
	}
	if _, err := validateScopedItems(bytes.ReplaceAll(raw, []byte("business_description"), []byte("protection_level")),
		[]preparedSource{source}, rules); err == nil {
		t.Fatal("不得接收组外规则")
	}
}
