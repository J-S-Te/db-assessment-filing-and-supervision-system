package filingaudit

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync/atomic"
	"testing"
)

type reportReuseBudget struct {
	memoryReviewCheckpoints
	remaining atomic.Int32
}

// BeforeRequest 用途 模拟本轮模型预算，验证已核验的报告项可在下一次领取继续使用。
// 参数 ctx 为当前模型调用上下文。
// 返回值 上下文错误或额度耗尽错误。
func (store *reportReuseBudget) BeforeRequest(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if store.remaining.Add(-1) < 0 {
		return ErrModelBatchBudget
	}
	return nil
}

// TestFollowupResumesWithOnlyMissingComparison 用途 验证单件已核、比较缺失的规则可独立续审。
// 参数 t 为回环模型及会耗尽额度的隔离检查点测试上下文。
// 返回值 无。
func TestFollowupResumesWithOnlyMissingComparison(t *testing.T) {
	docs := checkpointDocuments()
	const reportQuote = "数据类型：合成工单记录"
	docs[1].Lines = append(docs[1].Lines, Line{Location: "第 3 段", Text: reportQuote})
	file := reviewedDocument{doc: docs[1]}
	forms := []reviewedDocument{{doc: docs[0]}}
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeReportReuseFixture(t, w, r, calls.Add(1), reportQuote)
	}))
	defer server.Close()

	store := &reportReuseBudget{memoryReviewCheckpoints: memoryReviewCheckpoints{
		results: make(map[string]BatchResult),
	}}
	progress := func(string) error { return nil }
	model := newDeepSeek(defaultDeepSeekConfig(), "fixture-key")
	model.endpoint = server.URL
	store.remaining.Store(1)
	_, err := model.followupDocument(t.Context(), file, forms, Unit{}, store, progress)
	if !errors.Is(err, ErrModelBatchBudget) || calls.Load() != 1 {
		t.Fatalf("首轮应在比较缺失后触发额度停止，实际请求 %d 次，错误 %v", calls.Load(), err)
	}

	model = newDeepSeek(defaultDeepSeekConfig(), "fixture-key")
	model.endpoint = server.URL
	store.remaining.Store(2)
	checks, err := model.followupDocument(t.Context(), file, forms, Unit{}, store, progress)
	if err != nil || len(checks) != len(Rules()) || calls.Load() != 2 {
		t.Fatalf("重新领取后应只补一次缺失比较，检查项 %d，请求 %d，错误 %v", len(checks), calls.Load(), err)
	}
	if !slices.ContainsFunc(checks, func(check Result) bool {
		return check.RuleID == "carried_data" && check.Status == "manual" &&
			slices.ContainsFunc(check.Evidence, func(ref Evidence) bool {
				return ref.AttachmentID == docs[1].AttachmentID && ref.Quote == reportQuote
			})
	}) {
		t.Fatalf("应保留已核验报告原文，同时发布待比对结果：%+v", checks)
	}
}

