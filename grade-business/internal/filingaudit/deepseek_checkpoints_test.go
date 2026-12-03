package filingaudit

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
)

type memoryReviewCheckpoints struct {
	results map[string]BatchResult
}

// Load 用途 从测试存储读取同一审核输入的已验证结果。
// 参数 key 为单件或者整批的输入指纹，ctx 为当前审核上下文。
// 返回值 已保存结果、命中状态及上下文取消错误。
func (store memoryReviewCheckpoints) Load(ctx context.Context, key string) (BatchResult, bool, error) {
	result, found := store.results[key]
	return result, found, ctx.Err()
}

// Save 用途 在测试存储中保留成功完成的检查点。
// 参数 ctx 为当前审核上下文，key 为输入指纹，result 为核验结论。
// 返回值 上下文取消错误。
func (store memoryReviewCheckpoints) Save(ctx context.Context, key string, result BatchResult) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	store.results[key] = result
	return nil
}

// BeforeRequest 用途 模拟调用前的有效任务检查。
// 参数 ctx 为本次审核上下文。
// 返回值 上下文取消错误。
func (store memoryReviewCheckpoints) BeforeRequest(ctx context.Context) error { return ctx.Err() }

// TestDeepSeekCheckpointParity 用途 验证整批复用、变更单件和失败续跑的调用次数及审核质量。
// 参数 t 提供同一组脱敏材料和模拟接口。
// 返回值 无。
func TestDeepSeekCheckpointParity(t *testing.T) {
	var calls, failSummary atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if err := writeCheckpointFixture(w, r, &failSummary); err != nil {
			t.Error(err)
			http.Error(w, "测试请求无效", http.StatusBadRequest)
		}
	}))
	defer server.Close()
	model := newDeepSeek(defaultDeepSeekConfig(), "fixture-key")
	model.endpoint = server.URL
	unit := Unit{Name: "合成测试单位", Code: "TEST-CREDIT-1", District: "测试区"}
	docs := checkpointDocuments()
	var usage []Usage
	ctx := WithUsageObserver(t.Context(), func(_ context.Context, event Usage) {
		usage = append(usage, event)
	})
	baseline, err := model.AssessBatch(ctx, docs, unit, nil)
	if err != nil || calls.Load() != 4 {
		t.Fatalf("两类材料的全量基线应调用四次，实际 %d，错误 %v", calls.Load(), err)
	}
	assertCheckpointQuality(t, baseline)
	logCheckpointCost(t, "全量基线", usage)
	store := memoryReviewCheckpoints{results: make(map[string]BatchResult)}
	usage = nil
	run := func(input []Document) (BatchResult, int32, error) {
		prior := calls.Load()
		result, err := model.AssessWithCheckpoints(ctx, input, unit, nil, store)
		return result, calls.Load() - prior, err
	}
	fresh, paid, err := run(docs)
	if err != nil || paid != 4 || !reflect.DeepEqual(fresh, baseline) {
		t.Fatalf("首次审核应等同基线，调用 %d，错误 %v", paid, err)
	}
	usage = nil
	cached, paid, err := run(docs)
	if err != nil || paid != 0 || !reflect.DeepEqual(cached, baseline) {
		t.Fatalf("整批命中应复用完整结论，调用 %d，错误 %v", paid, err)
	}
	logCheckpointCost(t, "相同材料重跑", usage)

	docs[2].Lines[0].Text = "范围外专家意见已更新"
	cached, paid, err = run(docs)
	if err != nil || paid != 0 || !reflect.DeepEqual(cached, baseline) {
		t.Fatalf("范围外附件变化不应使 AI 结果失效，调用 %d，错误 %v", paid, err)
	}

	docs[1].Lines[0].Text = "系统名称：合成系统乙，定级报告补正"
	fullAfterEdit, err := model.AssessBatch(t.Context(), docs, unit, nil)
	if err != nil {
		t.Fatal(err)
	}
	incremental, paid, err := run(docs)
	if err != nil || paid != 3 || !reflect.DeepEqual(incremental, fullAfterEdit) {
		t.Fatalf("单件补正只需审核变更单件、材料对照和汇总，调用 %d，错误 %v", paid, err)
	}
	logCheckpointCost(t, "单件补正", usage)
	assertCheckpointQuality(t, incremental)

	cold := memoryReviewCheckpoints{results: make(map[string]BatchResult)}
	failSummary.Store(1)
	usage = nil
	failed, err := model.AssessWithCheckpoints(ctx, docs, unit, nil, cold)
	if err == nil || len(failed.Materials) != 2 || len(failed.Checks) != 0 {
		t.Fatalf("汇总失败应保留逐件状态，批次 %+v，错误 %v", failed, err)
	}
	if len(usage) != 4 || usage[3].Stage != SummarizingReview || usage[3].Reported {
		t.Fatalf("失败的汇总仍应记录发起过请求且用量未知：%+v", usage)
	}
	usage = nil
	prior := calls.Load()
	resumed, err := model.AssessWithCheckpoints(ctx, docs, unit, nil, cold)
	if err != nil || calls.Load()-prior != 1 || !reflect.DeepEqual(resumed, fullAfterEdit) {
		t.Fatalf("续跑应只请求汇总，调用 %d，错误 %v", calls.Load()-prior, err)
	}
	logCheckpointCost(t, "汇总失败后的续跑", usage)
}

