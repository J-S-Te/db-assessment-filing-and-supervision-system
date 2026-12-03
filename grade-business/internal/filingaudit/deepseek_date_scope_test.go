package filingaudit

import (
	"slices"
	"testing"
)

// TestDateFindingCannotDescribeUnsentReport 用途 验证备案表单件请求不会留下关于未送审报告的待核事项。
// 参数 t 为验证真实模型响应入口的测试上下文，原件内容使用合成日期。
// 返回值 无。
func TestDateFindingCannotDescribeUnsentReport(t *testing.T) {
	formDoc := auditFixture(form, "合成备案表.doc", "定级时间：2025年3月5日")
	reportDoc := auditFixture(report, "合成定级报告.doc", "落款：2025年3月5日")
	formSource := aiSource(1, formDoc, "正文段落")
	reportSource := aiSource(2, reportDoc, "正文段落")
	formSource.Prompt.Text, reportSource.Prompt.Text = formDoc.Lines[0].Text, reportDoc.Lines[0].Text
	formCitation := aiCitation{SourceID: formSource.Prompt.ID, Quote: "定级时间：2025年3月5日"}
	reportCitation := aiCitation{SourceID: reportSource.Prompt.ID, Quote: "落款：2025年3月5日"}
	cases := []struct {
		name      string
		rule      string
		sources   map[string]preparedSource
		citation  aiCitation
		wantField bool
	}{
		{"只有备案表", "classification_date", map[string]preparedSource{
			formSource.Prompt.ID: formSource,
		}, formCitation, false},
		{"只有定级报告", "classification_date", map[string]preparedSource{
			reportSource.Prompt.ID: reportSource,
		}, reportCitation, true},
		{"已有两份原件", "classification_date", map[string]preparedSource{
			formSource.Prompt.ID: formSource, reportSource.Prompt.ID: reportSource,
		}, reportCitation, true},
		{"其他规则不受日期条件影响", UnitInformationRuleID, map[string]preparedSource{
			formSource.Prompt.ID: formSource,
		}, formCitation, true},
	}
	for _, scenario := range cases {
		t.Run(scenario.name, func(t *testing.T) {
			const formField = "filing_date_context"
			finding := []aiFinding{{
				Kind: "pending", Field: formField, Text: "请核对同一份材料日期用途。",
				Evidence: []aiCitation{scenario.citation},
			}}
			reportFields := []string{"report_dates", "form_report_classification_date", "form_report_commission_date"}
			for _, field := range reportFields {
				finding = append(finding, aiFinding{
					Kind: "pending", Field: field, Text: "定级报告未见可比对日期。",
					Evidence: []aiCitation{scenario.citation},
				})
			}
			result := verifiedAIItem(aiItem{
				RuleID: scenario.rule, Status: "manual", Message: "独立材料日期用途需核对。",
				Evidence: []aiCitation{scenario.citation}, Findings: finding,
			}, scenario.sources)
			retained := func(field string) bool {
				return slices.ContainsFunc(result.findings, func(item reviewFinding) bool {
					return item.Field == field && len(item.Evidence) == 1 &&
						item.Evidence[0].Quote == scenario.citation.Quote
				})
			}
			if result.Status != "manual" || len(result.Evidence) != 1 || !retained(formField) {
				t.Fatalf("独立原文和待核事项缺失：%+v", result)
			}
			for _, field := range reportFields {
				if retained(field) != scenario.wantField {
					t.Errorf("报告日期事项 %s 是否保留，期望 %t：%+v", field, scenario.wantField, result.findings)
				}
			}
		})
	}
}
