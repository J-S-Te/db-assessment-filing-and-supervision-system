package filingaudit

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
)

// TestProvenDatesStayOutOfWholeComparison 用途 验证跨材料整轮发包排除已有本地结论的日期规则。
// 参数 t 为合成 Word 原件、检查点及回环模型的测试上下文。
// 返回值 无。
func TestProvenDatesStayOutOfWholeComparison(t *testing.T) {
	file, forms := dateFollowupFixture(true)
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		var request completionInput
		var input reviewFollowup
		if json.NewDecoder(r.Body).Decode(&request) != nil || len(request.Messages) != 4 {
			t.Error("未收到合法的整轮比较会话")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		body, _ := request.Messages[3].Content.(string)
		if json.Unmarshal([]byte(body), &input) != nil {
			t.Error("无法读取跨材料待审规则")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if input.RuleGroup != "" || len(input.Rules) != len(Rules())-1 ||
			slices.ContainsFunc(input.Rules, func(rule Rule) bool { return rule.ID == "classification_date" }) {
			t.Errorf("应在一轮中送其余规则，已由原件核验的日期不应重发：%s/%d",
				input.RuleGroup, len(input.Rules))
		}
		writeScopedFixture(w, input.Rules, true)
	}))
	t.Cleanup(server.Close)
	model := newDeepSeek(defaultDeepSeekConfig(), "fixture-key")
	model.endpoint = server.URL
	store := memoryReviewCheckpoints{results: make(map[string]BatchResult)}
	for range 2 {
		checks, err := model.followupDocument(t.Context(), file, forms, Unit{}, store, func(string) error { return nil })
		if err != nil || len(checks) != len(Rules()) || calls.Load() != 1 {
			t.Fatalf("其余规则应正常核对且续领复用同批结果：请求 %d 次、结果 %d 项、错误 %v",
				calls.Load(), len(checks), err)
		}
		assertDateFollowupResult(t, checks, false)
	}
}

// TestDateFollowupPreservesProvenPartWhenOtherDateMissing 用途 验证缺实填原文时保留本地结果及独立待核。
// 参数 t 为缺少报告投运日期的两份原件及回环模型测试上下文。
// 返回值 无。
func TestDateFollowupPreservesProvenPartWhenOtherDateMissing(t *testing.T) {
	file, forms := dateFollowupFixture(false)
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		t.Error("仅有建设时点而无同口径投运原文时，应保留待核，避免发出日期补查")
		writeScopedFixture(w, []Rule{{ID: "classification_date"}}, true)
	}))
	t.Cleanup(server.Close)
	model := newDeepSeek(defaultDeepSeekConfig(), "fixture-key")
	model.endpoint = server.URL
	rules := []Rule{{ID: "classification_date"}}
	checks, err := model.requestFollowupGroup(t.Context(), file, forms, Unit{}, nil,
		ComparingMaterials, nil, auditRuleGroups[0], rules)
	if err != nil || len(checks) != 1 || calls.Load() != 0 {
		t.Fatalf("日期缺证应本地保留原有核验：请求 %d 次、结果 %+v、错误 %v", calls.Load(), checks, err)
	}
	assertDateFollowupResult(t, checks, true)
}

// dateFollowupFixture 用途 生成带同对象明确日期和报告落款疑问的两份合成原件。
// 参数 withCommission 表示报告是否含可与备案表配对的实际投运日期。
// 返回值 有报告单件结论的定级报告和备案表。
func dateFollowupFixture(withCommission bool) (reviewedDocument, []reviewedDocument) {
	formDoc := auditFixture(form, "合成备案表.docx", "定级对象名称：合成场馆系统",
		"定级时间：2025年3月5日", "填表日期：2025年3月5日", "投入运行日期：2025年1月2日")
	reportDoc := auditFixture(report, "合成定级报告.docx", "定级对象名称：合成场馆系统",
		"定级日期：2025年3月8日", "建设年月：2024年12月", "报告落款日期：未填")
	if withCommission {
		reportDoc.Lines = append(reportDoc.Lines, Line{Text: "投入运行日期：2025年1月2日"})
	}
	for index := range formDoc.Lines {
		formDoc.Lines[index].Location = "第 " + string(rune('1'+index)) + " 段"
	}
	for index := range reportDoc.Lines {
		reportDoc.Lines[index].Location = "第 " + string(rune('1'+index)) + " 段"
	}
	signature := reportDoc.evidenceAt(reportDoc.Lines[3].Location, reportDoc.Lines[3].Text)
	independent := Result{RuleID: "classification_date", Status: "manual", Message: "报告落款日期待核实。",
		Evidence: []Evidence{signature}, findings: []reviewFinding{
			{Kind: "pending", Field: "report_signature_date", Text: "报告落款日期待核实。", Evidence: []Evidence{signature}},
		}}
	return reviewedDocument{doc: reportDoc, checks: []Result{independent}}, []reviewedDocument{{doc: formDoc}}
}

