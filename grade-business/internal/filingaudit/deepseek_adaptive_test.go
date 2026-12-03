package filingaudit

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync/atomic"
	"testing"
)

// TestComparisonResumesOnlyUnverifiedRule 用途 验证跨材料证据校验失败后只续审缺项。
// 参数 t 为两份合成材料和本地模型替身的测试上下文。
// 返回值 无。
func TestComparisonResumesOnlyUnverifiedRule(t *testing.T) {
	var whole, missing atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
			return
		}
		scope, grouped := readGroupFixture(t, raw)
		if grouped {
			if scope.Stage != "cross_check" || len(scope.Rules) != 1 ||
				scope.Rules[0].ID != "classification_date" {
				t.Errorf("续审应只提交日期规则，实际 %+v", scope.Rules)
			}
			if missing.Add(1) == 1 {
				w.WriteHeader(http.StatusGatewayTimeout)
				return
			}
			writeScopedFixture(w, scope.Rules, true)
			return
		}
		whole.Add(1)
		items := make([]aiItem, 0, len(Rules()))
		for _, rule := range Rules() {
			item := aiItem{RuleID: rule.ID, Status: "manual", Message: "原件缺少对应字段"}
			if rule.ID == "classification_date" {
				item.Status, item.Message = "pass", "两处日期一致"
				item.Evidence = []aiCitation{{"unknown", "不在原件中的日期"}}
			}
			items = append(items, item)
		}
		body, _ := json.Marshal(map[string]any{"items": items, "comparisons": unresolvedComparisonFixtures(Rules())})
		fmt.Fprintf(w, `{"choices":[{"finish_reason":"stop","message":{"content":%q}}]}`, body)
	}))
	defer server.Close()
	model := newDeepSeek(defaultDeepSeekConfig(), "fixture-key")
	model.endpoint = server.URL
	docs := checkpointDocuments()
	file := reviewedDocument{doc: docs[1]}
	forms := []reviewedDocument{{doc: docs[0]}}
	store := memoryReviewCheckpoints{results: make(map[string]BatchResult)}
	progress := func(string) error { return nil }
	if _, err := model.followupDocument(t.Context(), file, forms, Unit{}, store, progress); !IsReviewTimeout(err) {
		t.Fatalf("无效日期引用需要单独补跑，预期收到超时，实际 %v", err)
	}
	file.checks = []Result{{RuleID: "seals", Status: "manual", Message: "单件新增签章待核说明"}}
	got, err := model.followupDocument(t.Context(), file, forms, Unit{}, store, progress)
	if err != nil || len(got) != len(Rules()) || whole.Load() != 1 || missing.Load() != 2 {
		t.Fatalf("缺项续审未复用其他规则：整轮 %d 次，缺项 %d 次，结果 %d 项，错误 %v",
			whole.Load(), missing.Load(), len(got), err)
	}
}

// TestComparisonRefreshesWhenVisualEvidenceArrives 用途 验证新证据触发重审且只补跑缺项。
// 参数 t 为两份合成材料、图像观察和本地模型替身的测试上下文。
// 返回值 无。
func TestComparisonRefreshesWhenVisualEvidenceArrives(t *testing.T) {
	var whole, missing atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
			return
		}
		input, grouped := readGroupFixture(t, raw)
		if grouped {
			if len(input.Rules) != 1 || input.Rules[0].ID != "classification_date" {
				t.Errorf("应只补跑缺少的日期规则，实际 %+v", input.Rules)
			}
			missing.Add(1)
		} else if len(input.Rules) != len(Rules()) {
			t.Errorf("整轮跨材料请求缺少审核目录，实际 %d 项", len(input.Rules))
		} else if whole.Add(1) == 2 {
			input.Rules = slices.DeleteFunc(input.Rules, func(rule Rule) bool {
				return rule.ID == "classification_date"
			})
		}
		writeScopedFixture(w, input.Rules, true)
	}))
	defer server.Close()
	model := newDeepSeek(defaultDeepSeekConfig(), "fixture-key")
	model.endpoint = server.URL
	docs := checkpointDocuments()
	file, forms := reviewedDocument{doc: docs[1]}, []reviewedDocument{{doc: docs[0]}}
	store := memoryReviewCheckpoints{results: make(map[string]BatchResult)}
	image := Image{RuleID: "seals", Location: "第 3 段", Approved: true}
	observation := imageObservationSource(file.doc, image, 0, visualObservation{
		Status: topologyObserved, Value: "签章栏可见盖章",
	})
	for _, sources := range [][]preparedSource{nil, {*observation}} {
		checks, err := model.continueDocument(t.Context(), file, forms, Unit{}, sources, store,
			"合成原件续审", func(string) error { return nil })
		if err != nil || len(checks) != len(Rules()) {
			t.Fatalf("跨材料核验结果 %d 项，错误 %v", len(checks), err)
		}
	}
	if whole.Load() != 2 || missing.Load() != 1 {
		t.Fatalf("图像证据补齐后应重新核验并只续审缺项，整轮 %d 次，缺项 %d 次", whole.Load(), missing.Load())
	}
}