// TestDeepSeekResumesAfterOutputLimit 用途 验证备案表截断后分组审核并仅补跑超时规则。
// 参数 t 为合成材料、HTTP 模型替身和临时检查点的测试上下文。
// 返回值 无。
func TestDeepSeekResumesAfterOutputLimit(t *testing.T) {
	var formCalls, otherCalls, groupCalls, timedOutCalls, failSummary atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
			return
		}
		if group, grouped := readGroupFixture(t, body); grouped && group.Stage == "" {
			groupCalls.Add(1)
			if group.RuleGroup == "business" && timedOutCalls.Add(1) == 1 {
				w.WriteHeader(http.StatusGatewayTimeout)
				return
			}
			writeScopedFixture(w, group.Rules, false)
			return
		}
		if bytes.Contains(body, []byte("合成备案表.docx")) &&
			!bytes.Contains(body, []byte("fileReviews")) && !bytes.Contains(body, []byte("cross_check")) {
			formCalls.Add(1)
			fmt.Fprint(w, `{"choices":[{"finish_reason":"length","message":{"content":""}}]}`)
			return
		}
		otherCalls.Add(1)
		r.Body = io.NopCloser(bytes.NewReader(body))
		if err := writeCheckpointFixture(w, r, &failSummary); err != nil {
			t.Error(err)
		}
	}))
	defer server.Close()
	model := newDeepSeek(defaultDeepSeekConfig(), "fixture-key")
	model.endpoint = server.URL
	store := memoryReviewCheckpoints{results: make(map[string]BatchResult)}
	docs := checkpointDocuments()
	var events []Usage
	ctx := WithUsageObserver(t.Context(), func(_ context.Context, usage Usage) { events = append(events, usage) })
	failed, err := model.AssessWithCheckpoints(ctx, docs, Unit{}, nil, store)
	if !errors.Is(err, modelTimeout) || formCalls.Load() != 1 ||
		groupCalls.Load() != int32(len(auditRuleGroups)) || otherCalls.Load() != 1 ||
		len(failed.Materials) != 2 || failed.Materials[0].Status != "failed" ||
		failed.Materials[0].CompletedRules != len(Rules())-1 || failed.Materials[1].Status != "reviewed" {
		t.Fatalf("应保存备案表已完成的规则组和定级报告结果：%+v，%v", failed, err)
	}
	if !slices.ContainsFunc(events, func(event Usage) bool {
		return event.Outcome == "incomplete_response" && event.FinishReason == "length" && event.Validation == ""
	}) || !slices.ContainsFunc(events, func(event Usage) bool {
		return event.Outcome == "success" && event.FinishReason == "stop" && event.Validation == "valid"
	}) {
		t.Fatalf("应记录上游终止原因和独立的业务校验状态：%+v", events)
	}
	resumed, err := model.AssessWithCheckpoints(t.Context(), docs, Unit{}, nil, store)
	if err != nil || formCalls.Load() != 1 || groupCalls.Load() != int32(len(auditRuleGroups)+1) ||
		otherCalls.Load() != 3 || len(resumed.Checks) != len(Rules()) {
		t.Fatalf("续审只应补跑超时分组，再做对照和终审：%+v，%v", resumed, err)
	}
}

// logCheckpointCost 用途 以人民币闲时定价记录同一组合成用量的可重复对照。
// 参数 t 为测试上下文，scenario 为比较场景，usage 为本轮模拟供应商的实际回包用量。
// 返回值 无。
func logCheckpointCost(t *testing.T, scenario string, usage []Usage) {
	t.Helper()
	var hit, miss, output int64
	for _, request := range usage {
		if !request.Reported || !request.CacheReported {
			t.Fatalf("成功用量应能区分缓存命中：%+v", request)
		}
		hit += request.CacheHitTokens
		miss += request.CacheMissTokens
		output += request.CompletionTokens
	}
	cost := float64(hit+50*miss+200*output) / 50_000_000
	t.Logf("%s: %d 次，命中 %d，未命中 %d，输出 %d，闲时模拟 ¥%.6f",
		scenario, len(usage), hit, miss, output, cost)
}