// writeReportReuseFixture 用途 提供首次少一个比较及恢复时仅返回比较的合成回包。
// 参数 t、w、r 为本地测试请求，call 和 reportQuote 为试次及报告实际引文。
// 返回值 无。
func writeReportReuseFixture(t *testing.T, w http.ResponseWriter, r *http.Request,
	call int32, reportQuote string,
) {
	t.Helper()
	var request completionInput
	if json.NewDecoder(r.Body).Decode(&request) != nil || len(request.Messages) != 4 {
		t.Error("未收到有效跨材料请求")
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	var input struct {
		Rules       []Rule
		Sources     []promptSource
		ServerItems []string
	}
	body, _ := request.Messages[3].Content.(string)
	if json.Unmarshal([]byte(body), &input) != nil {
		t.Error("续审范围不可读")
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	var items []aiItem
	comparisons := unresolvedComparisonFixtures(input.Rules)
	if call == 1 {
		items = make([]aiItem, 0, len(input.Rules))
		for _, rule := range input.Rules {
			item := aiItem{RuleID: rule.ID, Status: "manual", Message: "仅记录本报告待核事项"}
			if rule.ID == "carried_data" {
				citation := assetDataFixtureCitation(t, input.Sources, report, reportQuote)
				item.Status, item.Message = "pass", "报告已写明数据类型"
				item.Evidence = []aiCitation{citation}
			}
			items = append(items, item)
		}
		comparisons = slices.DeleteFunc(comparisons, func(item aiItem) bool { return item.RuleID == "carried_data" })
	} else {
		if len(input.Rules) != 1 || input.Rules[0].ID != "carried_data" ||
			!slices.Equal(input.ServerItems, []string{"carried_data"}) {
			t.Errorf("续审应复用报告并只请求承载数据比较：%+v，%v", input.Rules, input.ServerItems)
		}
		items = []aiItem{}
	}
	payload, _ := json.Marshal(map[string][]aiItem{"items": items, "comparisons": comparisons})
	fmt.Fprintf(w, `{"choices":[{"finish_reason":"stop","message":{"content":%q}}]}`, payload)
}

// TestFollowupCorrectionKeepsVerifiedReportResult 用途 验证同一轮内只需纠正缺失的跨材料比较。
// 参数 t 为单规则的跨材料请求和已有报告真值的回环测试上下文。
// 返回值 无。
func TestFollowupCorrectionKeepsVerifiedReportResult(t *testing.T) {
	docs := checkpointDocuments()
	const quote = "数据类型：合成工单记录"
	docs[1].Lines = append(docs[1].Lines, Line{Location: "第 3 段", Text: quote})
	rules := slices.DeleteFunc(Rules(), func(rule Rule) bool { return rule.ID != "carried_data" })
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeReportReuseFixture(t, w, r, calls.Add(1), quote)
	}))
	defer server.Close()
	model := newDeepSeek(defaultDeepSeekConfig(), "fixture-key")
	model.endpoint = server.URL

	ctx, _, err := loadFollowupReportReuse(t.Context(), nil, "report-reuse-fixture", docs[1])
	if err != nil {
		t.Fatal(err)
	}
	checks, err := model.requestFollowupGroup(ctx, reviewedDocument{doc: docs[1]},
		[]reviewedDocument{{doc: docs[0]}}, Unit{}, nil, ComparingMaterials, nil,
		selectedAuditRuleGroups(rules)[0], rules)
	if err != nil || len(checks) != 1 || !hasAuditProof(checks[0]) || calls.Load() != 2 {
		t.Fatalf("纠错应复用报告依据并只补一次比较：%+v，请求 %d，错误 %v", checks, calls.Load(), err)
	}
}

// TestFollowupReportReuseKeepsVerifiedResultWithRedundantReply 用途 优先使用已经核实的报告原件。
// 参数 t 为模型在定向比较回包中仍附带未核单件结果的测试上下文。
// 返回值 无。
func TestFollowupReportReuseKeepsVerifiedResultWithRedundantReply(t *testing.T) {
	doc := checkpointDocuments()[1]
	ref := doc.evidenceAt("第 1 段", "系统名称：合成系统乙")
	verified := Result{RuleID: SystemInformationRuleID, Status: "pass", Message: "报告系统名称已核对",
		Evidence: []Evidence{ref}}
	rules := slices.DeleteFunc(Rules(), func(rule Rule) bool { return rule.ID != verified.RuleID })
	payload, _ := json.Marshal(map[string][]aiItem{
		"items":       {{RuleID: verified.RuleID, Status: "manual", Message: "未找到报告名称"}},
		"comparisons": {{RuleID: verified.RuleID, Status: "unresolved", Message: "备案表名称仍待核"}},
	})
	checks, err := validateFollowupWithServerResults(t.Context(), payload, nil, true, rules,
		[]Result{verified}, nil)
	if err != nil || len(checks) != 1 || checks[0].Status != "manual" ||
		!slices.Contains(checks[0].Evidence, ref) {
		t.Fatalf("重复报告描述不能让已有报告证据失效：%+v，%v", checks, err)
	}
}

// TestIndependentReportReuseRejectsPendingOrDifferentAttachment 用途 防止待核、图像或其他报告进入比较续审。
// 参数 t 为两份原件与不同来源类型结论的测试上下文。
// 返回值 无。
func TestIndependentReportReuseRejectsPendingOrDifferentAttachment(t *testing.T) {
	doc := checkpointDocuments()[1]
	ref := doc.evidenceAt("第 1 段", "系统名称：合成系统乙")
	for _, tc := range []struct {
		name   string
		result Result
	}{
		{"仍有待核文字", Result{RuleID: "carried_data", Status: "fail", Message: "该栏填写有误，数据来源仍待核实",
			Evidence: []Evidence{ref}}},
		{"属于其他报告", Result{RuleID: "carried_data", Status: "pass", Message: "已核实",
			Evidence: []Evidence{{AttachmentID: "other", Location: "第 1 段", Quote: "承载数据"}}}},
		{"需要视觉事实", Result{RuleID: "assets", Status: "pass", Message: "已核实",
			Evidence: []Evidence{ref}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if reusableIndependentReport(tc.result, doc.materialKey()) {
				t.Fatalf("该结果无资格替代独立报告审核：%+v", tc.result)
			}
		})
	}
}
