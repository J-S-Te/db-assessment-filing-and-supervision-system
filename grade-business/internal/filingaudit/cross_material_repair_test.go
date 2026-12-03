package filingaudit

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// TestMalformedComparisonRepairsOnlyMissingRules 用途 验证条目损坏后下一次只提交缺项。
// 参数 t 为旧版及整件跨材料续审的回环测试上下文。
// 返回值 无。
func TestMalformedComparisonRepairsOnlyMissingRules(t *testing.T) {
	for _, mode := range []string{"整件响应", "分组响应"} {
		t.Run(mode, func(t *testing.T) {
			const good, bad = "object_number", "classification_date"
			var requests atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				raw, err := io.ReadAll(r.Body)
				if err != nil {
					t.Error(err)
					return
				}
				input, _ := readGroupFixture(t, raw)
				call := requests.Add(1)
				if call == 1 {
					if !slices.ContainsFunc(input.Rules, func(rule Rule) bool { return rule.ID == good }) ||
						!slices.ContainsFunc(input.Rules, func(rule Rule) bool { return rule.ID == bad }) {
						t.Errorf("首轮应同时验证两个规则：%+v", input.Rules)
					}
					writeMalformedComparison(t, w, input.Rules, bad)
					return
				}
				if call == 2 && (len(input.Rules) != 1 || input.Rules[0].ID != bad) {
					t.Errorf("第一次补审应只提交日期规则，实际规则项数 %d", len(input.Rules))
				}
				writeScopedFixture(w, input.Rules, true)
			}))
			t.Cleanup(server.Close)
			model := newDeepSeek(defaultDeepSeekConfig(), "fixture-key")
			model.endpoint = server.URL
			docs := checkpointDocuments()[:2]
			if mode == "分组响应" {
				docs[1].FileName = "合成定级报告.doc"
			}
			file, forms := reviewedDocument{doc: docs[1]}, []reviewedDocument{{doc: docs[0]}}
			store := comparisonRepairCheckpoint{
				memoryReviewCheckpoints: memoryReviewCheckpoints{results: make(map[string]BatchResult)},
				before: func(results map[string]BatchResult) {
					if requests.Load() != 1 {
						return
					}
					for _, batch := range results {
						if slices.ContainsFunc(batch.Checks, func(check Result) bool { return check.RuleID == good }) &&
							!slices.ContainsFunc(batch.Checks, func(check Result) bool { return check.RuleID == bad }) {
							return
						}
					}
					t.Error("补审发出前应已保存首次验证的配对")
				},
			}
			checks, err := model.followupDocument(t.Context(), file, forms, Unit{}, store,
				func(string) error { return nil })
			if err != nil || len(checks) != len(Rules()) || requests.Load() < 2 {
				t.Fatalf("补审后应保留整批配对，实际请求 %d 次、结论 %+v，错误 %v", requests.Load(), checks, err)
			}
			if index := slices.IndexFunc(checks, func(check Result) bool { return check.RuleID == good }); index < 0 ||
				!strings.Contains(checks[index].Message, "首次配对的独立结论") {
				t.Fatalf("首次已验证配对没有保留：%+v", checks)
			}
		})
	}
}

type comparisonRepairCheckpoint struct {
	memoryReviewCheckpoints
	before func(map[string]BatchResult)
}

// BeforeRequest 用途 在下一次请求发出前观察真实审核保存的检查点。
// 参数 ctx 为本轮模型调用的上下文。
// 返回值 上下文取消错误，否则为空。
func (store comparisonRepairCheckpoint) BeforeRequest(ctx context.Context) error {
	store.before(store.results)
	return store.memoryReviewCheckpoints.BeforeRequest(ctx)
}

// writeMalformedComparison 用途 在合法顶层 JSON 中只破坏一条比较的引文类型。
// 参数 t、w、rules、bad 为测试、响应、本轮规则及应触发补审的规则标识。
// 返回值 无。
func writeMalformedComparison(t *testing.T, w http.ResponseWriter, rules []Rule, bad string) {
	t.Helper()
	var items []aiItem
	var comparisons []any
	for _, rule := range rules {
		items = append(items, aiItem{RuleID: rule.ID, Status: "manual", Message: "报告字段需单件复核"})
		if rule.ID == bad {
			comparisons = append(comparisons, map[string]string{
				"ruleId": rule.ID, "status": "unresolved", "message": "日期仍需核查", "evidence": "无效格式",
			})
			continue
		}
		comparisons = append(comparisons, aiItem{
			RuleID: rule.ID, Status: "unresolved", Message: "首次配对的独立结论：双方缺少对应实填字段",
		})
	}
	body, err := json.Marshal(map[string]any{"items": items, "comparisons": comparisons})
	if err != nil {
		t.Fatal(err)
	}
	_, _ = fmt.Fprintf(w, `{"choices":[{"finish_reason":"stop","message":{"content":%q}}]}`, body)
}

