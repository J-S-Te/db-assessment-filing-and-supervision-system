package filingaudit

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
)

type windowLedgerTestResult struct {
	WindowLedger []struct {
		WindowID          string
		MainContextDigest string
		RelationsDigest   string
		Obligations       []struct {
			RuleID      string
			SubcheckID  string
			Planned     bool
			ContextSent bool
			Parsed      bool
			Verified    bool
			Outcome     string
		}
	}
}

// TestWindowLedgerTracksActualContextAndVerifiedResult 用途 以实际请求和返回区分窗口计划、发出、解析和取证。
// 参数 t 为包含真证据、错引文、重复与省略规则的回环测试。
// 返回值 无。
func TestWindowLedgerTracksActualContextAndVerifiedResult(t *testing.T) {
	doc, meta := windowGroupResumeMaterial()
	store := memoryReviewCheckpoints{results: make(map[string]BatchResult)}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			Messages []struct{ Content json.RawMessage }
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil || len(request.Messages) < 2 {
			t.Errorf("窗口请求读取失败：%v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		payload := readWindowCoverageFixture(t, request.Messages[1].Content)
		if payload.Window == nil || len(payload.Window.TableContext) != 2 ||
			len(payload.Sources) != 3 || payload.Sources[0].Text != "承载业务：电子档案管理" {
			t.Error("分组和纠错请求都应发送同一原文与表头")
		}
		var items []aiItem
		for _, rule := range payload.Rules {
			item := aiItem{RuleID: rule.ID, Status: "manual", Message: "当前材料对应字段需人工确认"}
			switch rule.ID {
			case "business_description":
				item.Status = "pass"
				item.Evidence = []aiCitation{{SourceID: payload.Sources[0].ID, Quote: "电子档案管理"}}
			case "object_number":
				item.Status = "fail"
				item.Evidence = []aiCitation{{SourceID: payload.Sources[0].ID, Quote: "另一个窗口的证据"}}
			case "classification_date":
				continue
			case "responsible_person":
				items = append(items, item)
			}
			items = append(items, item)
		}
		body, _ := json.Marshal(map[string]any{"items": items})
		_, _ = fmt.Fprintf(w, `{"choices":[{"finish_reason":"stop","message":{"content":%q}}]}`, body)
	}))
	defer server.Close()
	model := newDeepSeek(defaultDeepSeekConfig(), "fixture-key")
	model.endpoint = server.URL
	batch, incomplete, _ := model.assessDocumentWindow(t.Context(), doc, doc.Lines, meta, Unit{}, store, nil)
	if !incomplete || !slices.ContainsFunc(batch.Checks, windowBusinessResultHasEvidence) {
		t.Fatalf("漏项时应保留原先已经核验的独立结论：%+v", batch.Checks)
	}
	data, err := json.Marshal(batch)
	if err != nil {
		t.Fatal(err)
	}
	var decoded windowLedgerTestResult
	if err := json.Unmarshal(data, &decoded); err != nil || len(decoded.WindowLedger) != 1 {
		t.Fatalf("应登记一个窗口的覆盖台账：%+v，%v", decoded, err)
	}
	ledger := decoded.WindowLedger[0]
	if len(ledger.WindowID) != 64 || len(ledger.MainContextDigest) != 64 || len(ledger.RelationsDigest) != 64 ||
		len(ledger.Obligations) != len(documentRules(doc.Kind)) {
		t.Fatalf("应独立记录原文与共同阅读关系的摘要及规则：%+v", ledger)
	}
	for _, obligation := range ledger.Obligations {
		if !obligation.Planned || !obligation.ContextSent {
			t.Errorf("%s 已在实际请求中携带完整原文和表头：%+v", obligation.RuleID, obligation)
		}
		switch obligation.RuleID {
		case "business_description":
			if !obligation.Parsed || !obligation.Verified || obligation.Outcome != "pass" {
				t.Errorf("证据已核验但覆盖状态不正确：%+v", obligation)
			}
		case "object_number":
			if !obligation.Parsed || obligation.Verified {
				t.Errorf("他处引文不应当作本窗口证据：%+v", obligation)
			}
		case "classification_date", "responsible_person":
			if obligation.Parsed || obligation.Verified {
				t.Errorf("重复、遗漏的审核项不得视为已解析或已核验：%+v", obligation)
			}
		default:
			if !obligation.Parsed || !obligation.Verified || obligation.Outcome != "business_pending" {
				t.Errorf("有效业务待核与技术漏项应分开：%+v", obligation)
			}
		}
	}
	redacted, err := json.Marshal(ledger)
	if err != nil || strings.Contains(string(redacted), doc.FileName) ||
		strings.Contains(string(redacted), "电子档案管理") || strings.Contains(string(redacted), "填报值") {
		t.Fatalf("窗口台账只允许持久化范围和语境的摘要：%s，%v", redacted, err)
	}
}

