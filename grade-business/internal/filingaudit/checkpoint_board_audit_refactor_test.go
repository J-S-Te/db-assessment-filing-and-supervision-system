package filingaudit

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"unicode/utf8"
)

type phase2ObservedRequest struct {
	Rules         []Rule
	PendingChecks []ModelPendingCheck
	Characters    int
	Text          string
	Compare       bool
}

// TestAuditRefactorPhase2Payload 用途 对同一案的回环请求逐个检查实发职责和原文。
// 参数 t 为具有正式备案表物理栏位和独立报告正文的测试上下文。
// 返回值 无。输出请求次数和字符数，代码专属字段仍外发时失败。
func TestAuditRefactorPhase2Payload(t *testing.T) {
	const credit = "91330100T0XYNTHA2Q"
	const district = "012345"
	tables := inventoryFixtureTables("第二级")
	tables[0].rows = append(tables[0].rows, []string{"02 统一社会信用代码", credit},
		[]string{"05 行政区划代码", district})
	tables[1].rows[1] = []string{"02 定级对象编号", "26001"}
	tables[2].rows = append(tables[2].rows, []string{"04 定级时间", "2026年6月7日"},
		[]string{"填表日期", "2026年6月8日"})
	doc := inventoryWordFixture(t, "", tables)
	reportDoc := filingInventoryReportFixture(t, []string{"定级对象名称：合成甲系统",
		"R03 承载业务", "供内部人员办理合成独立业务", "R04 承载数据", "业务日志存放在本地"}, nil)
	reportDoc.AttachmentID = "phase2-report"
	unit := Unit{Name: "合成备案单位", Code: credit}
	before, _ := phase2CaptureCase(t, false, []Document{doc, reportDoc}, unit)
	after, batch := phase2CaptureCase(t, true, []Document{doc, reportDoc}, unit)
	for _, run := range []struct {
		name  string
		calls []phase2ObservedRequest
	}{{"基线", before}, {"剪枝", after}} {
		chars := 0
		for _, call := range run.calls {
			chars += call.Characters
		}
		t.Logf("%s  案件数=1  Mock模型调用=%d  Prompt字符数=%d", run.name, len(run.calls), chars)
	}
	if len(before) == 0 || len(after) == 0 {
		t.Fatal("基线和剪枝场景均须产生真实回环请求")
	}
	if !slices.ContainsFunc(before, func(call phase2ObservedRequest) bool {
		return strings.Contains(call.Text, credit) && strings.Contains(call.Text, district)
	}) {
		t.Fatal("基线须证明确实发送过专属值")
	}
	for _, call := range after {
		for _, check := range call.PendingChecks {
			if strings.HasPrefix(check.Field, "filing_table_") ||
				slices.Contains([]string{"district_code", unitCreditField, "filing_form_dates"}, check.Field) {
				t.Errorf("确定性字段仍出现在待审清单 %s", check.Field)
			}
		}
		if strings.Contains(call.Text, district) || strings.Contains(call.Text, credit) {
			for _, value := range []string{district, credit} {
				if idx := strings.Index(call.Text, value); idx >= 0 {
					t.Errorf("代码专属原文仍进入请求 %q", call.Text[max(0, idx-60):min(len(call.Text), idx+70)])
				}
			}
		}
	}
	if !slices.ContainsFunc(after, func(call phase2ObservedRequest) bool {
		return strings.Contains(call.Text, "供内部人员办理合成独立业务")
	}) {
		t.Error("需要语义核验的报告原文被误剪")
	}
	if !slices.ContainsFunc(batch.Checks, func(check Result) bool {
		return check.RuleID == "classification_date" && check.Status == "fail" && len(check.Evidence) > 0
	}) {
		t.Error("已剪枝的本地日期缺陷仍须带证据发布")
	}
}