// TestDateComparisonUsesSameKnownObjectAndFilledField 用途 验证日期比对确有同一对象和同一实填字段。
// 参数 t 为双方合成原件、原文引文和模型判断的测试上下文。
// 返回值 无。
func TestDateComparisonUsesSameKnownObjectAndFilledField(t *testing.T) {
	const object = "定级对象名称：合成系统甲"
	for _, tc := range []struct {
		name, firstObject, secondObject, firstDate, secondDate, claim, want string
	}{
		{"同一对象同一天", object, object, "定级时间：2025年3月5日", "定级日期：2025-03-05", "match", "pass"},
		{"同一对象不同天", object, object, "定级时间：2025年3月5日", "定级日期：2025-03-08", "conflict", "fail"},
		{"按实际对象编号关联", "对象编号：250001", "定级对象编号：250001",
			"定级时间：2025年3月5日", "定级日期：2025-03-08", "conflict", "fail"},
		{"同一天不能报冲突", object, object, "定级时间：2025年3月5日", "定级日期：2025-03-05", "conflict", "manual"},
		{"不同天不能判一致", object, object, "定级时间：2025年3月5日", "定级日期：2025-03-08", "match", "manual"},
		{"不同时间口径", object, object, "投入运行日期：2025-03-05", "定级日期：2025-03-05", "match", "manual"},
		{"不同对象", object, "定级对象名称：合成系统乙", "定级时间：2025年3月5日", "定级日期：2025-03-08", "conflict", "manual"},
		{"对象无法关联", object, "报告章节概览", "定级时间：2025年3月5日", "定级日期：2025-03-08", "conflict", "manual"},
		{"示例与实填", object, object, "定级时间：2025年3月5日", "填写示例：定级时间：2025-03-08", "conflict", "manual"},
		{"无效公历日期", object, object, "定级时间：2025年2月28日", "定级日期：2025-02-30", "conflict", "manual"},
		{"无日期日份", object, object, "定级时间：2025年3月5日", "定级日期：2025-03", "conflict", "manual"},
		{"报告落款不可作投运", object, object, "投入运行日期：2025-03-05", "报告落款：2025-03-08", "conflict", "manual"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			first := auditFixture(form, "日期备案表.docx", tc.firstObject, tc.firstDate)
			second := auditFixture(report, "日期报告.docx", tc.secondObject, tc.secondDate)
			left, right := aiSource(1, first, first.Lines[1].Location), aiSource(2, second, second.Lines[1].Location)
			left.Prompt.Text, right.Prompt.Text = tc.firstDate, tc.secondDate
			item := aiItem{RuleID: "classification_date", Status: tc.claim, Message: "模型自行声称是 1901 年",
				Evidence: []aiCitation{{left.Prompt.ID, tc.firstDate}, {right.Prompt.ID, tc.secondDate}}}
			check, err := checkedComparison(item, map[string]preparedSource{left.Prompt.ID: left, right.Prompt.ID: right})
			if err != nil || check.Status != tc.want || check.CrossMaterial != (tc.want == "fail") {
				t.Fatalf("预期 %s，实际 %+v，错误 %v", tc.want, check, err)
			}
			if tc.want != "manual" && (strings.Contains(check.Message, "1901") || len(check.Evidence) != 2 ||
				check.Evidence[0].Quote != tc.firstDate || check.Evidence[0].Location != first.Lines[1].Location ||
				check.Evidence[1].Quote != tc.secondDate || check.Evidence[1].Location != second.Lines[1].Location) {
				t.Fatalf("日期结论必须使用核实的实际值和原件位置：%+v", check)
			}
		})
	}
}

