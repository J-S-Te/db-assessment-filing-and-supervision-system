package filingaudit

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"testing"
)

// TestSummaryRoutesDenseAssetDataBeforeProvider 用途 验证短证据密集的终审跳过整批和资产数据合并首发。
// 参数 t 为提供隔离模型替身、双边证据及检查点的测试上下文。
// 返回值 无。
func TestSummaryRoutesDenseAssetDataBeforeProvider(t *testing.T) {
	files, sources := summaryAssetDataFixture(8, 4)
	plain, err := json.Marshal(newSummaryInput("", Rules(), Unit{}, files, sources, nil))
	if err != nil || len(plain) >= 64<<10 {
		t.Fatalf("测试输入应小于现有按字节分组阈值：%d 字节，错误 %v", len(plain), err)
	}
	model := newDeepSeek(defaultDeepSeekConfig(), "fixture-only")
	var lock sync.Mutex
	var sent []summaryInput
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		input := readSummaryRepairInput(t, r)
		lock.Lock()
		sent = append(sent, input)
		lock.Unlock()
		writeSummaryRepairReply(t, w, input.Rules)
	}))
	defer server.Close()
	model.endpoint = server.URL
	store := memoryReviewCheckpoints{results: make(map[string]BatchResult)}

	results, err := model.requestSummary(t.Context(), files, sources, Rules(), nil, Unit{}, store)
	if err != nil || len(results) != len(Rules()) {
		t.Fatalf("终审应完成全部规则：%d 项，%v", len(results), err)
	}
	lock.Lock()
	initial := slices.Clone(sent)
	lock.Unlock()
	assetCalls, dataCalls := 0, 0
	for _, call := range initial {
		if call.Group == "" {
			t.Fatal("密集的资产数据证据不应先发整个终审")
		}
		if call.Group != "assets_data" {
			continue
		}
		if len(call.Rules) != 1 {
			t.Fatalf("不应先发资产数据混合组：%+v", call.Rules)
		}
		switch call.Rules[0].ID {
		case "assets":
			assetCalls++
			assertSummaryAssetDataSides(t, call, "assets", 8)
		case "carried_data":
			dataCalls++
			assertSummaryAssetDataSides(t, call, "carried_data", 4)
		default:
			t.Fatalf("收到不属于资产数据分组的规则：%+v", call.Rules)
		}
	}
	if assetCalls != 1 || dataCalls != 1 || len(initial) != 6 {
		t.Fatalf("应发四个其他规则组和两个资产数据单项：共 %d 次，资产 %d、数据 %d", len(initial), assetCalls, dataCalls)
	}
	results, err = model.requestSummary(t.Context(), files, sources, Rules(), nil, Unit{}, store)
	lock.Lock()
	defer lock.Unlock()
	if err != nil || len(results) != len(Rules()) || len(sent) != len(initial) {
		t.Fatalf("已完成的组应沿检查点复用：%d 项，%v，累计请求 %d", len(results), err, len(sent))
	}
}

// TestSummaryAssetDataConservesSmallAndLargerBudgetRequests 用途 验证重复引文和较大输出额度不会强制提前分组。
// 参数 t 为提供轻量与显式较大额度两种合成输入的测试上下文。
// 返回值 无。
func TestSummaryAssetDataConservesSmallAndLargerBudgetRequests(t *testing.T) {
	for _, scenario := range []struct {
		name                     string
		assetCount, carriedCount int
		outputBudget             int
		repeat                   bool
	}{
		{"重复引文不累加", 2, 1, 0, true},
		{"显式较大额度", 8, 4, 32 << 10, false},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			files, sources := summaryAssetDataFixture(scenario.assetCount, scenario.carriedCount)
			if scenario.repeat {
				for _, file := range files {
					for i := range file.Checks {
						file.Checks[i].Evidence = slices.Repeat(file.Checks[i].Evidence, 12)
					}
				}
			}
			config := defaultDeepSeekConfig()
			config.SummaryMaxTokens = scenario.outputBudget
			model := newDeepSeek(config, "fixture-only")
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				input := readSummaryRepairInput(t, r)
				if input.Group != "" || len(input.Rules) != len(Rules()) {
					t.Errorf("应保留整批终审，实际分组 %q，%d 项", input.Group, len(input.Rules))
				}
				writeSummaryRepairReply(t, w, input.Rules)
			}))
			defer server.Close()
			model.endpoint = server.URL
			results, err := model.requestSummary(t.Context(), files, sources, Rules(), nil, Unit{}, nil)
			if err != nil || len(results) != len(Rules()) {
				t.Fatalf("整批终审应完成全部规则：%d 项，%v", len(results), err)
			}
		})
	}
}

