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

// TestPruneCanaryTwoObjectsWithImages 用途 验证多对象、含图像材料时剪枝和对象作用域可同时开启。
func TestPruneCanaryTwoObjectsWithImages(t *testing.T) {
	formA := auditFixture(form, "甲备案表.docx", "定级对象编号：26001", "定级对象名称：甲系统",
		"单位名称：错误单位", "统一社会信用代码：WRONG-A")
	formA.Images = append(formA.Images, Image{Approved: false, RuleID: "seals", Location: "第 1 段"})
	reportA := auditFixture(report, "甲报告.docx", "定级对象编号：26001", "定级对象名称：甲系统")
	formB := auditFixture(form, "乙备案表.docx", "定级对象编号：26002", "定级对象名称：乙系统",
		"单位名称：错误单位", "统一社会信用代码：WRONG-B")
	reportB := auditFixture(report, "乙报告.docx", "定级对象编号：26002", "定级对象名称：乙系统")
	docs := []Document{formA, reportA, formB, reportB}
	unit := Unit{Name: "正确单位", Code: "RIGHT-CODE-0001"}
	config := defaultDeepSeekConfig()
	config.PruneLocalRules = true
	config.ObjectScopedSources = true
	model := newDeepSeek(config, "fixture")
	candidates := model.prunedCandidateResults(docs, unit)
	if _, ok := candidates[UnitInformationRuleID]; !ok {
		t.Fatalf("多对象图像材料应形成单位信息候选：%+v", candidates)
	}
	for rule := range candidates {
		if rule == "seals" || rule == "assets" || rule == "filing_certificate" {
			t.Fatalf("图像/资产规则不得进入剪枝候选：%s", rule)
		}
	}
	var mu sync.Mutex
	var requestRules [][]string
	var rawBodies []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var input struct {
			Messages []struct{ Content json.RawMessage }
		}
		if err := json.Unmarshal(raw, &input); err != nil || len(input.Messages) == 0 {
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
		rules := make([]string, 0, len(payload.Rules))
		for _, rule := range payload.Rules {
			rules = append(rules, rule.ID)
		}
		mu.Lock()
		requestRules = append(requestRules, rules)
		rawBodies = append(rawBodies, string(raw))
		mu.Unlock()
		items := make([]aiItem, 0, len(payload.Rules))
		for _, rule := range payload.Rules {
			items = append(items, aiItem{RuleID: rule.ID, Status: "manual", Message: "canary 待核"})
		}
		writePruneFixture(w, items)
	}))
	t.Cleanup(server.Close)
	model.endpoint = server.URL
	batch := BatchResult{}
	if _, err := model.reviewDocuments(t.Context(), docs, unit, func(string, []MaterialReview, int) error { return nil }, &batch, nil, nil); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(requestRules) == 0 {
		t.Fatal("canary 未发出模型请求")
	}
	for _, rules := range requestRules {
		for _, rule := range rules {
			if rule == UnitInformationRuleID {
				t.Fatalf("剪枝规则仍进入请求：%v", rules)
			}
		}
	}
	joined := ""
	for _, body := range rawBodies {
		joined += body
	}
	for _, want := range []string{"26001", "26002", "GLOBAL"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("来源对象标识缺少 %s", want)
		}
	}
}