// checkpointDocuments 用途 生成有跨材料矛盾、全部使用虚构标识的三份附件。
// 参数 无。
// 返回值 可重复用于基线及复用比较的材料。
func checkpointDocuments() []Document {
	docs := []Document{
		auditFixture("filing_form", "合成备案表.docx", "系统名称：合成系统甲"),
		auditFixture("classification_report", "合成定级报告.docx", "系统名称：合成系统乙"),
		auditFixture("supporting", "合成其他附件.docx", "系统名称：合成系统甲"),
	}
	for index := range docs {
		docs[index].AttachmentID = fmt.Sprintf("test-attachment-%d", index)
		docs[index].Lines[0].Location = "第 1 段"
		docs[index].Lines = append(docs[index].Lines, Line{Location: "第 2 段", Text: "定级对象编号：TEST-001"})
	}
	return docs
}

// writeCheckpointFixture 用途 根据本轮收到的实际出处生成一致的模拟预审，并可让一次汇总失败。
// 参数 w、r 为本地测试模型的响应和请求，failSummary 表示需要模拟的汇总失败次数。
// 返回值 无法解码请求或输出结果时的错误。
func writeCheckpointFixture(w http.ResponseWriter, r *http.Request, failSummary *atomic.Int32) error {
	var input struct {
		Messages []struct{ Content json.RawMessage }
	}
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		return err
	}
	if len(input.Messages) != 2 && len(input.Messages) != 4 {
		return fmt.Errorf("消息数量错误")
	}
	body := input.Messages[len(input.Messages)-1].Content
	followup := len(input.Messages) == 4
	summary := !followup && body[0] == '"'
	var text string
	if summary || followup {
		if summary && failSummary.CompareAndSwap(1, 0) {
			w.WriteHeader(http.StatusServiceUnavailable)
			return nil
		}
		if err := json.Unmarshal(body, &text); err != nil {
			return err
		}
	} else {
		var parts []aiContent
		if err := json.Unmarshal(body, &parts); err != nil {
			return err
		}
		text = parts[0].Text
	}
	var payload reviewFollowup
	if err := json.Unmarshal([]byte(text), &payload); err != nil {
		return err
	}
	rules := payload.Rules
	if len(rules) == 0 {
		rules = Rules()
	}
	items := make([]aiItem, 0, len(rules))
	for _, rule := range rules {
		item := aiItem{RuleID: rule.ID, Status: "manual", Message: "缺少可单独核对的证据"}
		if rule.ID == "object_number" {
			for _, source := range payload.Sources {
				if followup && strings.HasPrefix(source.ID, "F") {
					continue
				}
				if strings.Contains(source.Text, "定级对象编号") {
					item.Evidence = append(item.Evidence, aiCitation{source.ID, source.Text})
				}
			}
			if len(item.Evidence) != 0 {
				item.Status, item.Message = "pass", "对象编号一致"
			}
		}
		if rule.ID == SystemInformationRuleID {
			item.Message = "已核对材料内系统名称"
			for _, source := range payload.Sources {
				if followup && strings.HasPrefix(source.ID, "F") {
					continue
				}
				if strings.Contains(source.Text, "系统名称") {
					item.Evidence = append(item.Evidence, aiCitation{source.ID, source.Text})
				}
			}
			if summary && strings.Contains(text, "合成系统甲") && strings.Contains(text, "合成系统乙") {
				item.Status, item.Message = "fail", "备案表和定级报告的系统名称不一致"
			}
		}
		items = append(items, item)
	}
	output := map[string]any{"items": items}
	if followup {
		comparisons := []aiItem{}
		item := aiItem{RuleID: SystemInformationRuleID, Status: "conflict", Message: "备案表和定级报告的系统名称不一致"}
		for _, kind := range []string{form, report} {
			for _, source := range payload.Sources {
				if source.Category == kind && strings.Contains(source.Text, "系统名称") {
					item.Evidence = append(item.Evidence, aiCitation{source.ID, source.Text})
				}
			}
		}
		if payload.Stage == "cross_check" {
			comparisons = unresolvedComparisonFixtures(rules)
			if len(item.Evidence) == 2 {
				if i := slices.IndexFunc(comparisons, func(result aiItem) bool { return result.RuleID == item.RuleID }); i >= 0 {
					comparisons[i] = item
				}
			}
		}
		output["comparisons"] = comparisons
	}
	raw, err := json.Marshal(output)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(w, `{"choices":[{"finish_reason":"stop","message":{"content":%q}}],"usage":{"prompt_tokens":420,"prompt_cache_hit_tokens":100,"prompt_cache_miss_tokens":320,"completion_tokens":140,"completion_tokens_details":{"reasoning_tokens":50}}}`, raw)
	return err
}

