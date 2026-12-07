package filingaudit

import (
	"bytes"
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

// TestExhaustedComparisonContinuesSummaryWithGap 用途 验证持续无效回包仍能产出诚实的部分终审。
// 参数 t 为回环模型和两份合成材料的测试上下文。
// 返回值 无。
func TestExhaustedComparisonContinuesSummaryWithGap(t *testing.T) {
	probe := &comparisonRepairFixture{t: t, rejected: "exhausted"}
	batch, docs, err := runComparisonRepairFixture(t, probe)
	if !errors.Is(err, ErrSummaryIncomplete) || probe.summaryCalls.Load() == 0 {
		t.Fatalf("跨材料缺项仍应进入终审并保留中断原因：终审 %d 次，错误 %v", probe.summaryCalls.Load(), err)
	}
	coverage := AuditCoverage(docs, batch, batch.Checks, false)
	if coverage.Status != "partial" || !slices.ContainsFunc(coverage.Gaps, func(gap CoverageGap) bool {
		return gap.Location == "跨材料比对"
	}) {
		t.Fatalf("终审应保留真实的跨材料缺口：%+v", coverage)
	}
	for rule, status := range map[string]string{"object_number": "execution_failed", "seals": "insufficient_evidence"} {
		if !slices.ContainsFunc(coverage.RuleExecutions, func(item RuleExecution) bool {
			return item.RuleID == rule && item.Status == status
		}) {
			t.Fatalf("规则 %s 应显示 %s：%+v", rule, status, coverage.RuleExecutions)
		}
	}
}

// TestInvalidComparisonKeepsNewSingleMaterialFinding 用途 验证无效跨材料引文不会抹掉新核实的单件缺陷。
// 参数 t 为回环模型及带有报告内部编号矛盾的合成材料。
// 返回值 无。
func TestInvalidComparisonKeepsNewSingleMaterialFinding(t *testing.T) {
	probe := &comparisonRepairFixture{t: t, rejected: "local-finding"}
	batch, docs, err := runComparisonRepairFixture(t, probe)
	if !errors.Is(err, ErrSummaryIncomplete) || probe.corrected.Load() != 1 {
		t.Fatalf("单边比较应补审一次并保留跨材料缺口：纠正 %d 次，错误 %v", probe.corrected.Load(), err)
	}
	index := slices.IndexFunc(batch.Checks, func(check Result) bool { return check.RuleID == "object_number" })
	if index < 0 {
		t.Fatal("终审没有保留对象编号项")
	}
	check := batch.Checks[index]
	if check.Status != "fail" || check.CrossMaterial || !strings.Contains(check.Message, "报告内部编号") ||
		!slices.ContainsFunc(check.Evidence, func(ref Evidence) bool {
			return ref.AttachmentID == docs[1].AttachmentID && strings.Contains(ref.Quote, "TEST-003")
		}) || slices.ContainsFunc(check.Evidence, func(ref Evidence) bool { return ref.AttachmentID == docs[0].AttachmentID }) {
		t.Fatalf("应保留报告内新缺陷及报告的原文：%+v", check)
	}
}

// TestComparisonRepairRecoversBilateralEvidence 用途 验证单项格式或原文核验错误能经纠正后完成审核。
// 参数 t 为回环模型、检查点与两份合成原件的测试上下文。
// 返回值 无。
func TestComparisonRepairRecoversBilateralEvidence(t *testing.T) {
	for _, rejected := range []string{"format", "evidence"} {
		t.Run(rejected, func(t *testing.T) {
			probe := &comparisonRepairFixture{t: t, rejected: rejected}
			batch, docs, err := runComparisonRepairFixture(t, probe)
			if err != nil || probe.corrected.Load() != 1 || probe.summaryCalls.Load() == 0 {
				t.Fatalf("纠正单项后应完成终审：纠正 %d 次，终审 %d 次，错误 %v",
					probe.corrected.Load(), probe.summaryCalls.Load(), err)
			}
			index := slices.IndexFunc(batch.Checks, func(check Result) bool { return check.RuleID == "object_number" })
			if index < 0 || batch.Checks[index].Status != "fail" || !batch.Checks[index].CrossMaterial ||
				!slices.ContainsFunc(batch.Checks[index].Evidence, func(ref Evidence) bool {
					return ref.AttachmentID == docs[0].AttachmentID && strings.Contains(ref.Quote, "TEST-001")
				}) || !slices.ContainsFunc(batch.Checks[index].Evidence, func(ref Evidence) bool {
				return ref.AttachmentID == docs[1].AttachmentID && strings.Contains(ref.Quote, "TEST-002")
			}) {
				t.Fatalf("最终编号冲突必须由双方真实引文支持：%+v", batch.Checks)
			}
			coverage := AuditCoverage(docs, batch, batch.Checks, true)
			if !slices.ContainsFunc(coverage.RuleExecutions, func(rule RuleExecution) bool {
				return rule.RuleID == "seals" && rule.Status == "insufficient_evidence"
			}) || slices.ContainsFunc(coverage.RuleExecutions, func(rule RuleExecution) bool {
				return rule.Status == "execution_failed"
			}) || slices.ContainsFunc(coverage.Gaps, func(gap CoverageGap) bool {
				return gap.Location == "跨材料比对" || gap.Location == "汇总终审" || gap.Location == "审核规则"
			}) {
				t.Fatalf("整表范围待核时，纠正后已完成的模型比对仍需保留：%+v", coverage)
			}
		})
	}
}

// TestMissingComparisonRetriesOnlyTheOmittedRule 验证单件结论不能替代跨材料比对。
// 参数 t 为使用两份合成原件的回环模型测试上下文。
// 返回值 无。
func TestMissingComparisonRetriesOnlyTheOmittedRule(t *testing.T) {
	for _, mode := range []string{"comparison-omission", "comparison-persistent-omission"} {
		t.Run(mode, func(t *testing.T) {
			probe := &comparisonRepairFixture{t: t, rejected: mode}
			batch, docs, err := runComparisonRepairFixture(t, probe)
			if len(probe.comparisonRequests) < 2 || len(probe.comparisonRequests[0]) != len(Rules()) {
				t.Fatalf("完整单件回包缺少比较时应补审，实际请求 %v", probe.comparisonRequests)
			}
			for _, requested := range probe.comparisonRequests[1:] {
				if !slices.Equal(requested, []string{"object_number"}) {
					t.Fatalf("补审只能请求缺少比较的编号规则，实际请求 %v", probe.comparisonRequests)
				}
			}
			persistent := mode == "comparison-persistent-omission"
			if persistent != errors.Is(err, ErrSummaryIncomplete) || !persistent && err != nil {
				t.Fatalf("跨材料遗漏的终审状态不正确，错误 %v", err)
			}
			coverage := AuditCoverage(docs, batch, batch.Checks, err == nil)
			if persistent != slices.ContainsFunc(coverage.Gaps, func(gap CoverageGap) bool {
				return gap.Location == "跨材料比对" && gap.AttachmentID == docs[1].AttachmentID &&
					strings.Contains(gap.Reason, "定级对象编号")
			}) {
				t.Fatalf("跨材料覆盖状态不正确：%+v", coverage)
			}
		})
	}
}

// TestComparisonMatchRetainsBothReferences 验证匹配依据可追溯，单件待核仍保持原状。
// 参数 t 为跨材料回包校验测试上下文。
// 返回值 无。
func TestComparisonMatchRetainsBothReferences(t *testing.T) {
	docs := checkpointDocuments()[:2]
	const firstSource = "定级对象编号 TEST-001"
	const secondSource = "报告定级对象编号 TEST-001"
	formSource := aiSource(1, docs[0], "表二")
	formSource.Prompt.ID, formSource.Prompt.Text = "FS1", firstSource
	reportSource := aiSource(2, docs[1], "第 2 段")
	reportSource.Prompt.Text = secondSource
	raw, err := json.Marshal(map[string][]aiItem{
		"items": {{RuleID: "object_number", Status: "manual", Message: "报告同一编号的第二处填报仍需核对"}},
		"comparisons": {{RuleID: "object_number", Status: "match", Message: "两份材料记载同一对象编号",
			Evidence: []aiCitation{{"FS1", firstSource}, {reportSource.Prompt.ID, secondSource}}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	checks, err := validateFollowupRules(t.Context(), raw, []preparedSource{formSource, reportSource}, true, Rules()[:1])
	if err != nil || len(checks) != 1 || checks[0].Status != "manual" || checks[0].CrossMaterial ||
		len(checks[0].Evidence) != 2 ||
		!slices.ContainsFunc(checks[0].Evidence, func(ref Evidence) bool {
			return ref.AttachmentID == docs[0].AttachmentID && ref.Quote == firstSource
		}) || !slices.ContainsFunc(checks[0].Evidence, func(ref Evidence) bool {
		return ref.AttachmentID == docs[1].AttachmentID && ref.Quote == secondSource
	}) {
		t.Fatalf("跨材料一致应留下双方原文且保留单件待核，检查 %+v，错误 %v", checks, err)
	}
	initial := Result{RuleID: "object_number", Status: "fail", Message: "报告另一处编号录入错误"}
	merged := preserveInitialChecks([]Result{initial}, checks)
	if merged[0].Status != "fail" || len(merged[0].Evidence) != 2 ||
		!strings.Contains(merged[0].Message, initial.Message) || !strings.Contains(merged[0].Message, "【已核对】") {
		t.Fatalf("首轮已证实缺陷应保留跨材料一致和两侧引文：%+v", merged[0])
	}
}

// TestComparisonDowngradedByGradeGuardStillNeedsBothSides 验证领域守卫降级后仍检查比较引文。
// 参数 t 为单边等级报告原文的校验上下文。
// 返回值 无。
func TestComparisonDowngradedByGradeGuardStillNeedsBothSides(t *testing.T) {
	docs := checkpointDocuments()
	reportSource := aiSource(1, docs[1], "第 2 段")
	reportSource.Prompt.Text = "表二：系统服务安全保护等级"
	claim := aiItem{RuleID: "protection_level", Status: "match", Message: "R13 表二勾选与备案表记载一致",
		Evidence: []aiCitation{{reportSource.Prompt.ID, reportSource.Prompt.Text}}}
	check, err := checkedComparison(claim, map[string]preparedSource{reportSource.Prompt.ID: reportSource})
	if err != nil || check.Status != "manual" || check.Message != invalidEvidenceMessage {
		t.Fatalf("缺少备案表原文的 R13 必须补核比较结论：%+v，%v", check, err)
	}
}

// TestUnresolvedComparisonKeepsIndependentEvidence 验证比较待核可与已有单件证据并存。
// 参数 t 为单件待核和真实不适用的规则合并测试上下文。
// 返回值 无。
func TestUnresolvedComparisonKeepsIndependentEvidence(t *testing.T) {
	for _, status := range []string{"manual", "not_applicable"} {
		t.Run(status, func(t *testing.T) {
			ref := Evidence{AttachmentID: "report-fixture", Location: "第 2 段", Quote: "未采用大数据"}
			check := Result{RuleID: "filing_certificate", Status: status, Message: "报告注明未采用大数据", Evidence: []Evidence{ref}}
			comparison := Result{RuleID: check.RuleID, Status: "manual", Message: "两份原件没有同口径的备案证明字段"}
			merged := mergeFollowupRule(check, comparison)
			if merged.Status != status || !slices.Contains(merged.Evidence, ref) ||
				!strings.Contains(merged.Message, check.Message) || !strings.Contains(merged.Message, comparison.Message) {
				t.Fatalf("比较待核不得覆盖已有单件说明和原文：%+v", merged)
			}
		})
	}
}

type comparisonRepairFixture struct {
	t                  *testing.T
	rejected           string
	initial            string
	corrected          atomic.Int32
	summaryCalls       atomic.Int32
	summaryProbe       atomic.Int32
	comparisonRequests [][]string
}

// runComparisonRepairFixture 用途 运行从单件到终审的真实模型适配流程。
// 参数 t、probe 为回环测试和可控制响应的模型替身。
// 返回值 审核批次、输入原件和可能的审核错误。
func runComparisonRepairFixture(t *testing.T, probe *comparisonRepairFixture) (BatchResult, []Document, error) {
	server := httptest.NewServer(http.HandlerFunc(probe.reply))
	t.Cleanup(server.Close)
	model := newDeepSeek(defaultDeepSeekConfig(), "fixture-key")
	model.endpoint = server.URL
	docs := checkpointDocuments()[:2]
	docs[1].Lines[0].Text = docs[0].Lines[0].Text
	docs[1].Lines[1].Text = "定级对象编号：TEST-002"
	if probe.rejected == "local-finding" {
		docs[1].Lines = append(docs[1].Lines, Line{Location: "第 3 段", Text: "定级对象编号：TEST-003"})
	}
	store := memoryReviewCheckpoints{results: make(map[string]BatchResult)}
	batch, err := model.AssessWithCheckpoints(t.Context(), docs, Unit{}, nil, store)
	return batch, docs, err
}

// reply 用途 接收单件、跨材料和终审请求，并只在问题规则上模拟异常响应。
// 参数 w、r 为回环模型的响应和请求。
// 返回值 无。
func (fixture *comparisonRepairFixture) reply(w http.ResponseWriter, r *http.Request) {
	raw, err := io.ReadAll(r.Body)
	if err != nil {
		fixture.t.Error(err)
		return
	}
	var request completionInput
	if err := json.Unmarshal(raw, &request); err != nil || len(request.Messages) < 2 {
		fixture.t.Error("无法读取模型请求", err)
		return
	}
	user, _ := request.Messages[len(request.Messages)-1].Content.(string)
	var payload reviewFollowup
	_ = json.Unmarshal([]byte(user), &payload)
	switch {
	case payload.Stage == "cross_check":
		system, _ := request.Messages[0].Content.(string)
		fixture.compare(w, system, payload)
	case bytes.Contains(raw, []byte(`\"fileReviews\"`)):
		fixture.summaryCalls.Add(1)
		if fixture.rejected == "exhausted" || fixture.rejected == "local-finding" {
			payload.Rules = slices.DeleteFunc(payload.Rules, func(rule Rule) bool { return rule.ID == "object_number" })
		}
		writeScopedFixture(w, payload.Rules, false)
	default:
		r.Body = io.NopCloser(bytes.NewReader(raw))
		if err := writeCheckpointFixture(w, r, &fixture.summaryProbe); err != nil {
			fixture.t.Error(err)
		}
	}
}

// compare 用途 模拟格式错误或单边引文，并在纠正请求带上双方原文时返回有效冲突。
// 参数 w、instructions、payload 为回环响应、系统指令、规则与原件依据。
// 返回值 无。
func (fixture *comparisonRepairFixture) compare(w http.ResponseWriter, instructions string, payload reviewFollowup) {
	if strings.HasPrefix(fixture.rejected, "comparison-") {
		fixture.replyWithOmittedComparison(w, payload)
		return
	}
	if len(payload.Rules) != 1 || payload.Rules[0].ID != "object_number" {
		remaining := slices.DeleteFunc(slices.Clone(payload.Rules), func(rule Rule) bool { return rule.ID == "object_number" })
		writeScopedFixture(w, remaining, true)
		return
	}
	if fixture.initial == "" {
		fixture.initial = instructions
	}
	corrected := instructions != fixture.initial
	if fixture.rejected == "exhausted" || !corrected && fixture.rejected == "format" {
		writeScopedFixture(w, payload.Rules, false)
		return
	}
	variance := aiItem{RuleID: "object_number", Status: "conflict", Message: "同一系统的对象编号在两份材料中不一致"}
	for _, source := range payload.Sources {
		if strings.Contains(source.Text, "定级对象编号") &&
			(corrected && fixture.rejected != "local-finding" || source.Category == report) {
			variance.Evidence = append(variance.Evidence, aiCitation{SourceID: source.ID, Quote: source.Text})
		}
	}
	if corrected {
		fixture.corrected.Add(1)
	}
	item := aiItem{RuleID: "object_number", Status: "manual", Message: "缺少单件编号核对依据"}
	if fixture.rejected == "local-finding" && !corrected {
		item.Status, item.Message, item.Evidence = "fail", "报告内部编号 TEST-002 与 TEST-003 不一致", variance.Evidence
	}
	output, _ := json.Marshal(map[string][]aiItem{"items": {item}, "comparisons": {variance}})
	fmt.Fprintf(w, `{"choices":[{"finish_reason":"stop","message":{"content":%q}}]}`, output)
}

// replyWithOmittedComparison 用途 模拟声明了全部单件检查却漏掉跨材料比对的有效 JSON。
// 参数 w 为回包，payload 为本轮跨材料审核范围。
// 返回值 无。
func (fixture *comparisonRepairFixture) replyWithOmittedComparison(w http.ResponseWriter, payload reviewFollowup) {
	var requested []string
	var items []aiItem
	comparisons := []aiItem{}
	for _, rule := range payload.Rules {
		requested = append(requested, rule.ID)
		items = append(items, aiItem{RuleID: rule.ID, Status: "manual", Message: "报告该项需人工核对"})
		if rule.ID != "object_number" || len(fixture.comparisonRequests) > 0 && fixture.rejected == "comparison-omission" {
			comparisons = append(comparisons, aiItem{RuleID: rule.ID, Status: "unresolved", Message: "备案表与定级报告缺少对应实填字段"})
		}
	}
	fixture.comparisonRequests = append(fixture.comparisonRequests, requested)
	output, _ := json.Marshal(map[string][]aiItem{"items": items, "comparisons": comparisons})
	fmt.Fprintf(w, `{"choices":[{"finish_reason":"stop","message":{"content":%q}}]}`, output)
}
