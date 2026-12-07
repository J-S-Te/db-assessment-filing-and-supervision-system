package filingaudit

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
)

// TestCrossGradeDependencyKeepsSemanticReview 用途 验证等级组复用双边明确字段且仍执行分项核对。
// 参数 t 为合成 Word 原件和回环接口的验证上下文。
// 返回值 无。
func TestCrossGradeDependencyKeepsSemanticReview(t *testing.T) {
	for _, mode := range []string{"off", "verified", "missing-proof", "different-object", "different-table-three-object",
		"changed-anchor", "conflicting-final-fields", "legacy-receipt", "grade-only-reply",
		"R14-wrong-object", "report-final-conflict", "form-value-outside-03", "different-final-grade"} {
		t.Run(mode, func(t *testing.T) {
			tables := inventoryFixtureTables("第二级")
			tables[1].rows = [][]string{{"定级对象", "合成甲系统", "定级对象编号", "26001"}}
			tables[2].rows = [][]string{{"定级对象安全保护等级", "☑第二级 □第三级"}}
			if mode == "different-table-three-object" {
				tables[2].rows = append(tables[2].rows, []string{"定级对象名称", "合成丙系统"})
			}
			if mode == "conflicting-final-fields" {
				tables[2].rows = append(tables[2].rows, []string{"定级对象安全保护等级", "☑第二级 □第三级"})
			}
			if mode == "form-value-outside-03" {
				tables[2].rows = [][]string{{"定级对象安全保护等级", ""}, {"补充等级", "☑第二级"}}
			}
			if mode == "different-final-grade" {
				tables[2].rows = [][]string{{"定级对象安全保护等级", "□第二级 ☑第三级"}}
			}
			formDoc := inventoryWordFixture(t, "", tables)
			reportName := "合成甲系统"
			if mode == "different-object" || mode == "R14-wrong-object" {
				reportName = "合成乙系统"
			}
			reportDoc, _, _ := reportConclusionNameFixture(t, reportName)
			conclusion := slices.IndexFunc(reportDoc.Lines, func(line Line) bool {
				return strings.Contains(line.Text, "（三）")
			})
			reportDoc.Lines = slices.Clone(reportDoc.Lines[conclusion:])
			if mode == "R14-wrong-object" {
				for i, line := range reportDoc.Lines {
					if strings.Contains(line.Text, "（三）") {
						reportDoc.Lines[i].Text = "R14 安全保护等级的确定"
					}
				}
				reportDoc.Lines = append([]Line{{Location: "独立封面处", Text: "系统名称：合成甲系统"}}, reportDoc.Lines...)
			}
			if mode == "report-final-conflict" {
				reportDoc.Lines = append([]Line{{Location: "封面等级处", Text: "安全保护等级：第三级"}}, reportDoc.Lines...)
			}
			parts := filingTableProtectionParts(formDoc, filingSubcheckTables(formDoc, 3)[0])
			_, formRef := parts[2].grade()
			_, reportRef := filingCurrentReportGrade(reportDoc)
			if mode == "changed-anchor" {
				reportRef.Location = "已失效的段落"
			}
			formReview := reviewedDocument{doc: formDoc, checks: []Result{{RuleID: "protection_level",
				Status: "pass", Message: "已核对备案最终等级", Evidence: []Evidence{formRef}}}}
			reportReview := reviewedDocument{doc: reportDoc, checks: []Result{{RuleID: "protection_level",
				Status: "pass", Message: "已核对报告结论最终等级", Evidence: []Evidence{reportRef}}}}
			if mode == "missing-proof" {
				reportReview.checks[0].Evidence = nil
			}

			var wire struct {
				RuleGroup  string
				Rules      []Rule
				Sources    []promptSource
				GradeFacts []struct {
					Field         string
					FormSource    string
					ReportSource  string
					FormContext   string
					ReportContext string
					FormGrade     string
					ReportGrade   string
				}
			}
			var instructions string
			requests := 0
			firstFactCount := 0
			var observed sync.Mutex
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				observed.Lock()
				defer observed.Unlock()
				requests++
				var request struct{ Messages []struct{ Content string } }
				if err := json.NewDecoder(r.Body).Decode(&request); err != nil || len(request.Messages) != 4 {
					t.Errorf("等级续审请求无法读取：%v", err)
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				instructions = request.Messages[0].Content
				wire.GradeFacts = nil
				if err := json.Unmarshal([]byte(request.Messages[3].Content), &wire); err != nil {
					t.Error(err)
				}
				if requests == 1 {
					firstFactCount = len(wire.GradeFacts)
				}
				reply := map[string][]aiItem{
					"items":       {{RuleID: "protection_level", Status: "manual", Message: "报告业务信息分项论证仍须核实"}},
					"comparisons": {{RuleID: "protection_level", Status: "unresolved", Message: "业务信息分项缺少双边依据"}},
				}
				if mode == "grade-only-reply" && requests == 1 && len(wire.GradeFacts) == 1 {
					fact := wire.GradeFacts[0]
					reply["items"] = []aiItem{{RuleID: "protection_level", Status: "pass", Message: "已核验报告等级",
						Evidence: []aiCitation{{fact.ReportSource, "第二级"}}}}
					reply["comparisons"] = []aiItem{{RuleID: "protection_level", Status: "match", Message: "最终等级一致",
						Evidence: []aiCitation{{fact.FormSource, "第二级"}, {fact.ReportSource, "第二级"}}}}
				}
				raw, _ := json.Marshal(reply)
				_, _ = w.Write([]byte(visualCompletionFixture(string(raw))))
			}))
			defer server.Close()
			config := defaultDeepSeekConfig()
			if mode != "off" {
				if err := json.Unmarshal([]byte(`{"reuse_verified_grade_evidence":true}`), &config); err != nil {
					t.Fatal(err)
				}
			}
			model := newDeepSeek(config, "fixture-key")
			model.endpoint = server.URL
			if mode == "legacy-receipt" {
				model.localAuditPlan = localFilingAuditPlan([]Document{formDoc, reportDoc}, Unit{})
			}
			rules := slices.DeleteFunc(Rules(), func(rule Rule) bool { return rule.ID != "protection_level" })
			group := selectedAuditRuleGroups(rules)[0]
			result, err := model.requestFollowupGroup(t.Context(), reportReview,
				[]reviewedDocument{formReview}, Unit{}, nil, ComparingMaterials, nil, group, rules)
			observed.Lock()
			defer observed.Unlock()
			if err != nil || len(result) != 1 || result[0].Status != "manual" ||
				!strings.Contains(result[0].Message, "分项") {
				t.Fatalf("不能跳过独立审核和剩余业务比较：%+v，%v", result, err)
			}
			if len(wire.Rules) != 1 || wire.Rules[0].ID != "protection_level" {
				t.Fatalf("剩余的等级审核职责必须送出：%+v", wire.Rules)
			}
			if mode == "grade-only-reply" {
				if firstFactCount != 1 || requests != 2 || len(wire.GradeFacts) != 0 {
					t.Fatalf("只重复最终等级的回包应在原预算内回到原作用域：首次事实 %d、请求 %d、最后事实 %+v",
						firstFactCount, requests, wire.GradeFacts)
				}
				return
			}
			if requests != 1 {
				t.Fatalf("启用或拒绝复用均不得增加上游请求：%d", requests)
			}
			if mode != "verified" {
				if len(wire.GradeFacts) != 0 {
					t.Fatalf("关闭或证据无效时不能发布可复用事实：%+v", wire.GradeFacts)
				}
				return
			}
			if len(wire.GradeFacts) != 1 || !strings.Contains(instructions, "gradeFacts") {
				decision := crossGradeDependency(reportReview, []reviewedDocument{formReview})
				t.Fatalf("已核实的双边最终等级应作为专用证据输入：%+v，复用判定 %s", wire.GradeFacts, decision.status)
			}
			fact := wire.GradeFacts[0]
			if fact.Field != finalProtectionComparisonField || fact.FormGrade != "2" || fact.ReportGrade != "2" ||
				fact.FormSource == fact.ReportSource || !strings.HasPrefix(fact.FormSource, "F") ||
				strings.HasPrefix(fact.ReportSource, "F") {
				t.Fatalf("双方证据缺少识别或误比了其他等级：%+v", fact)
			}
			for _, id := range []string{fact.FormSource, fact.ReportSource, fact.FormContext, fact.ReportContext} {
				if id == "" || !slices.ContainsFunc(wire.Sources, func(source promptSource) bool { return source.ID == id }) {
					t.Fatalf("实际发送的材料缺少值格或口径上下文 %q", id)
				}
			}
		})
	}
}

