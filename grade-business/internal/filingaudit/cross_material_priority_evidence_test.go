package filingaudit

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

// TestComparisonRetainsPriorityEvidence 验证单项续审能引用前序摘要未收录的两侧实填原文。
// 参数 t 为合订范围、回环模型与有界正文的测试上下文。
// 返回值 无。
func TestComparisonRetainsPriorityEvidence(t *testing.T) {
	for _, tc := range []struct {
		rule                 string
		formText, reportText []string
	}{
		{SystemInformationRuleID, []string{"系统名称：合成平台甲"}, []string{"系统名称：合成平台乙"}},
		{UnitInformationRuleID, []string{"单位名称：合成单位（13800000001）", "统一社会信用代码：91330100MA27XU6U0Q"},
			[]string{"单位名称：合成单位乙", "统一社会信用代码：91330100MA27XU6U1Q"}},
		{"classification_date", []string{"定级日期：2025年3月5日", "投入运行日期：2025年2月5日", "填表日期：2025年3月5日"},
			[]string{"定级日期：2025年3月8日", "投入运行日期：2025年2月5日"}},
	} {
		t.Run(tc.rule, func(t *testing.T) {
			formDoc, reportDoc := comparisonPriorityDocuments(tc.rule, tc.formText, tc.reportText)
			var previous []Evidence
			for i := range 200 {
				previous = append(previous, formDoc.evidenceAt(fmt.Sprintf("前序证据 %d", i+1), "无关正文"))
			}
			forms := []reviewedDocument{{doc: formDoc,
				checks: []Result{{RuleID: "business_description", Status: "manual", Evidence: previous}}}}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				raw, err := io.ReadAll(r.Body)
				if err != nil {
					t.Error(err)
					return
				}
				request, _ := readGroupFixture(t, raw)
				writePriorityComparison(t, w, tc.rule, request.Sources, tc.formText, tc.reportText)
			}))
			t.Cleanup(server.Close)
			model := newDeepSeek(defaultDeepSeekConfig(), "fixture-key")
			model.endpoint = server.URL
			rules := slices.DeleteFunc(Rules(), func(rule Rule) bool { return rule.ID != tc.rule })
			checks, err := model.requestFollowupGroup(t.Context(), reviewedDocument{doc: reportDoc}, forms, Unit{},
				nil, ComparingMaterials, nil, auditRuleGroups[0], rules)
			if err != nil || len(checks) != 1 || !checks[0].CrossMaterial || len(checks[0].Evidence) != 2 ||
				checks[0].Evidence[0].ScopeID != form || checks[0].Evidence[1].ScopeID != report ||
				checks[0].Evidence[0].Location != formDoc.Lines[0].Location ||
				checks[0].Evidence[1].Location != reportDoc.Lines[len(reportDoc.Lines)-len(tc.reportText)].Location {
				t.Fatalf("两侧原文应支持真实差异且保留合订范围，实际 %+v，错误 %v", checks, err)
			}
		})
	}
}

// comparisonPriorityDocuments 用途 创建合订的两侧材料，并让通用报告来源先命中长段落。
// 参数 rule 为本轮规则，formText 和 reportText 为两侧实填原文。
// 返回值 区分作用域的备案表及定级报告。
func comparisonPriorityDocuments(rule string, formText, reportText []string) (Document, Document) {
	formDoc := auditFixture(form, "合成材料.docx", formText...)
	var reportLines []string
	if rule == "classification_date" {
		const object = "定级对象名称：合成日期核对系统"
		formDoc.Lines = append(formDoc.Lines, Line{Text: object})
		reportLines = append(reportLines, object)
		for range 18 {
			reportLines = append(reportLines, "评审日期："+strings.Repeat("长", 300))
		}
	}
	reportDoc := auditFixture(report, formDoc.FileName, append(reportLines, reportText...)...)
	formDoc.AttachmentID, formDoc.ScopeID = "combined-fixture", form
	reportDoc.AttachmentID, reportDoc.ScopeID = formDoc.AttachmentID, report
	for index := range formDoc.Lines {
		formDoc.Lines[index].Location = fmt.Sprintf("备案表第 %d 段", index+1)
	}
	for index := range reportDoc.Lines {
		reportDoc.Lines[index].Location = fmt.Sprintf("报告第 %d 段", index+1)
	}
	return formDoc, reportDoc
}

// writePriorityComparison 用途 要求每条预期字段具有真实来源，再模拟报告与备案表原文差异。
// 参数 t、w、rule、sources、formText、reportText 为测试、响应、规则、请求来源与双方原件字段。
// 返回值 无。
func writePriorityComparison(t *testing.T, w http.ResponseWriter, rule string, sources []promptSource,
	formText, reportText []string,
) {
	t.Helper()
	seen := make(map[string]bool, len(sources))
	for _, source := range sources {
		if seen[source.ID] || strings.Contains(source.Text, "13800000001") {
			t.Errorf("来源编号重复或文字未脱敏：%+v", source)
		}
		seen[source.ID] = true
	}
	var refs []aiCitation
	for _, side := range []struct {
		kind string
		text []string
	}{{form, formText}, {report, reportText}} {
		for i, original := range side.text {
			quote := maskPersonalData(original)
			index := slices.IndexFunc(sources, func(source promptSource) bool {
				return source.Category == side.kind && strings.Contains(source.Text, quote)
			})
			if index < 0 {
				t.Errorf("缺少 %s 的实填来源 %q", side.kind, quote)
				continue
			}
			if i == 0 {
				refs = append(refs, aiCitation{sources[index].ID, quote})
			}
		}
	}
	item := aiItem{RuleID: rule, Status: "manual", Message: "还需单独核对报告的其他字段"}
	comparison := aiItem{RuleID: rule, Status: "conflict", Message: "两份材料的同口径字段填写不同", Evidence: refs}
	output, _ := json.Marshal(map[string][]aiItem{"items": {item}, "comparisons": {comparison}})
	_, _ = fmt.Fprintf(w, `{"choices":[{"finish_reason":"stop","message":{"content":%q}}]}`, output)
}
