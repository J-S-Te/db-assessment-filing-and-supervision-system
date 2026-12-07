package filingaudit

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// TestPruneLocalRulesSkipsModelAndKeepsLocalResult 用途 验证开启开关后本地结清规则不再送模型且结论回填。
// 参数 t 为回环模型测试上下文。
// 返回值 无。
func TestPruneLocalRulesSkipsModelAndKeepsLocalResult(t *testing.T) {
	var mu sync.Mutex
	var requested [][]string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var input struct {
			Messages []struct{ Content json.RawMessage }
		}
		if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
			t.Error(err)
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		text := ""
		body := input.Messages[len(input.Messages)-1].Content
		if len(body) != 0 && body[0] == '"' {
			_ = json.Unmarshal(body, &text)
		} else {
			var parts []aiContent
			if err := json.Unmarshal(body, &parts); err != nil || len(parts) == 0 {
				t.Error(err)
				http.Error(w, "bad content", http.StatusBadRequest)
				return
			}
			text = parts[0].Text
		}
		var payload reviewFollowup
		if err := json.Unmarshal([]byte(text), &payload); err != nil {
			t.Error(err)
			http.Error(w, "bad payload", http.StatusBadRequest)
			return
		}
		rules := payload.Rules
		if len(rules) == 0 {
			rules = Rules()
		}
		ids := make([]string, 0, len(rules))
		items := make([]aiItem, 0, len(rules))
		for _, rule := range rules {
			ids = append(ids, rule.ID)
			items = append(items, aiItem{RuleID: rule.ID, Status: "manual", Message: "模型待核"})
		}
		mu.Lock()
		requested = append(requested, ids)
		mu.Unlock()
		writePruneFixture(w, items)
	}))
	t.Cleanup(server.Close)

	config := defaultDeepSeekConfig()
	config.PruneLocalRules = true
	model := newDeepSeek(config, "fixture")
	model.endpoint = server.URL
	unit := Unit{Name: "合成测试单位", Code: "TEST-CREDIT-1", District: "测试区"}
	docs := []Document{
		auditFixture(form, "合成备案表.docx", "定级对象名称：合成系统", "单位名称：错误单位",
			"统一社会信用代码：WRONG-CODE-0001", "定级时间：2026年12月1日", "填表日期：2026年12月1日"),
		auditFixture(report, "合成定级报告.docx", "定级对象名称：合成系统", "最终安全保护等级：第二级"),
	}
	batch := BatchResult{}
	reviewed, err := model.reviewDocuments(t.Context(), docs, unit,
		func(string, []MaterialReview, int) error { return nil }, &batch, nil, nil)
	if err != nil {
		t.Fatalf("剪枝审核不应失败：%v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(requested) != 2 {
		t.Fatalf("两份材料应各发一次请求，实际 %d", len(requested))
	}
	for _, ids := range requested {
		if len(ids) != len(catalog)-1 || containsString(strings.Join(ids, ","), UnitInformationRuleID) {
			t.Fatalf("送模型规则应排除 unit_information 且保留 11 项：%v", ids)
		}
	}
	for _, file := range reviewed {
		if len(file.checks) != len(catalog) {
			t.Fatalf("回填后应恢复完整规则目录：%d", len(file.checks))
		}
		var local *Result
		for index := range file.checks {
			if file.checks[index].RuleID == UnitInformationRuleID {
				local = &file.checks[index]
			}
		}
		if local == nil || local.Status != "fail" || len(local.Evidence) == 0 {
			t.Fatalf("本地单位信息缺陷应保留：%+v", local)
		}
	}
}

