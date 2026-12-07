package filingaudit

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

// TestSummaryReusesVerifiedFindings 验证终审保留已证实缺陷，同时核对同规则的独立职责。
// 参数 t 为本地 HTTP 模型替身、两份已核验材料及可选专家意见的测试上下文。
// 返回值 无。
func TestSummaryReusesVerifiedFindings(t *testing.T) {
	for _, scenario := range []struct {
		name   string
		expert bool
		multi  bool
	}{
		{name: "复用姓名差异并继续审核独立职责"},
		{name: "暂停的专家意见不影响报告职责审核", expert: true},
		{name: "单份备案表包含多个对象时继续核对", multi: true},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			files := summaryFindingFixtures()
			if scenario.multi {
				files[0].doc.Lines[3].Text = "本次备案的定级对象数量：2个"
			}
			if scenario.expert {
				files = append(files, reviewedDocument{doc: Document{
					AttachmentID: "expert", FileName: "专家意见.docx", Kind: ExpertOpinion,
				}})
			}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var wire completionInput
				var input struct {
					Rules             []Rule            `json:"rules"`
					ConfirmedFindings map[string]string `json:"confirmedFindings"`
					Sources           []promptSource    `json:"sources"`
				}
				if json.NewDecoder(r.Body).Decode(&wire) != nil || len(wire.Messages) != 2 {
					t.Error("无法读取终审请求")
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				content, _ := wire.Messages[1].Content.(string)
				if err := json.Unmarshal([]byte(content), &input); err != nil {
					t.Error(err)
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				person := slices.ContainsFunc(input.Rules, func(rule Rule) bool { return rule.ID == "responsible_person" })
				if !person || !strings.Contains(input.ConfirmedFindings["classification_date"], "不一致") ||
					!strings.Contains(input.ConfirmedFindings["responsible_person"], "不一致") {
					t.Errorf("终审范围或已确认日期不正确，主管人员 %v，已确认 %v", person, input.ConfirmedFindings)
				}
				items := make([]aiItem, 0, len(input.Rules))
				for _, rule := range input.Rules {
					item := aiItem{RuleID: rule.ID, Status: "manual", Message: "请核实两份材料的实际投入运行时间"}
					if rule.ID == "responsible_person" {
						item.Message = "报告 R05 应急巡检职责仍待核实"
					}
					if rule.ID == "business_description" {
						for _, source := range input.Sources {
							if source.Text == "系统提供工单受理服务" {
								item.Status, item.Message = "pass", "业务用途明确"
								item.Evidence = []aiCitation{{SourceID: source.ID}}
							}
						}
					}
					items = append(items, item)
				}
				body, err := json.Marshal(map[string][]aiItem{"items": items})
				if err != nil {
					t.Error(err)
					return
				}
				_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{
					"finish_reason": "stop", "message": map[string]string{"content": string(body)},
				}}})
			}))
			defer server.Close()
			model := newDeepSeek(defaultDeepSeekConfig(), "fixture-key")
			model.endpoint = server.URL
			got, err := model.summarizeReviews(t.Context(), files, Unit{}, nil)
			byRule := make(map[string]Result, len(got))
			for _, result := range got {
				byRule[result.RuleID] = result
			}
			person, dates, business := byRule["responsible_person"], byRule["classification_date"], byRule["business_description"]
			if err != nil || len(got) != len(Rules()) || person.Status != "fail" || len(person.Evidence) != 2 ||
				!strings.Contains(person.Message, "应急巡检职责") ||
				dates.Status != "fail" || len(dates.Evidence) != 2 || !strings.Contains(dates.Message, "投入运行时间") ||
				business.Status != "pass" || len(business.Evidence) == 0 ||
				business.Evidence[0].Quote != "系统提供工单受理服务" {
				t.Fatalf("终审未保留原始缺陷、待核事项及按编号引用的依据，结果 %+v，错误 %v", got, err)
			}
		})
	}
}

// summaryFindingFixtures 构造已完成续审的两份材料及真实可定位的跨材料冲突。
// 参数 无。
// 返回值 用于终审复用的备案表和定级报告。
func summaryFindingFixtures() []reviewedDocument {
	formDoc := auditFixture(form, "备案表.docx", "网络安全责任部门联系人为甲某",
		"定级时间：2026年10月22日", "填表日期：2026年10月21日",
		"本次备案的定级对象数量：1个", "定级对象名称：合成工单系统")
	reportDoc := auditFixture(report, "定级报告.docx", "直接负责的主管人员为乙某", "系统提供工单受理服务",
		"定级对象名称：合成工单系统")
	formDoc.AttachmentID, reportDoc.AttachmentID = "form-id", "report-id"
	formRef := filingLineEvidence(formDoc, formDoc.Lines[0], formDoc.Lines[0].Text)
	reportRef := filingLineEvidence(reportDoc, reportDoc.Lines[0], reportDoc.Lines[0].Text)
	businessRef := filingLineEvidence(reportDoc, reportDoc.Lines[1], reportDoc.Lines[1].Text)
	return []reviewedDocument{
		{doc: formDoc, checks: []Result{{RuleID: "responsible_person", Status: "pass",
			Message: "表一 08 联系人已核对", Evidence: []Evidence{formRef}}}},
		{doc: reportDoc, checks: []Result{
			{RuleID: "responsible_person", Status: "fail", CrossMaterial: true,
				Message: "报告 R05 主管人员乙某与备案表表一 08 联系人甲某不一致", Evidence: []Evidence{reportRef, formRef}},
			{RuleID: "business_description", Status: "manual", Message: "已有服务描述", Evidence: []Evidence{businessRef}},
		}},
	}
}

// TestUnavailableSummaryKeepsVerifiedEvidence 用途 终审服务不可用时继续发布已证实问题及覆盖缺口。
// 参数 t 为前序结果含真实双边缺陷及模拟终审服务故障的测试上下文。
// 返回值 无。
func TestUnavailableSummaryKeepsVerifiedEvidence(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer server.Close()
	model := newDeepSeek(defaultDeepSeekConfig(), "fixture-key")
	model.endpoint = server.URL

	results, err := model.summarizeReviews(t.Context(), summaryFindingFixtures(), Unit{}, nil)
	if !errors.Is(err, ErrSummaryIncomplete) || !errors.Is(err, modelUnavailable) ||
		len(results) != len(Rules()) {
		t.Fatalf("终审不可用时应同时保留故障原因及规则范围：%+v，%v", results, err)
	}
	if !slices.ContainsFunc(results, func(result Result) bool {
		return result.RuleID == "responsible_person" && result.Status == "fail" &&
			len(result.Evidence) == 2
	}) {
		t.Fatalf("已证实的姓名差异应随部分结果发布：%+v", results)
	}
	if !slices.ContainsFunc(ruleExecutions(Rules(), results), func(item RuleExecution) bool {
		return item.RuleID == "filing_certificate" && item.Status == "execution_failed"
	}) {
		t.Fatalf("尚未执行的备案证明应保留可识别的覆盖缺口：%+v", results)
	}
}
