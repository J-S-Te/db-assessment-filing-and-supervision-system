package filingaudit

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// TestSummaryResumesGroupedAfterZeroResultDeadline 验证整批终审超时后沿既定范围续审。
// 参数 t 为隔离模型、合成终审输入和检查点的测试上下文。
// 返回值 无。
func TestSummaryResumesGroupedAfterZeroResultDeadline(t *testing.T) {
	var lock sync.Mutex
	var wholeRequests int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		input := readSummaryRepairInput(t, request)
		if input.Group == "" {
			lock.Lock()
			wholeRequests++
			first := wholeRequests == 1
			lock.Unlock()
			if first {
				<-request.Context().Done()
				return
			}
		}
		writeSummaryRepairReply(t, w, input.Rules)
	}))
	defer server.Close()

	model := newDeepSeek(defaultDeepSeekConfig(), "fixture-key")
	model.endpoint = server.URL
	store := memoryReviewCheckpoints{results: make(map[string]BatchResult)}
	ctx, cancel := context.WithTimeout(t.Context(), 250*time.Millisecond)
	defer cancel()
	first, err := model.requestSummary(ctx, nil, nil, Rules(), nil, Unit{}, store)
	if len(first) != 0 || !errors.Is(err, ErrSummaryIncomplete) || !IsReviewTimeout(err) {
		t.Fatalf("首轮应零结果超时，实际 %d 项、%v", len(first), err)
	}

	results, err := model.requestSummary(t.Context(), nil, nil, Rules(), nil, Unit{}, store)
	if err != nil || len(results) != len(Rules()) {
		t.Fatalf("续审应完成全部规则，实际 %d 项、%v", len(results), err)
	}
	lock.Lock()
	defer lock.Unlock()
	if wholeRequests != 1 {
		t.Fatalf("零结果超时后重复发出整批终审，整批请求共 %d 次", wholeRequests)
	}
}

// TestSummaryIncompleteReplyOnlyResendsMissingRules 验证普通回包漏项时只续审未完成规则。
// 参数 t 为隔离模型、合成终审输入和检查点的测试上下文。
// 返回值 无。
func TestSummaryIncompleteReplyOnlyResendsMissingRules(t *testing.T) {
	rules := Rules()
	validated := rules[0].ID
	var lock sync.Mutex
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		input := readSummaryRepairInput(t, request)
		lock.Lock()
		requests++
		first := requests == 1
		lock.Unlock()
		if first {
			writeSummaryRepairReply(t, w, rules[:1])
			return
		}
		if slices.ContainsFunc(input.Rules, func(rule Rule) bool { return rule.ID == validated }) {
			t.Errorf("后续请求重复包含已核验规则 %s，组别 %q", validated, input.Group)
		}
		writeSummaryRepairReply(t, w, input.Rules)
	}))
	defer server.Close()

	model := newDeepSeek(defaultDeepSeekConfig(), "fixture-key")
	model.endpoint = server.URL
	store := memoryReviewCheckpoints{results: make(map[string]BatchResult)}
	results, err := model.requestSummary(t.Context(), nil, nil, rules, nil, Unit{}, store)
	if err != nil || len(results) != len(rules) || results[0].RuleID != validated {
		t.Fatalf("应保留已核验项并补齐缺项，实际 %d 项、%v", len(results), err)
	}
}

// TestSummaryGroupKeepsValidRulesFromMixedReply 验证局部坏回包只重做缺项。
// 参数 t 提供只请求本地模型替身的测试上下文。
// 返回值 无。
func TestSummaryGroupKeepsValidRulesFromMixedReply(t *testing.T) {
	validated := Rules()[0]
	var identityRequests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		input := readSummaryRepairInput(t, request)
		if input.Group == "identity" && identityRequests.Add(1) == 1 {
			writeSummaryRepairReply(t, w, []Rule{validated, {ID: "out_of_scope"}})
			return
		}
		if input.Group == "identity" &&
			slices.ContainsFunc(input.Rules, func(rule Rule) bool { return rule.ID == validated.ID }) {
			t.Errorf("混合回包后重复发送已核验规则 %s", validated.ID)
		}
		writeSummaryRepairReply(t, w, input.Rules)
	}))
	defer server.Close()

	model := newDeepSeek(defaultDeepSeekConfig(), "fixture-key")
	model.endpoint = server.URL
	store := memoryReviewCheckpoints{results: make(map[string]BatchResult)}
	files := []summaryFile{{Name: "合成备案表.doc", Category: form}, {Name: "合成定级报告.docx", Category: report}}
	results, err := model.requestSummary(t.Context(), files, nil, Rules(), nil, Unit{}, store)
	if err != nil || len(results) != len(Rules()) {
		t.Fatalf("应保留已核验项并补齐缺项，实际 %d 项、%v", len(results), err)
	}
}