// phase2CaptureCase 用途 通过隔离回环模型执行单案并记录每个实际 HTTP 请求。
// 参数 t、prune、docs、unit 为测试、现有剪枝开关、合成材料及名录。
// 返回值 经过记录的请求和完成的案件结果。
func phase2CaptureCase(t *testing.T, prune bool, docs []Document, unit Unit) ([]phase2ObservedRequest, BatchResult) {
	t.Helper()
	var mu sync.Mutex
	var observed []phase2ObservedRequest
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		raw, err := io.ReadAll(req.Body)
		if err != nil {
			t.Error(err)
			w.WriteHeader(400)
			return
		}
		request, err := parsePhase2TestRequest(raw)
		if err != nil {
			t.Error(err)
			w.WriteHeader(400)
			return
		}
		mu.Lock()
		observed = append(observed, request)
		mu.Unlock()
		writeScopedFixture(w, request.Rules, request.Compare)
	}))
	defer server.Close()
	config := defaultDeepSeekConfig()
	config.GlobalModelConcurrency, config.CaseModelConcurrency = 2, 2
	config.PruneLocalRules = prune
	model := newDeepSeek(config, "local-fixture")
	model.endpoint = server.URL
	batch, err := model.AssessBatch(t.Context(), docs, unit, nil)
	if err != nil || len(batch.Checks) != len(Rules()) {
		t.Fatalf("prune=%t 批次未交付全量规则结果，规则数 %d，错误 %v", prune, len(batch.Checks), err)
	}
	mu.Lock()
	defer mu.Unlock()
	return slices.Clone(observed), batch
}

// parsePhase2TestRequest 用途 还原回环模型真正收到的文字和规则。
// 参数 raw 为 HTTP 请求原始 JSON。
// 返回值 待审动作、全部消息的 Unicode 字符数和编组用正文。
func parsePhase2TestRequest(raw []byte) (phase2ObservedRequest, error) {
	var wire struct {
		Messages []struct{ Content json.RawMessage }
	}
	if err := json.Unmarshal(raw, &wire); err != nil {
		return phase2ObservedRequest{}, err
	}
	var out phase2ObservedRequest
	for _, message := range wire.Messages {
		var plain string
		if json.Unmarshal(message.Content, &plain) != nil {
			var parts []aiContent
			if err := json.Unmarshal(message.Content, &parts); err != nil {
				return out, err
			}
			for _, part := range parts {
				if part.Type == "text" {
					plain += part.Text
				}
			}
		}
		out.Characters += utf8.RuneCountInString(plain)
		out.Text += plain
		var payload struct {
			Rules         []Rule
			PendingChecks []ModelPendingCheck
			Stage         string
		}
		if json.Unmarshal([]byte(plain), &payload) == nil && len(payload.Rules) != 0 {
			out.Rules, out.PendingChecks = payload.Rules, payload.PendingChecks
			out.Compare = payload.Stage == "cross_check"
		}
	}
	return out, nil
}