// TestWindowOutputTrialPreservesCompleteContext 用途 验证完整新格式窗口启用试验时只增加首发额度。
// 参数 t 为两路预算对照的本地 HTTP 测试上下文。
// 返回值 无。
func TestWindowOutputTrialPreservesCompleteContext(t *testing.T) {
	for _, scenario := range []struct {
		name, extension string
		trial           bool
		heavyBudget     int
	}{
		{"默认分组", ".docx", false, 24576},
		{"预算试验", ".docx", true, 28672},
		{"旧版原件保守路线", ".doc", true, 24576},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			doc, meta := windowGroupResumeMaterial()
			doc.FileName = "合成备案表" + scenario.extension
			server := newWindowGroupResumeServer(t, doc, meta, func(payload windowCoverageFixture) int {
				if slices.ContainsFunc(payload.Rules, func(rule Rule) bool { return rule.ID == "business_description" }) {
					return scenario.heavyBudget
				}
				return 20480
			}, writeWindowCoverageFixture)
			defer server.Close()
			config := defaultDeepSeekConfig()
			config.TrialWindowOutputBudget = scenario.trial
			model := newDeepSeek(config, "fixture-key")
			model.endpoint = server.URL
			result, partial, err := model.assessDocumentWindow(t.Context(), doc, doc.Lines, meta, Unit{}, nil, nil)
			if partial || err != nil || !slices.ContainsFunc(result.Checks, windowBusinessResultHasEvidence) {
				t.Fatalf("现有证据与规则结果应保留：%+v，%t，%v", result.Checks, partial, err)
			}
		})
	}
}

// TestWindowLedgerRetainsPlannedUnsentWindows 用途 验证任务中断时仍保留后续长文窗口及其应审范围。
// 参数 t 为在第一窗口派发前取消的任务测试上下文。
// 返回值 无。
func TestWindowLedgerRetainsPlannedUnsentWindows(t *testing.T) {
	doc := Document{AttachmentID: "synthetic", FileName: "回环.docx", Kind: report}
	for i := range 45 {
		doc.Lines = append(doc.Lines, Line{Location: fmt.Sprintf("第 %d 段", i+1),
			Text: strings.Repeat("档案内容", 90)})
	}
	batch := BatchResult{Materials: []MaterialReview{{AttachmentID: doc.AttachmentID}}}
	abort := errors.New("测试中断")
	model := newDeepSeek(defaultDeepSeekConfig(), "fixture-key")
	file := reviewedDocument{doc: doc, checks: []Result{{RuleID: "business_description", Status: "manual", Message: "暂待核验"}}}
	err := model.reviewFileWindows(t.Context(), &file, 0, Unit{},
		func(string, []MaterialReview, int) error { return abort }, &batch, nil)
	if !errors.Is(err, abort) || len(batch.WindowLedger) < 2 || batch.Coverage.Status != "partial" {
		t.Fatalf("任务中断仍须保留每个未发窗口的计划和覆盖缺口：%d、%+v、%v",
			len(batch.WindowLedger), batch.Coverage, err)
	}
	for _, window := range batch.WindowLedger {
		for _, item := range window.Obligations {
			if !item.Planned || item.ContextSent || item.Parsed || item.Verified || item.SentAttempts != 0 {
				t.Errorf("未发窗口只能具有计划状态：%+v", item)
			}
		}
	}
}