// TestSummaryIssuesExcludeRuleOverview 验证终审概要不会重复生成一个已确认问题。
// 参数 t 为终审替身和原文核验的本地测试上下文。
// 返回值 无。
func TestSummaryIssuesExcludeRuleOverview(t *testing.T) {
	const quote = "系统承载申请、受理业务"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		raw, err := json.Marshal(map[string][]aiItem{"items": {{
			RuleID: "business_description", Status: "fail", Message: "业务描述存在两处问题",
			Evidence: []aiCitation{{SourceID: "S1", Quote: quote}},
			Findings: []aiFinding{{Kind: "defect", Code: "R03", Field: "service_scope",
				Text:     "R03 承载业务缺少服务边界的具体说明",
				Evidence: []aiCitation{{SourceID: "S1", Quote: quote}}}},
		}}})
		if err != nil {
			t.Error(err)
			return
		}
		if err := json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{
			"finish_reason": "stop", "message": map[string]string{"content": string(raw)},
		}}}); err != nil {
			t.Error(err)
		}
	}))
	defer server.Close()

	model := newDeepSeek(defaultDeepSeekConfig(), "fixture-key")
	model.endpoint = server.URL
	source := aiSource(1, checkpointDocuments()[1], "第 3 段")
	source.Prompt.Text = quote
	rules := auditRuleGroups[1].selectedRules()
	results, err := model.requestSummary(t.Context(), nil, []preparedSource{source}, rules, nil, Unit{}, nil)
	issues := AuditIssues(results, nil)
	if err != nil || len(issues) != 1 || issues[0].Status != "confirmed" || issues[0].Field != "service_scope" {
		t.Fatalf("只应生成已核验的逐条明细：%+v，错误 %v", issues, err)
	}
}

// TestSummaryMasksUnlabelledPlatformNumberFromOldCheck 用途 防止历史意见中的平台编号出站。
// 参数 t 为审核模型替身及包含合成编号的两份原件。
// 返回值 无。
func TestSummaryMasksUnlabelledPlatformNumberFromOldCheck(t *testing.T) {
	const number = "NW-2026-PROOF-0007"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		wire, err := io.ReadAll(request.Body)
		if err != nil {
			t.Error(err)
			return
		}
		if strings.Contains(string(wire), number) || !strings.Contains(string(wire), platformNumberMask) {
			t.Error("终审请求应遮盖旧意见中的同一实际编号")
		}
		var input completionInput
		var payload summaryInput
		if err := json.Unmarshal(wire, &input); err != nil || len(input.Messages) != 2 {
			t.Error("终审请求结构错误", err)
			return
		}
		if body, ok := input.Messages[1].Content.(string); !ok || json.Unmarshal([]byte(body), &payload) != nil {
			t.Error("无法读取终审输入")
			return
		}
		writeSummaryRepairReply(t, w, payload.Rules)
	}))
	defer server.Close()

	model := newDeepSeek(defaultDeepSeekConfig(), "fixture-key")
	model.endpoint = server.URL
	formDoc, reportDoc := checkpointDocuments()[0], checkpointDocuments()[1]
	formDoc.Lines = append(formDoc.Lines, Line{Location: "表四 06", Text: "云平台备案编号：" + number})
	files := []reviewedDocument{{doc: formDoc}, {doc: reportDoc, checks: []Result{{
		RuleID: "filing_certificate", Status: "manual", Message: "旧意见仅记录 " + number + " 待核",
		Evidence: []Evidence{reportDoc.evidenceAt("第 3 段", "旧回包保留 "+number)},
	}}}}
	if results, err := model.summarizeReviews(t.Context(), files, Unit{}, nil); err != nil || len(results) != len(Rules()) {
		t.Fatalf("脱敏后终审仍应完成全部规则：%d，%v", len(results), err)
	}
}

// readSummaryRepairInput 读取测试替身收到的终审规则范围。
// 参数 t、request 为测试上下文和发往替身的请求。
// 返回值 已解析的当前终审输入。
func readSummaryRepairInput(t *testing.T, request *http.Request) summaryInput {
	t.Helper()
	var wire completionInput
	var input summaryInput
	if err := json.NewDecoder(request.Body).Decode(&wire); err != nil || len(wire.Messages) != 2 {
		t.Error("无法读取终审请求", err)
		return input
	}
	content, _ := wire.Messages[1].Content.(string)
	if err := json.Unmarshal([]byte(content), &input); err != nil {
		t.Error("无法读取终审范围", err)
	}
	return input
}

// writeSummaryRepairReply 为模型替身返回已完成的指定规则。
// 参数 t、w、rules 为测试上下文、回复目标和本轮实际返回的规则。
// 返回值 无。
func writeSummaryRepairReply(t *testing.T, w http.ResponseWriter, rules []Rule) {
	t.Helper()
	items := make([]aiItem, 0, len(rules))
	for _, rule := range rules {
		items = append(items, aiItem{RuleID: rule.ID, Status: "manual", Message: "请核实原件"})
	}
	raw, err := json.Marshal(map[string][]aiItem{"items": items})
	if err != nil {
		t.Error(err)
		return
	}
	if err := json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{
		"finish_reason": "stop", "message": map[string]string{"content": string(raw)},
	}}}); err != nil {
		t.Error(err)
	}
}