// assertCheckpointQuality 用途 检查跨材料冲突、证据映射和证据不足项的基线质量。
// 参数 t 为测试上下文，batch 为使用合成材料的审核结果。
// 返回值 无。
func assertCheckpointQuality(t *testing.T, batch BatchResult) {
	t.Helper()
	if len(batch.Checks) != len(Rules()) || batch.Checks[0].Status != "pass" || batch.Checks[1].Status != "fail" ||
		len(batch.Checks[1].Evidence) != 2 || batch.Checks[1].Evidence[1].AttachmentID != "test-attachment-1" ||
		batch.Checks[1].Evidence[1].Location != "第 1 段" || batch.Checks[4].Status != "manual" {
		t.Fatalf("跨材料冲突、定位或待核验状态异常：%+v", batch)
	}
}

// TestCheckpointIdentity 用途 检查材料改动只使对应单件和整批失效，名录变更使全部失效。
// 参数 t 为测试上下文。
// 返回值 无。
func TestCheckpointIdentity(t *testing.T) {
	model := newDeepSeek(defaultDeepSeekConfig(), "fixture-key")
	docs := checkpointDocuments()
	before, original, err := model.checkpointKeys(docs, Unit{Name: "测试单位甲"})
	if err != nil {
		t.Fatal(err)
	}
	docs[1].FileName = "合成附件.zip / 新目录/定级报告.docx"
	changed, singleEdit, err := model.checkpointKeys(docs, Unit{Name: "测试单位甲"})
	if err != nil || changed == before || singleEdit[0] != original[0] ||
		singleEdit[1] == original[1] || singleEdit[2] != original[2] {
		t.Fatal("归档成员路径变更后应重新核验对应的原文位置")
	}
	directory, unitEdit, err := model.checkpointKeys(docs, Unit{Name: "测试单位乙"})
	if err != nil || directory == changed {
		t.Fatal("名录变更应使整批失效")
	}
	for index, key := range unitEdit {
		if key == singleEdit[index] {
			t.Fatal("名录变更不应命中旧的单件结论")
		}
	}
}

// TestCheckpointRejectsInvalidEvidence 用途 确认模型的无效引文会降级且不会被缓存。
// 参数 t 为测试上下文。
// 返回值 无。
func TestCheckpointRejectsInvalidEvidence(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
			return
		}
		request, _ := readGroupFixture(t, raw)
		items := make([]aiItem, 0, len(request.Rules))
		for _, rule := range request.Rules {
			item := aiItem{RuleID: rule.ID, Status: "manual", Message: "需人工核实"}
			if rule.ID == "object_number" {
				item.Status, item.Message = "pass", "原件已核对"
				item.Evidence = []aiCitation{{SourceID: "S1", Quote: "这段文字不在原件中"}}
			}
			items = append(items, item)
		}
		body, err := json.Marshal(map[string][]aiItem{"items": items})
		if err != nil {
			t.Error(err)
			return
		}
		fmt.Fprintf(w, `{"choices":[{"finish_reason":"stop","message":{"content":%q}}]}`, body)
	}))
	defer server.Close()
	model := newDeepSeek(defaultDeepSeekConfig(), "fixture-key")
	model.endpoint = server.URL
	store := memoryReviewCheckpoints{results: make(map[string]BatchResult)}
	for range 2 {
		before := calls.Load()
		result, err := model.AssessWithCheckpoints(t.Context(), checkpointDocuments()[:1], Unit{}, nil, store)
		if !errors.Is(err, ErrSummaryIncomplete) || len(result.Checks) != len(Rules()) ||
			result.Checks[0].Status != "manual" || len(result.Checks[0].Evidence) != 0 {
			t.Fatalf("无法恢复的无效引文应留下待核项和原有规则结果：%+v，%v", result, err)
		}
		if calls.Load() <= before {
			t.Fatal("存在未完成规则时不应命中整批缓存")
		}
	}
	for _, cached := range store.results {
		for _, check := range cached.Checks {
			if check.RuleID == "object_number" || check.Message == invalidEvidenceMessage {
				t.Fatalf("无效引文对应的规则不应写入检查点：%+v", check)
			}
		}
	}
}