// TestDenseAssetDataSplitResumesOnlyOutstandingRule 用途 验证分组首发拆开后，同一批续审仅补未完成的单项。
// 参数 t 为提供局部服务失败及检查点的隔离测试上下文。
// 返回值 无。
func TestDenseAssetDataSplitResumesOnlyOutstandingRule(t *testing.T) {
	files, sources := summaryAssetDataFixture(8, 4)
	rules := slices.DeleteFunc(Rules(), func(rule Rule) bool { return rule.ID != "assets" && rule.ID != "carried_data" })
	store := memoryReviewCheckpoints{results: make(map[string]BatchResult)}
	group := selectedAuditRuleGroups(rules)[0]
	review := boundedSummaryGroup{group: group, files: files, sources: sources, scope: t.Name(), store: store}
	model := newDeepSeek(defaultDeepSeekConfig(), "fixture-only")
	var lock sync.Mutex
	var observed []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		input := readSummaryRepairInput(t, r)
		lock.Lock()
		observed = append(observed, input.Rules[0].ID)
		count := len(observed)
		lock.Unlock()
		if len(input.Rules) != 1 {
			t.Errorf("不应发合并请求：%+v", input.Rules)
		}
		if input.Rules[0].ID == "carried_data" && count == 2 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		writeSummaryRepairReply(t, w, input.Rules)
	}))
	defer server.Close()
	model.endpoint = server.URL
	results, err := model.summarizeBoundedGroup(t.Context(), review, rules, make(map[string]Result))
	if !errors.Is(err, modelUnavailable) || len(results) != 1 || results[0].RuleID != "assets" {
		t.Fatalf("服务失败前已完成的资产规则应保留：%+v，%v", results, err)
	}
	results, err = model.summarizeBoundedGroup(t.Context(), review, rules, make(map[string]Result))
	lock.Lock()
	defer lock.Unlock()
	if err != nil || len(results) != 2 || !slices.Equal(observed, []string{"assets", "carried_data", "carried_data"}) {
		t.Fatalf("续审应只重发数据规则：%+v，%v，实际发送 %v", results, err, observed)
	}
}

// summaryAssetDataFixture 用途 构造短但出处互相独立的两份合成终审材料。
// 参数 assets 和 carried 为各侧、各规则的证据数。
// 返回值 前序意见与两侧原件摘录；所有内容均为合成输入。
func summaryAssetDataFixture(assets, carried int) ([]summaryFile, []preparedSource) {
	var files []summaryFile
	var sources []preparedSource
	for _, side := range []struct{ kind, name string }{
		{form, "合成备案表.docx"}, {report, "合成定级报告.docx"},
	} {
		file := summaryFile{attachmentID: side.kind, Name: side.name, Category: side.kind}
		for _, entry := range []struct {
			rule, label string
			count       int
		}{
			{"assets", "设备及网络边界", assets},
			{"carried_data", "承载数据及流向", carried},
		} {
			item := aiItem{RuleID: entry.rule, Status: "manual", Message: "待对照同一对象的原文"}
			for i := range entry.count {
				id := fmt.Sprintf("S%d", len(sources)+1)
				location := fmt.Sprintf("第 %d 段", len(sources)+1)
				quote := fmt.Sprintf("%s实填%s第 %d 项", side.name, entry.label, i+1)
				ref := Evidence{AttachmentID: file.attachmentID, FileName: side.name, Location: location, Quote: quote}
				sources = append(sources, preparedSource{
					Prompt: promptSource{ID: id, RuleID: entry.rule, Category: side.kind, File: side.name, Location: location, Text: quote},
					Ref:    ref,
				})
				item.Evidence = append(item.Evidence, aiCitation{SourceID: id})
			}
			file.Checks = append(file.Checks, item)
		}
		files = append(files, file)
	}
	return files, sources
}

// assertSummaryAssetDataSides 用途 核验实际 HTTP 请求仍携带指定规则的两侧原件证据。
// 参数 t 为测试上下文，input 为实际请求，rule 为本项，count 为每侧的合成出处数。
// 返回值 无。
func assertSummaryAssetDataSides(t *testing.T, input summaryInput, rule string, count int) {
	t.Helper()
	formCount, reportCount := 0, 0
	for _, ref := range input.Sources {
		if ref.RuleID != rule {
			continue
		}
		switch ref.Category {
		case form:
			formCount++
		case report:
			reportCount++
		}
	}
	if formCount != count || reportCount != count {
		t.Fatalf("%s 应保留双方实际原文，备案表 %d 条，报告 %d 条，预期两侧各 %d 条", rule, formCount, reportCount, count)
	}
}