// assertDateFollowupResult 用途 核对同一规则内的确定日期差异、独立待核和原件定位。
// 参数 t、checks 为测试及返回的规则列表，missingCommission 表示报告实际投运日期缺失。
// 返回值 无。
func assertDateFollowupResult(t *testing.T, checks []Result, missingCommission bool) {
	t.Helper()
	i := slices.IndexFunc(checks, func(check Result) bool { return check.RuleID == "classification_date" })
	if i < 0 {
		t.Fatal("返回缺少日期规则")
	}
	check := checks[i]
	if check.Status != "fail" || !check.CrossMaterial ||
		!strings.Contains(check.Message, "2025-03-05") || !strings.Contains(check.Message, "2025-03-08") ||
		!slices.ContainsFunc(check.findings, func(finding reviewFinding) bool {
			return finding.Kind == "cross_defect" && finding.Field == "form_report_classification_date" &&
				len(finding.Evidence) == 2 && finding.Evidence[0].Location == "第 2 段" &&
				finding.Evidence[1].Location == "第 2 段"
		}) ||
		!slices.ContainsFunc(check.findings, func(finding reviewFinding) bool {
			return finding.Kind == "pending" && finding.Field == "report_signature_date" &&
				len(finding.Evidence) == 1
		}) {
		t.Fatalf("应保留明确的日期差异和独立的报告落款待核：%+v", check)
	}
	kind := "checked"
	if missingCommission {
		kind = "pending"
	}
	if !slices.ContainsFunc(check.findings, func(finding reviewFinding) bool {
		return finding.Field == "form_report_commission_date" && finding.Kind == kind
	}) {
		t.Fatalf("实际投入运行日期应有独立的 %s 状态：%+v", kind, check)
	}
}

// TestFollowupFocusesOnlyUncertainPairedDate 用途 验证已确定的定级日期不随待核投运日期一并送审。
// 参数 t 为有真实投运日期候选、报告落款疑问及回环提供方的测试上下文。
// 返回值 无。
func TestFollowupFocusesOnlyUncertainPairedDate(t *testing.T) {
	file, forms := dateFollowupFixture(false)
	file.doc.Lines = append(file.doc.Lines, Line{Location: "第 5 段", Text: "系统于2025年1月3日正式投运。"})
	var requests, focus atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var input completionInput
		var payload struct {
			reviewFollowup
			DateFields []string `json:"dateFields"`
		}
		if json.NewDecoder(r.Body).Decode(&input) != nil || len(input.Messages) != 4 {
			t.Error("未收到有效日期比较请求")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		body, _ := input.Messages[3].Content.(string)
		if json.Unmarshal([]byte(body), &payload) != nil {
			t.Error("无法解析日期范围")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		requests.Add(1)
		if slices.ContainsFunc(payload.Rules, func(rule Rule) bool { return rule.ID == "classification_date" }) {
			focus.Add(1)
			if len(payload.Rules) != 1 || !slices.Equal(payload.DateFields, []string{"commission_date"}) ||
				len(payload.Sources) != 2 ||
				!slices.ContainsFunc(payload.Sources, func(source promptSource) bool {
					return source.Category == form && source.Text == "投入运行日期：2025年1月2日"
				}) ||
				!slices.ContainsFunc(payload.Sources, func(source promptSource) bool {
					return source.Category == report && source.Text == "系统于2025年1月3日正式投运"
				}) {
				t.Errorf("应只提交双方真实的投入运行候选依据，实际字段 %v、来源 %+v", payload.DateFields, payload.Sources)
			}
		}
		writeScopedFixture(w, payload.Rules, true)
	}))
	t.Cleanup(server.Close)
	model := newDeepSeek(defaultDeepSeekConfig(), "fixture-key")
	model.endpoint = server.URL
	checks, err := model.followupDocument(t.Context(), file, forms, Unit{}, nil, func(string) error { return nil })
	if err != nil || requests.Load() != 2 || focus.Load() != 1 {
		t.Fatalf("应只额外一次补查有候选的同口径日期：请求 %d 次、日期 %d 次，错误 %v",
			requests.Load(), focus.Load(), err)
	}
	assertDateFollowupResult(t, checks, true)
}

// TestDateFollowupKeepsModelForAmbiguousObject 用途 验证对象身份未配对时保持原有有界比对。
// 参数 t 为名称无法配对的 Word 原件和模型替身的测试上下文。
// 返回值 无。
func TestDateFollowupKeepsModelForAmbiguousObject(t *testing.T) {
	file, forms := dateFollowupFixture(true)
	file.doc.Lines[0].Text = "定级对象名称：另一合成系统"
	var requested atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var input completionInput
		var payload reviewFollowup
		if json.NewDecoder(r.Body).Decode(&input) != nil || len(input.Messages) != 4 {
			t.Error("未收到有效的跨材料请求")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		body, _ := input.Messages[3].Content.(string)
		if json.Unmarshal([]byte(body), &payload) != nil {
			t.Error("无法读取比较范围")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if slices.ContainsFunc(payload.Rules, func(rule Rule) bool { return rule.ID == "classification_date" }) {
			requested.Add(1)
		}
		writeScopedFixture(w, payload.Rules, true)
	}))
	t.Cleanup(server.Close)
	model := newDeepSeek(defaultDeepSeekConfig(), "fixture-key")
	model.endpoint = server.URL
	checks, err := model.followupDocument(t.Context(), file, forms, Unit{}, nil, func(string) error { return nil })
	if err != nil || requested.Load() != 1 || len(checks) != len(Rules()) {
		t.Fatalf("对象未配对仍应进行正常限定的跨材料复核：请求日期 %d 次、结果 %d、错误 %v",
			requested.Load(), len(checks), err)
	}
}
