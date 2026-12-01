package filingaudit

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

// TestFilingIndustryFromAIReview 验证预审只采纳备案表原件明确填写或选中的行业。
// 参数 t 为使用本地模型替身的测试上下文。
// 返回值 无。
func TestFilingIndustryFromAIReview(t *testing.T) {
	for _, test := range []struct {
		name, kind, text, quote, want string
	}{
		{"填写值", form, "行业类别：022银行", "行业类别：022银行", "银行"},
		{"选中项", form, "□021铁路 ☑022银行 □023海关", "☑022银行", "银行"},
		{"未勾选", form, "□021铁路 □022银行 □023海关", "022银行", ""},
		{"同处多个选项", form, "☑021铁路 ☑022银行", "☑022银行", ""},
		{"默认模板", form, "行业类别：011电信 012广电 013经营性公众互联网", "行业类别：011电信", ""},
		{"未填标记", form, "行业类别：未填写", "行业类别：未填写", ""},
		{"截短类别", form, "行业类别：医疗保障", "行业类别：医疗", ""},
		{"模型编造", form, "行业类别：铁路", "行业类别：银行", ""},
		{"并非备案表", report, "行业类别：银行", "行业类别：银行", ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				items := make([]aiItem, 0, len(documentRules(test.kind)))
				for _, rule := range documentRules(test.kind) {
					items = append(items, aiItem{RuleID: rule.ID, Status: "manual", Message: "需人工核实"})
				}
				response, err := json.Marshal(map[string]any{"items": items,
					"filingIndustry": aiCitation{SourceID: "S1", Quote: test.quote}})
				if err != nil {
					t.Error(err)
					return
				}
				fmt.Fprintf(w, `{"choices":[{"finish_reason":"stop","message":{"content":%q}}]}`, response)
			}))
			defer server.Close()
			model := newDeepSeek(defaultDeepSeekConfig(), "fixture-key")
			model.endpoint = server.URL
			doc := auditFixture(test.kind, "合成材料.docx", test.text)
			batch, err := model.reviewDocument(t.Context(), doc, Unit{}, false)
			if err != nil {
				t.Fatal(err)
			}
			encoded, err := json.Marshal(batch)
			if err != nil {
				t.Fatal(err)
			}
			var result struct {
				IndustryType string `json:"industryType"`
			}
			if err := json.Unmarshal(encoded, &result); err != nil {
				t.Fatal(err)
			}
			if result.IndustryType != test.want {
				t.Fatalf("预期行业 %q，实际 %q", test.want, result.IndustryType)
			}
		})
	}
}