// TestLocalDateComparisonRequiresBothObjectsAndOneValuePerField 用途 验证本地兜底不会凭未知范围或歧义日期报冲突。
// 参数 t 为两份合成原件的测试上下文。
// 返回值 无。
func TestLocalDateComparisonRequiresBothObjectsAndOneValuePerField(t *testing.T) {
	const object = "定级对象名称：合成发布系统"
	first := auditFixture(form, "备案表.docx", object, "定级时间：2025-03-05",
		"填表日期：2025-03-05", "投入运行日期：2025-02-03")
	for _, tc := range []struct {
		name, want string
		lines      []string
	}{
		{"唯一值可比较", "fail", []string{object, "定级时间：2025-03-08"}},
		{"报告对象未知", "manual", []string{"定级时间：2025-03-08"}},
		{"报告同字段多个值", "manual", []string{object, "定级时间：2025-03-08", "定级日期：2025-03-09"}},
		{"真实日期缺少日份", "manual", []string{object, "定级时间：2025-03"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			second := auditFixture(report, "报告.docx", tc.lines...)
			results := Evaluate([]Document{first, second}, Unit{}, time.Now())
			if result := filingRuleResult(t, results, "classification_date"); result.RuleID != "classification_date" || result.Status != tc.want {
				t.Fatalf("本地日期核对预期 %s，实际 %+v", tc.want, result)
			}
		})
	}
}

// TestDateComparisonOnlyRefocusesWithNewOriginalEvidence 用途 验证语义不足时仅补查确有新增实填证据的日期。
// 参数 t 为日期来源、回环模型和续审范围的测试上下文。
// 返回值 无。
func TestDateComparisonOnlyRefocusesWithNewOriginalEvidence(t *testing.T) {
	for _, tc := range []struct {
		name, reportQuote, wantStatus string
		calls                         int32
	}{
		{"聚焦找到新原文", "投入运行日期：2025-02-08", "fail", 2},
		{"缺少同口径原文", "报告落款：2025-02-08", "manual", 1},
		{"聚焦后仍未引用实填", "投入运行日期：2025-02-08", "manual", 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const object = "定级对象名称：合成日期系统"
			const firstDate = "投入运行日期 2025-02-05"
			const formFilled = "填表日期：2025-03-05"
			formDoc := auditFixture(form, "日期备案表.docx", object, firstDate, formFilled)
			reportDoc := auditFixture(report, "日期报告.docx", object, tc.reportQuote)
			var calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				raw, err := io.ReadAll(r.Body)
				if err != nil {
					t.Error(err)
					return
				}
				input, _ := readGroupFixture(t, raw)
				call := calls.Add(1)
				var items []aiItem
				comparisons := unresolvedComparisonFixtures(input.Rules)
				for _, rule := range input.Rules {
					items = append(items, aiItem{RuleID: rule.ID, Status: "manual", Message: "本件其他日期问题仍待查"})
				}
				lookup := func(kind, quote string) aiCitation {
					for _, source := range input.Sources {
						if source.Category == kind && source.Text == quote {
							return aiCitation{source.ID, quote}
						}
					}
					return aiCitation{}
				}
				first := lookup(form, firstDate)
				if call == 1 && first.SourceID != "" {
					t.Errorf("应从本轮未提交的备案表文字重新找到日期，实际有 %+v", first)
				}
				if call > 1 && (len(input.Rules) != 1 || input.Rules[0].ID != "classification_date" ||
					first.SourceID == "") {
					t.Errorf("补查应只有日期规则和新增原文，实际有 %d 项规则、引文 %+v", len(input.Rules), first)
				}
				if tc.wantStatus == "manual" || call == 1 {
					first = lookup(form, formFilled)
				}
				for i, comparison := range comparisons {
					if comparison.RuleID == "classification_date" {
						comparisons[i] = aiItem{RuleID: comparison.RuleID, Status: "conflict",
							Message: "两个日期不一致", Evidence: []aiCitation{first, lookup(report, tc.reportQuote)}}
					}
				}
				body, err := json.Marshal(map[string][]aiItem{"items": items, "comparisons": comparisons})
				if err != nil {
					t.Error(err)
					return
				}
				_, _ = fmt.Fprintf(w, `{"choices":[{"finish_reason":"stop","message":{"content":%q}}]}`, body)
			}))
			t.Cleanup(server.Close)
			model := newDeepSeek(defaultDeepSeekConfig(), "fixture-key")
			model.endpoint = server.URL
			file, forms := reviewedDocument{doc: reportDoc}, []reviewedDocument{{doc: formDoc}}
			got, err := model.followupDocument(t.Context(), file, forms, Unit{}, nil, func(string) error { return nil })
			resultIndex := slices.IndexFunc(got, func(check Result) bool { return check.RuleID == "classification_date" })
			if err != nil || resultIndex < 0 || calls.Load() != tc.calls {
				t.Fatalf("预期 %d 次请求及日期结论，实际 %d 次、结论数 %d，错误 %v", tc.calls, calls.Load(), len(got), err)
			}
			result := got[resultIndex]
			if result.Status != tc.wantStatus || result.CrossMaterial != (tc.wantStatus == "fail") {
				t.Fatalf("日期复核状态不正确：%+v", result)
			}
		})
	}
}