// TestPruneLocalRulesDefaultOff 用途 验证默认关闭时仍送完整规则目录。
// 参数 t 为回环模型测试上下文。
// 返回值 无。
func TestPruneLocalRulesDefaultOff(t *testing.T) {
	var mu sync.Mutex
	var counts []int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var input struct {
			Messages []struct{ Content json.RawMessage }
		}
		_ = json.NewDecoder(r.Body).Decode(&input)
		body := input.Messages[len(input.Messages)-1].Content
		var parts []aiContent
		_ = json.Unmarshal(body, &parts)
		var payload reviewFollowup
		_ = json.Unmarshal([]byte(parts[0].Text), &payload)
		rules := payload.Rules
		if len(rules) == 0 {
			rules = Rules()
		}
		items := make([]aiItem, 0, len(rules))
		for _, rule := range rules {
			items = append(items, aiItem{RuleID: rule.ID, Status: "manual", Message: "模型待核"})
		}
		mu.Lock()
		counts = append(counts, len(rules))
		mu.Unlock()
		writePruneFixture(w, items)
	}))
	t.Cleanup(server.Close)
	model := newDeepSeek(defaultDeepSeekConfig(), "fixture")
	model.endpoint = server.URL
	docs := []Document{
		auditFixture(form, "合成备案表.docx", "定级对象名称：合成系统", "单位名称：错误单位"),
		auditFixture(report, "合成定级报告.docx", "定级对象名称：合成系统"),
	}
	batch := BatchResult{}
	if _, err := model.reviewDocuments(t.Context(), docs, Unit{}, func(string, []MaterialReview, int) error { return nil }, &batch, nil, nil); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	for _, count := range counts {
		if count != len(catalog) {
			t.Fatalf("默认关闭应送完整目录，实际 %d", count)
		}
	}
}

// writePruneFixture 用途 输出一份只含规则条目的回环模型响应。
func writePruneFixture(w http.ResponseWriter, items []aiItem) {
	content, _ := json.Marshal(map[string]any{"items": items})
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{
		"finish_reason": "stop", "message": map[string]any{"content": string(content)},
	}}})
}

// TestPruneLocalRulesReducesRequestBytes 用途 用回环请求体字节数对比剪枝关闭/开启的上下文规模。
func TestPruneLocalRulesReducesRequestBytes(t *testing.T) {
	var mu sync.Mutex
	var sizes []int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		mu.Lock()
		sizes = append(sizes, len(raw))
		mu.Unlock()
		var input struct {
			Messages []struct{ Content json.RawMessage }
		}
		if err := json.Unmarshal(raw, &input); err != nil {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		var parts []aiContent
		if err := json.Unmarshal(input.Messages[len(input.Messages)-1].Content, &parts); err != nil || len(parts) == 0 {
			http.Error(w, "bad content", http.StatusBadRequest)
			return
		}
		var payload reviewFollowup
		if err := json.Unmarshal([]byte(parts[0].Text), &payload); err != nil {
			http.Error(w, "bad payload", http.StatusBadRequest)
			return
		}
		items := make([]aiItem, 0, len(payload.Rules))
		for _, rule := range payload.Rules {
			items = append(items, aiItem{RuleID: rule.ID, Status: "manual", Message: "模型待核"})
		}
		writePruneFixture(w, items)
	}))
	t.Cleanup(server.Close)
	docs := []Document{
		auditFixture(form, "合成备案表.docx", "定级对象编号：26001", "单位名称：错误单位", "统一社会信用代码：WRONG-CODE-0001"),
		auditFixture(report, "合成定级报告.docx", "定级对象编号：26001", "定级对象名称：甲业务系统"),
	}
	unit := Unit{Name: "正确单位", Code: "RIGHT-CODE-0001"}
	run := func(prune bool) int {
		config := defaultDeepSeekConfig()
		config.PruneLocalRules = prune
		model := newDeepSeek(config, "fixture")
		model.endpoint = server.URL
		mu.Lock()
		sizes = nil
		mu.Unlock()
		batch := BatchResult{}
		if _, err := model.reviewDocuments(t.Context(), docs, unit, func(string, []MaterialReview, int) error { return nil }, &batch, nil, nil); err != nil {
			t.Fatal(err)
		}
		mu.Lock()
		defer mu.Unlock()
		total := 0
		for _, size := range sizes {
			total += size
		}
		return total
	}
	offBytes := run(false)
	onBytes := run(true)
	if onBytes <= 0 || offBytes <= onBytes {
		t.Fatalf("剪枝应缩小请求体：off=%d on=%d", offBytes, onBytes)
	}
	t.Logf("请求体字节 off=%d on=%d 降幅=%.2f%%", offBytes, onBytes, 100*float64(offBytes-onBytes)/float64(offBytes))
}