// TestAuditRefactorPhase2BoardStates 用途 验证只有 NEED_AI 可进入模型待审清单，且物理范围独立。
// 参数 t 为测试上下文。
// 返回值 无。已核、缺陷和待核三种本地状态有任何一项发往模型时失败。
func TestAuditRefactorPhase2BoardStates(t *testing.T) {
	ref := Evidence{AttachmentID: "form", FileName: "合成.docx", Location: "第 2 段", Quote: "012345"}
	entries := []AuditSubcheck{
		{RuleID: UnitInformationRuleID, Key: "district_code", ScopeKey: "a-same-prefix-cleared", Status: "checked", Evidence: []Evidence{ref}},
		{RuleID: UnitInformationRuleID, Key: "district_code", ScopeKey: "a-same-prefix-defect", Status: "issue_found", Evidence: []Evidence{ref}},
		{RuleID: UnitInformationRuleID, Key: "district_code", ScopeKey: "a-same-prefix-pending", Status: "insufficient_evidence", Evidence: []Evidence{ref}},
		{RuleID: "business_description", Key: reportSubsystemRowField, ScopeKey: "report-row", Status: "insufficient_evidence", Evidence: []Evidence{ref}},
	}
	board := newCheckpointBoard(entries, nil)
	for i, want := range []checkpointState{checkpointCleared, checkpointDefect, checkpointPending, checkpointNeedAI} {
		if got := board.entries[phase2CheckpointInstance(entries[i])]; got != want {
			t.Errorf("第 %d 个物理回执的状态 %s，期望 %s", i, got, want)
		}
	}
	d := DeepSeek{board: board, auditSubcheckPlan: entries}
	requests := d.pendingAuditChecks([]preparedSource{
		{Prompt: promptSource{ID: "S1", Category: form, Text: ref.Quote}, Ref: ref},
	}, []Rule{{ID: UnitInformationRuleID}, {ID: "business_description"}}, pendingIndependent, nil, nil)
	var fields []string
	for _, check := range requests {
		if check.Field != "" {
			fields = append(fields, check.Field)
		}
	}
	if !slices.Equal(fields, []string{reportSubsystemRowField}) {
		t.Fatalf("模型字段队列实际为 %v", fields)
	}
}

// TestAuditRefactorPhase2CodeReceipts 用途 验证明确实填的信用代码格式和独立等级矩阵缺陷本地发布。
// 参数 t 为带版面坐标的合成材料测试上下文。
// 返回值 无。任一本地判定缺少实际原件定位时失败。
func TestAuditRefactorPhase2CodeReceipts(t *testing.T) {
	tables := inventoryFixtureTables("第二级")
	tables[0].rows = append(tables[0].rows, []string{"02 统一社会信用代码", "INVALID8"})
	original := inventoryWordFixture(t, "", tables)
	reportDoc := goldenReport("26001", "合成甲系统", "第二级", "第四级", true)
	docs := []Document{original, reportDoc}
	unit := Unit{Name: "合成备案单位", Code: "91330100T0XYNTHA2Q"}
	plan := phase2LocalPlan(docs, PlanAuditSubchecks(docs, unit))
	for _, id := range []string{unitCreditField, "service_matrix"} {
		if !slices.ContainsFunc(plan, func(check AuditSubcheck) bool {
			return check.Key == id && check.Status == "issue_found" && len(check.Evidence) > 0 && check.Evidence[0].Location != ""
		}) {
			t.Errorf("缺少带原件位置的本地缺陷 %s，矩阵计划=%+v，对象归属=%t", id, planLocalReportMatrices(reportDoc), unambiguousMatrixDocument(reportDoc))
		}
	}
	if !slices.ContainsFunc(plan, func(check AuditSubcheck) bool {
		return check.Key == unitCreditField && strings.Contains(check.Message, "名录不一致") &&
			strings.Contains(check.Message, "18 位")
	}) {
		t.Error("格式缺陷和名录不一致应在同一字段回执中保留")
	}
}

// TestAuditRefactorPhase2ReplyScope 用途 验证现代路径拒绝整表职责且保留独立发现。
// 参数 t 为含有效字段和越权整表字段的合成回包测试。
// 返回值 无。只保留实际可审核的独立发现。
func TestAuditRefactorPhase2ReplyScope(t *testing.T) {
	item := aiItem{RuleID: "business_description", Status: "fail", Message: "表六缺整表",
		Findings: []aiFinding{
			{Kind: "defect", Field: "filing_table_6_count", Text: "模型猜测缺整表"},
			{Kind: "defect", Field: "report_interconnection", Text: "业务原文前后描述冲突"},
		}}
	index := map[string]preparedSource{"S1": {checkpointScoped: true}}
	result := scopeFilingTableReply(item, index)
	if result.Status != "fail" || len(result.Findings) != 1 ||
		result.Findings[0].Field != "report_interconnection" || strings.Contains(result.Message, "整表") {
		t.Fatalf("未保留独立发现或仍保留整表推断 %#v", result)
	}
}