// TestWindowGradeMatrixNeedsItsOwnReceipt 用途 验证原文同窗的矩阵实际选择必须独立回执，不能靠父项通过补齐。
// 参数 t 为报告矩阵三处真实选择和回环模型测试上下文。
// 返回值 无。
func TestWindowGradeMatrixNeedsItsOwnReceipt(t *testing.T) {
	doc := auditFixture(report, "合成定级报告.docx", "合法权益", "严重损害", "第二级")
	for index, position := range [][2]int{{0, 2}, {2, 0}, {2, 2}} {
		line := &doc.Lines[index]
		line.Location = fmt.Sprintf("表一位置%d", index+1)
		line.Matrix = &matrixCell{Table: 1, X: position[0], Y: position[1],
			ActualText: line.Text, DirectFill: "FF0000", physicalTable: 1}
	}
	meta := reviewWindow{Number: 1, Total: 1, First: doc.Lines[0].Location, Last: doc.Lines[2].Location}
	for _, scenario := range []struct {
		name, receipt string
		verified      bool
		priorSources  bool
	}{
		{"省略矩阵回执", "", false, false},
		{"只引用交叉格", "single", false, false},
		{"带有未知子项", "unknown", false, false},
		{"行列和交叉格均可核验", "complete", true, false},
		{"旧表逐段引用不能替代子项", "complete", true, true},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var request struct {
					Messages []struct{ Content json.RawMessage }
				}
				if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
					t.Error(err)
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				var parts []aiContent
				if err := json.Unmarshal(request.Messages[1].Content, &parts); err != nil || len(parts) != 1 {
					t.Errorf("窗口消息无效：%v", err)
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				var payload struct {
					windowCoverageFixture
					GradeObligations []gradeObligation
				}
				_ = json.Unmarshal([]byte(parts[0].Text), &payload)
				var items []aiItem
				var receipts []gradeObligationReceipt
				for _, rule := range payload.Rules {
					item := aiItem{RuleID: rule.ID, Status: "manual", Message: "同窗依据不足，其他问题待核"}
					if rule.ID == "protection_level" {
						item.Status, item.Message = "pass", "父规则有明确文字证据"
						for _, source := range payload.Sources {
							if source.Text == "第二级" {
								item.Evidence = []aiCitation{{SourceID: source.ID, Quote: source.Text}}
								break
							}
						}
						if len(payload.GradeObligations) != 1 || payload.GradeObligations[0].ID != "business_matrix" {
							t.Error("该窗口必须明确发送矩阵子项义务")
						}
						if scenario.receipt != "" {
							receipt := gradeObligationReceipt{ID: "business_matrix", Status: "checked", Message: "已逐处核对矩阵"}
							for _, source := range payload.Sources {
								if source.Matrix != nil && (scenario.receipt != "single" || source.Text == "第二级") {
									receipt.Evidence = append(receipt.Evidence, aiCitation{SourceID: source.ID, Quote: source.Text})
								}
							}
							receipts = append(receipts, receipt)
							if scenario.receipt == "unknown" {
								receipts = append(receipts, gradeObligationReceipt{ID: "unplanned_matrix",
									Status: "checked", Message: "组外子项"})
							}
						}
					}
					items = append(items, item)
				}
				body, _ := json.Marshal(map[string]any{"items": items, "gradeReceipts": receipts})
				_, _ = fmt.Fprintf(w, `{"choices":[{"finish_reason":"stop","message":{"content":%q}}]}`, body)
			}))
			defer server.Close()
			model := newDeepSeek(defaultDeepSeekConfig(), "fixture-key")
			model.endpoint = server.URL
			coverage := make(documentWindowCoverage)
			if scenario.priorSources {
				sources, _ := prepareAISources(doc)
				for _, source := range sources {
					coverage[source.windowCoverageKey()] = []string{"protection_level"}
				}
			}
			result, incomplete, err := model.assessDocumentWindow(t.Context(), doc, doc.Lines, meta, Unit{}, nil, coverage)
			if err != nil || incomplete == scenario.verified {
				t.Fatalf("矩阵子项完成状态不正确：未完 %t，错误 %v", incomplete, err)
			}
			if !scenario.verified && slices.ContainsFunc(result.Checks, func(check Result) bool {
				return check.RuleID == "protection_level" && check.Status == "pass"
			}) {
				t.Error("原窗口缺少矩阵子项时，父规则不能作为通过发布")
			}
			body, _ := json.Marshal(result)
			var decoded windowLedgerTestResult
			_ = json.Unmarshal(body, &decoded)
			if len(decoded.WindowLedger) != 1 {
				t.Fatal("矩阵父规则和子项缺少窗口回执")
			}
			entries := decoded.WindowLedger[0].Obligations
			if !slices.ContainsFunc(entries, func(entry struct {
				RuleID      string
				SubcheckID  string
				Planned     bool
				ContextSent bool
				Parsed      bool
				Verified    bool
				Outcome     string
			}) bool {
				return entry.RuleID == "protection_level" && entry.SubcheckID == "business_matrix" &&
					entry.Planned && entry.ContextSent && entry.Parsed == (scenario.receipt != "") &&
					entry.Verified == scenario.verified
			}) {
				t.Errorf("矩阵独立子项回执不正确：%+v", entries)
			}
		})
	}
}

type interruptedWindowCheckpoint struct {
	ReviewCheckpoints
	groupKey string
	stop     bool
}