// TestGradePairingUsesOnlyUniqueObjectMaterials 用途 验证多材料案件中选择同一实填对象的唯一备案表。
// 参数 t 为两个定级对象及其合成主材料的测试上下文。
// 返回值 无。增加重复报告或备案表后相应对象保持待核。
func TestGradePairingUsesOnlyUniqueObjectMaterials(t *testing.T) {
	left := auditFixture(form, "备案甲.docx", "定级对象编号：26001")
	right := auditFixture(form, "备案乙.docx", "定级对象编号：26002")
	reportLeft := auditFixture(report, "报告甲.docx", "定级对象编号：26001")
	reportRight := auditFixture(report, "报告乙.docx", "定级对象编号：26002")
	forms := []reviewedDocument{{doc: left}, {doc: right}}
	documents := []Document{reportRight, left, reportLeft, right}
	paired := withGradePairing(t.Context(), documents)
	for _, pair := range []struct {
		report, form Document
	}{{reportLeft, left}, {reportRight, right}} {
		chosen := gradeComparisonForms(paired, pair.report, forms)
		if len(chosen) != 1 || chosen[0].doc.materialKey() != pair.form.materialKey() {
			t.Fatalf("等级核验串用了不同对象：%+v", chosen)
		}
	}
	duplicate := reportLeft
	duplicate.AttachmentID, duplicate.FileName = "duplicate", "同号报告.docx"
	paired = withGradePairing(t.Context(), append(documents, duplicate))
	if len(gradeComparisonForms(paired, reportLeft, forms)) != 0 ||
		len(gradeComparisonForms(paired, duplicate, forms)) != 0 ||
		len(gradeComparisonForms(paired, reportRight, forms)) != 1 {
		t.Fatal("同号歧义只应阻止对应对象的事实复用")
	}
}
