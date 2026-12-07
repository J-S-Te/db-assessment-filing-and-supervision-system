package filingaudit

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
)

// TestGradeContractDoesNotCompleteWithOnlyRuleResults 用途 验证父规则回包无法代替等级组的逐项回执。
// 参数 t 为合成主材料和回环模型的测试上下文。
// 返回值 无。
func TestGradeContractDoesNotCompleteWithOnlyRuleResults(t *testing.T) {
	modelConfig := defaultDeepSeekConfig()
	if err := json.Unmarshal([]byte(`{"require_grade_obligation_receipts":true}`), &modelConfig); err != nil {
		t.Fatal(err)
	}
	resultCount := make(chan int, 2)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request struct{ Messages []struct{ Content string } }
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil || len(request.Messages) != 4 {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		var wire struct{ GradeObligations []json.RawMessage }
		if err := json.Unmarshal([]byte(request.Messages[3].Content), &wire); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		resultCount <- len(wire.GradeObligations)
		_, _ = w.Write([]byte(visualCompletionFixture(`{"items":[{"ruleId":"protection_level","status":"manual","message":"待核分项"}],"comparisons":[{"ruleId":"protection_level","status":"unresolved","message":"尚缺双方证据"}]}`)))
	}))
	defer server.Close()
	model := newDeepSeek(modelConfig, "fixture-key")
	model.endpoint = server.URL
	reportDoc := auditFixture(report, "合成报告.docx", "定级对象名称：合成甲系统")
	formDoc := auditFixture(form, "合成备案表.docx", "定级对象名称：合成甲系统")
	rules := slices.DeleteFunc(Rules(), func(rule Rule) bool { return rule.ID != "protection_level" })
	checks, err := model.requestFollowupGroup(t.Context(), reviewedDocument{doc: reportDoc},
		[]reviewedDocument{{doc: formDoc}}, Unit{}, nil, ComparingMaterials, nil,
		selectedAuditRuleGroups(rules)[0], rules)
	if !errors.Is(err, modelIncomplete) || len(checks) != 0 {
		t.Fatalf("未提交等级逐项结果不能标记分组完成：%+v，%v", checks, err)
	}
	select {
	case n := <-resultCount:
		if n != 9 {
			t.Fatalf("应派发三项等级比较和六项报告内核对，实际 %d", n)
		}
	default:
		t.Fatal("未发送等级组请求")
	}
}

// TestGradeMatrixReceiptKeepsIndependentEvidence 用途 核对跨材料等级回执的矩阵角色和独立缺陷保留。
// 参数 t 为同一矩阵的行、列、交叉格及协议错误回包的测试上下文。
// 返回值 无。
func TestGradeMatrixReceiptKeepsIndependentEvidence(t *testing.T) {
	doc := auditFixture(report, "合成定级报告.docx", "合法权益", "严重损害", "第二级")
	for index, position := range [][2]int{{0, 2}, {2, 0}, {2, 2}} {
		line := &doc.Lines[index]
		line.Location = fmt.Sprintf("表一位置%d", index+1)
		line.Matrix = &matrixCell{Table: 1, X: position[0], Y: position[1],
			ActualText: line.Text, DirectFill: "FF0000", physicalTable: 1}
	}
	sources, _ := prepareAISources(doc)
	plan := planGradeObligations(reviewedDocument{doc: doc}, nil, sources, nil)
	plan = slices.DeleteFunc(plan, func(item gradeObligationPlan) bool {
		return item.spec.ID != "business_matrix"
	})
	var full []aiCitation
	for _, source := range sources {
		full = append(full, aiCitation{SourceID: source.Prompt.ID, Quote: source.Prompt.Text})
	}
	if len(full) != 3 {
		t.Fatalf("矩阵应有三个真实来源，实际 %d", len(full))
	}
	matrix := gradeObligationReceipt{ID: "business_matrix", Status: "issue_found", Message: "独立矩阵问题"}
	for _, scenario := range []struct {
		name                      string
		citations                 []aiCitation
		extra, complete, retained bool
	}{
		{name: "只有交叉格", citations: full[2:]},
		{name: "正常", citations: full, complete: true, retained: true},
		{name: "组外子项同时出现", citations: full, extra: true, retained: true},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			matrix.Evidence = scenario.citations
			receipts := []gradeObligationReceipt{matrix}
			if scenario.extra {
				receipts = append(receipts, gradeObligationReceipt{ID: "unknown", Status: "checked"})
			}
			raw, err := json.Marshal(map[string][]gradeObligationReceipt{"gradeReceipts": receipts})
			if err != nil {
				t.Fatal(err)
			}
			findings, err := verifiedGradeObligations(raw, sources, plan)
			if (err == nil) != scenario.complete || (len(findings) == 1) != scenario.retained {
				t.Fatalf("矩阵覆盖与独立缺陷应分别结算：%+v，%v", findings, err)
			}
		})
	}
}