// TestGroupedComparisonSplitsTimeout 用途 验证组超时后只拆未完成项，领取恢复后复用已核验的单项。
// 参数 t 为旧版 Word 合成原件及本地模型替身的测试上下文。
// 返回值 无。
func TestGroupedComparisonSplitsTimeout(t *testing.T) {
	var broad, dated, other atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
			return
		}
		group, scoped := readGroupFixture(t, raw)
		if !scoped || group.Stage != "cross_check" || len(group.Rules) == 0 {
			t.Error("旧版 Word 的跨材料请求应明确本轮适用规则")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if group.RuleGroup == "identity" && len(group.Rules) > 1 {
			broad.Add(1)
			w.WriteHeader(http.StatusGatewayTimeout)
			return
		}
		if group.Rules[0].ID == "classification_date" {
			if dated.Add(1) == 1 {
				w.WriteHeader(http.StatusGatewayTimeout)
				return
			}
		} else {
			other.Add(1)
		}
		writeScopedFixture(w, group.Rules, true)
	}))
	defer server.Close()
	model := newDeepSeek(defaultDeepSeekConfig(), "fixture-key")
	model.endpoint = server.URL
	docs := checkpointDocuments()
	docs[1].FileName = "合成定级报告.doc"
	file, forms := reviewedDocument{doc: docs[1]}, []reviewedDocument{{doc: docs[0]}}
	store := memoryReviewCheckpoints{results: make(map[string]BatchResult)}
	progress := func(string) error { return nil }
	if _, err := model.followupDocument(t.Context(), file, forms, Unit{}, store, progress); !IsReviewTimeout(err) {
		t.Fatalf("日期仍未核验，应继续等待，实际 %v", err)
	}
	previousOther := other.Load()
	checks, err := model.followupDocument(t.Context(), file, forms, Unit{}, store, progress)
	if err != nil || len(checks) != len(Rules()) || broad.Load() != 1 || dated.Load() != 2 || other.Load() != previousOther {
		t.Fatalf("只应继续日期核对：结果 %d，整组 %d，日期 %d，其他从 %d 到 %d，错误 %v",
			len(checks), broad.Load(), dated.Load(), previousOther, other.Load(), err)
	}
}

// TestLegacyComparisonMustBeRechecked 用途 验证没有比较证据的旧规则结果不能冒充已核验比较。
// 参数 t 为旧指纹、内存检查点及回环比对的测试上下文。
// 返回值 无。
func TestLegacyComparisonMustBeRechecked(t *testing.T) {
	ctx := t.Context()
	store := memoryReviewCheckpoints{results: make(map[string]BatchResult)}
	docs := checkpointDocuments()[:2]
	file, forms := reviewedDocument{doc: docs[1]}, []reviewedDocument{{doc: docs[0]}}
	model := newDeepSeek(defaultDeepSeekConfig(), "fixture-key")
	_, formSources := summarySources(forms)
	var observations []preparedSource
	key, err := fingerprint(checkpointProtocol, "cross-material", model.Profile(), followupPrompt,
		Rules(), file.doc, docs[:1], observations, formSources, Unit{})
	if err != nil {
		t.Fatal(err)
	}
	const onlyLocal = "旧版只审核单件"
	var previous []Result
	for _, rule := range Rules() {
		previous = append(previous, Result{RuleID: rule.ID, Status: "manual", Message: onlyLocal})
	}
	if err := store.Save(ctx, key, BatchResult{Checks: previous}); err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		writeScopedFixture(w, Rules(), true)
	}))
	t.Cleanup(server.Close)
	model.endpoint = server.URL
	checks, err := model.followupDocument(ctx, file, forms, Unit{}, store, func(string) error { return nil })
	if err != nil || calls.Load() != 1 || len(checks) != len(Rules()) || checks[0].Message == onlyLocal {
		t.Fatalf("旧比较键不能跳过新批校验：调用 %d 次，检查 %+v，错误 %v", calls.Load(), checks, err)
	}
}

