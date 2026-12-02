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
			if coverage.Status != "complete" || !slices.ContainsFunc(coverage.RuleExecutions, func(rule RuleExecution) bool {
				return rule.RuleID == "seals" && rule.Status == "insufficient_evidence"
			}) {
				t.Fatalf("已执行的人工核实应区别于执行失败：%+v", coverage)
			}
		})
	}
}

type comparisonRepairFixture struct {
	t            *testing.T
	rejected     string
	initial      string
	corrected    atomic.Int32
	summaryCalls atomic.Int32
	summaryProbe atomic.Int32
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