// Save 用途 模拟已有单项进度后无法写入外层半组检查点。
// 参数 ctx、key、result 为任务上下文、拟保存的键及实际审核结论。
// 返回值 外层半组写入中断，其他保存继续调用原有存储。
func (store interruptedWindowCheckpoint) Save(ctx context.Context, key string, result BatchResult) error {
	if store.stop && key == store.groupKey && len(result.Checks) != 0 {
		return ErrReviewCheckpoint
	}
	return store.ReviewCheckpoints.Save(ctx, key, result)
}

// TestNarrowWindowResumesWithCheckpointCoverage 用途 验证预算转单项后只补漏项并恢复已有覆盖回执。
// 参数 t 为回环模型、预算拒绝和半组保存中断的测试上下文。
// 返回值 无。
func TestNarrowWindowResumesWithCheckpointCoverage(t *testing.T) {
	doc, meta := windowGroupResumeMaterial()
	model := newDeepSeek(defaultDeepSeekConfig(), "fixture-key")
	var modelCalls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		modelCalls.Add(1)
		wire, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		payload, ok := windowLedgerWirePayload(wire)
		if !ok || len(payload.Rules) != 1 {
			t.Error("预算收窄后应实际发出单项请求")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		writeWindowCoverageFixture(w, windowCoverageFixture{Rules: payload.Rules, Sources: payload.Sources, Window: payload.Window})
	}))
	defer server.Close()
	model.endpoint = server.URL
	rules := documentRules(doc.Kind)
	pending := rules[:2]
	const scope = "synthetic-narrowed-window"
	group := ruleGroup{id: "document-window"}
	for _, rule := range rules[:(len(rules)+1)/2] {
		group.rules = append(group.rules, rule.ID)
	}
	groupKey, err := ruleGroupCheckpointKey(scope, group)
	if err != nil {
		t.Fatal(err)
	}
	store := memoryReviewCheckpoints{results: make(map[string]BatchResult)}
	run := func(firstClaim bool) (documentWindowPlan, BatchResult, error) {
		plan, err := model.planDocumentWindow(t.Context(), doc, doc.Lines, meta, Unit{}, nil)
		if err != nil {
			t.Fatal(err)
		}
		scoped, err := newWindowLedgerTracker(plan.tracker.coverage.MaterialDigest, doc.Lines,
			plan.sources, plan.meta, Unit{}, pending, nil, false)
		if err != nil {
			t.Fatal(err)
		}
		plan.tracker = scoped
		simulated := interruptedWindowCheckpoint{ReviewCheckpoints: store, groupKey: groupKey, stop: firstClaim}
		result, reviewErr := model.reviewWindowRuleGroups(t.Context(), scope, rules, pending, simulated, scoped,
			func(ctx context.Context, selected []Rule, _ bool) ([]Result, error) {
				if len(selected) > 1 || firstClaim && selected[0].ID == pending[1].ID {
					return nil, ErrModelTokenBudget
				}
				wire, err := model.requestBodyWithWindowPlan(plan, Unit{}, doc.Kind, plan.meta, selected)
				if err != nil {
					return nil, err
				}
				ctx = withWindowLedgerRequest(ctx, scoped, selected, nil,
					model.pendingAuditChecks(plan.sources, selected, pendingIndependent, nil, nil))
				return model.completeScopedReview(ctx, ReviewingMaterials, wire, plan.sources, selected, simulated)
			})
		return plan, result, reviewErr
	}
	if _, _, err := run(true); !errors.Is(err, ErrReviewCheckpoint) || modelCalls.Load() != 1 {
		t.Fatalf("首轮应有一个成功单项，外层检查点未落库：调用 %d，错误 %v", modelCalls.Load(), err)
	}
	saved, err := json.Marshal(store.results)
	if err != nil {
		t.Fatal(err)
	}
	store.results = nil
	if err := json.Unmarshal(saved, &store.results); err != nil {
		t.Fatal(err)
	}
	plan, resumed, err := run(false)
	if err != nil || !reusableRuleChecks(resumed.Checks, pending) || modelCalls.Load() != 2 {
		t.Fatalf("续领只应发出漏项：调用 %d，结果 %+v，错误 %v", modelCalls.Load(), resumed.Checks, err)
	}
	if entries := plan.tracker.receipts(pending)[0].Obligations; !plan.tracker.complete() || entries[0].LegacyCheckpoint ||
		entries[0].SentAttempts != 1 || !entries[0].ContextSent || !entries[0].Parsed || !entries[0].Verified {
		t.Fatalf("已核单项必须从其检查点恢复真实发出和证据回执：%+v", entries)
	}
}