// TestScopedDocumentUsesReasoningByRule 用途 验证简单字段核对与复杂等级判断使用不同思考档。
// 参数 t 为模型请求和用量记录的测试上下文。
// 返回值 无。
func TestScopedDocumentUsesReasoningByRule(t *testing.T) {
	sent := make(chan string, 2)
	var measured []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var input completionInput
		if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
			t.Error(err)
			return
		}
		sent <- input.ReasoningEffort
		var payload groupFixtureRequest
		if err := json.Unmarshal([]byte(input.Messages[1].Content.(string)), &payload); err != nil {
			t.Error(err)
			return
		}
		writeScopedFixture(w, payload.Rules, false)
	}))
	defer server.Close()
	config := defaultDeepSeekConfig()
	config.DocumentReasoningEffort = "max"
	model := newDeepSeek(config, "fixture-key")
	model.endpoint = server.URL
	ctx := WithUsageObserver(t.Context(), func(_ context.Context, usage Usage) {
		measured = append(measured, usage.ReasoningEffort)
	})
	doc := checkpointDocuments()[0]
	for _, id := range []string{"object_number", "protection_level"} {
		group := auditRuleGroups[slices.IndexFunc(auditRuleGroups, func(group ruleGroup) bool {
			return slices.Contains(group.rules, id)
		})]
		rules := slices.DeleteFunc(Rules(), func(rule Rule) bool { return rule.ID != id })
		if _, err := model.requestDocumentGroup(ctx, doc, Unit{}, group, rules, nil); err != nil {
			t.Fatal(err)
		}
	}
	want := []string{"none", "max"}
	actual := []string{<-sent, <-sent}
	if !slices.Equal(actual, want) || !slices.Equal(measured, want) {
		t.Fatalf("请求与用量应记录不同思考档：请求 %v，用量 %v", actual, measured)
	}
}

// TestAuditCoverageRecordsRuleExecution 用途 验证批次区分已核验、发现问题、证据不足和未能执行。
// 参数 t 为混合业务结果与缺项的测试上下文。
// 返回值 无。
func TestAuditCoverageRecordsRuleExecution(t *testing.T) {
	proof := []Evidence{{AttachmentID: "attachment", Location: "第 1 段", Quote: "实填原文"}}
	results := []Result{
		{RuleID: "object_number", Status: "pass", Evidence: proof},
		{RuleID: SystemInformationRuleID, Status: "pass", Evidence: proof},
		{RuleID: UnitInformationRuleID, Status: "fail", Evidence: proof},
		{RuleID: "classification_date", Status: "manual", Message: invalidEvidenceMessage},
		{RuleID: "seals", Status: "manual", Message: incompleteSummaryMessage},
	}
	coverage := AuditCoverage(nil, BatchResult{}, results, false)
	raw, err := json.Marshal(coverage)
	if err != nil {
		t.Fatal(err)
	}
	var published struct {
		RuleExecutions []struct{ RuleID, Status string }
	}
	if err := json.Unmarshal(raw, &published); err != nil || len(published.RuleExecutions) != len(Rules()) {
		t.Fatalf("发布结果应列出全部规则，实际 %s，%v", raw, err)
	}
	for ruleID, want := range map[string]string{
		"object_number": "checked", SystemInformationRuleID: "checked", UnitInformationRuleID: "issue_found",
		"classification_date": "insufficient_evidence", "seals": "execution_failed",
	} {
		if !slices.ContainsFunc(published.RuleExecutions, func(item struct{ RuleID, Status string }) bool {
			return item.RuleID == ruleID && item.Status == want
		}) {
			t.Errorf("覆盖记录缺少 %s 的 %s 状态，实际 %s", ruleID, want, raw)
		}
	}
}