// TestDateComparisonDoesNotSynthesizeAdjacentQuotes 用途 验证分栏只接受实填格原文且禁止跨表格行取值。
// 参数 t 为带真实段落标记的合成日期原件测试上下文。
// 返回值 无。
func TestDateComparisonDoesNotSynthesizeAdjacentQuotes(t *testing.T) {
	const name = "定级对象名称：合成发布系统"
	for _, sameRow := range []bool{true, false} {
		left := auditFixture(form, "备案表.docx", name, "04 定级时间", "2025-03-05")
		left.Lines[1].Location, left.Lines[2].Location = "表三第 4 行第 1 列", "实填日期格"
		left.Lines[1].Structure = &wordLocation{Table: 3, Row: 4, Column: 1}
		left.Lines[2].Structure = &wordLocation{Table: 3, Row: 5, Column: 2}
		if sameRow {
			left.Lines[2].Structure.Row = 4
		}
		right := auditFixture(report, "报告.docx", name, "定级日期：2025-03-08")
		l := aiSource(1, left, left.Lines[2].Location)
		r := aiSource(2, right, right.Lines[1].Location)
		fake := aiSource(3, left, left.Lines[1].Location)
		l.Prompt.Text, r.Prompt.Text = left.Lines[2].Text, right.Lines[1].Text
		fake.Prompt.Text = "04 定级时间 2025-03-05"
		item := aiItem{RuleID: "classification_date", Status: "conflict", Message: "双方实填定级日期不同",
			Evidence: []aiCitation{{l.Prompt.ID, l.Prompt.Text}, {r.Prompt.ID, r.Prompt.Text}}}
		index := map[string]preparedSource{l.Prompt.ID: l, r.Prompt.ID: r, fake.Prompt.ID: fake}
		got, err := checkedComparison(item, index)
		if err != nil || (got.Status == "fail") != sameRow {
			t.Fatalf("分栏对应关系核验异常，同一行 %t，实际 %+v，错误 %v", sameRow, got, err)
		}
		if sameRow && (len(got.Evidence) != 2 || got.Evidence[0].Quote != left.Lines[2].Text ||
			got.Evidence[0].Location != left.Lines[2].Location) {
			t.Fatalf("必须保留分栏中的真实日期值与其所在格：%+v", got)
		}
		item.Evidence[0] = aiCitation{fake.Prompt.ID, fake.Prompt.Text}
		got, err = checkedComparison(item, index)
		if err != nil || got.Status != "manual" || got.CrossMaterial || len(got.Evidence) != 0 {
			t.Fatalf("跨两处的位置与值拼接不得作为结果引用：%+v，错误 %v", got, err)
		}
	}
}

// TestComparisonCacheVersionPreservesSingleMaterialKeys 用途 验证升级日期证据门禁只淘汰弱跨材料结论。
// 参数 t 为同一批合成材料与旧版检查点指纹的测试上下文。
// 返回值 无。
func TestComparisonCacheVersionPreservesSingleMaterialKeys(t *testing.T) {
	model := newDeepSeek(defaultDeepSeekConfig(), "fixture-key")
	docs := checkpointDocuments()[:2]
	unit := Unit{}
	batch, singles, err := model.checkpointKeys(docs, unit)
	if err != nil {
		t.Fatal(err)
	}
	cfg := model.config
	common, err := fingerprint(checkpointProtocol, cfg.Model, cfg.MaxTokens, cfg.ReportMaxTokens,
		cfg.SummaryMaxTokens, cfg.RetryMaxTokens, auditSystemPrompt, Rules(), unit)
	if err != nil {
		t.Fatal(err)
	}
	for i, doc := range docs {
		key, err := fingerprint("document", common, cfg.DocumentReasoningEffort,
			documentReviewPrompt, documentSpecialtyPrompt(doc.Kind), doc)
		if err != nil || key != singles[i] {
			t.Fatalf("同一原件应复用独立单件成功检查点，实际 %q，旧公式 %q，错误 %v", singles[i], key, err)
		}
	}
	old, err := fingerprint("batch", common, cfg.ReasoningEffort, summaryReviewPrompt,
		"cross-material-comparisons-v3", singles)
	if err != nil || old == batch {
		t.Fatalf("旧整批结果应重新校验双边日期证据，实际 %q，旧键 %q，错误 %v", batch, old, err)
	}
}
