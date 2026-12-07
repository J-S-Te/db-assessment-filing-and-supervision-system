package filingaudit

import (
	"slices"
	"strings"
	"testing"
)

// TestCrossRuleFactsPublishOnce 用途 验证三个指定事实的非归属规则不会重复发布结论。
// 参数 t 为合成审核结果和独立问题的测试上下文。
// 返回值 无。
func TestCrossRuleFactsPublishOnce(t *testing.T) {
	for _, scenario := range []struct {
		rule, owner, field, duplicate, independent string
	}{
		{"assets", "carried_data", "data_storage", "表六12与报告R04的主库存储位置不一致", "报告拓扑图与正文的网络边界不一致"},
		{"filing_certificate", "assets", "cloud_adoption", "表四云计算是否采用与R02-08不一致", "云平台备案证明缺少可读取编号"},
		{"business_description", "carried_data", "data_call_flow_consistency", "R03-06数据调用与R04实际数据流转不一致", "R03-06缺少实际调用系统"},
	} {
		t.Run(scenario.field, func(t *testing.T) {
			result := Result{RuleID: scenario.rule, Status: "fail",
				Message: scenario.duplicate + "。" + scenario.independent + "。", findings: []reviewFinding{
					{Field: scenario.field, Kind: "defect", Text: scenario.duplicate},
					{Kind: "defect", Text: scenario.independent},
				}}
			got := guardAuditReviewScope(result)
			if got.Status != "fail" || len(got.findings) != 1 || strings.Contains(got.Message, scenario.duplicate) ||
				!strings.Contains(got.Message, scenario.independent) {
				t.Fatalf("应只保留该规则的独立缺陷：%+v", got)
			}
			owner := Result{RuleID: scenario.owner, Status: "fail", Message: scenario.duplicate,
				findings: result.findings[:1]}
			if got := guardAuditReviewScope(owner); got.Status != "fail" || len(got.findings) != 1 {
				t.Fatalf("归属规则应保留该项缺陷：%+v", got)
			}
		})
	}
}

// TestStoredDataRepairOnlyOwnedByCarriedData 用途 验证主库及备份比较只会送到承载数据补审。
// 参数 t 为资产和承载数据定向补审的测试上下文。
// 返回值 无。
func TestStoredDataRepairOnlyOwnedByCarriedData(t *testing.T) {
	if _, ok := matchAssetDataField("assets", "data_storage"); ok {
		t.Fatal("资产补审不应接收数据存储位置")
	}
	if _, ok := matchAssetDataField("carried_data", "data_storage"); !ok {
		t.Fatal("承载数据补审应保留数据存储位置")
	}
	if _, ok := matchAssetDataField("assets", "cloud_deployment"); !ok {
		t.Fatal("资产补审应保留系统部署")
	}
}

// TestReportFlowSourcesFollowComparisonOwner 用途 验证承载数据独立分组可以取得 R03 和 R04 双边原文。
// 参数 t 为合成报告和两类分组的测试上下文。
// 返回值 无。
func TestReportFlowSourcesFollowComparisonOwner(t *testing.T) {
	const call = "本系统调用档案目录。"
	const flow = "数据通过交换平台从档案系统流入。"
	doc := auditFixture(report, "合成报告.docx", "（三）承载业务", call, "（四）承载数据", flow)
	for _, sample := range []struct {
		group              ruleGroup
		wantCall, wantFlow bool
	}{
		{ruleGroup{id: "business", rules: []string{"business_description"}}, true, false},
		{ruleGroup{id: "assets_data", rules: []string{"carried_data"}}, true, true},
	} {
		sources, _ := prepareDocumentSources(doc, &sample.group)
		has := func(text string) bool {
			return slices.ContainsFunc(sources, func(source preparedSource) bool { return source.Prompt.Text == text })
		}
		if has(call) != sample.wantCall || has(flow) != sample.wantFlow {
			t.Fatalf("分组 %s 的调用或流转原文分配错误：%+v", sample.group.id, sources)
		}
	}
	_, summary := summarySources([]reviewedDocument{{doc: doc}})
	for _, expected := range []struct{ section, text string }{{"R03", call}, {"R04", flow}} {
		if !slices.ContainsFunc(summary, func(source preparedSource) bool {
			return source.Prompt.DataSection == expected.section && source.Prompt.Text == expected.text &&
				source.Prompt.supportsRule(carriedDataRuleID)
		}) {
			t.Fatalf("承载数据终审应保留 %s 的原文：%+v", expected.section, sourcePrompts(summary))
		}
	}
}

// TestRoutedStorageFactSurvivesUnfinishedOwner 用途 验证归属规则未完成时仍保留可用的跨规则证据。
// 参数 t 为双方实际存储原文和错误规则结论组成的测试上下文。
// 返回值 无。
func TestRoutedStorageFactSurvivesUnfinishedOwner(t *testing.T) {
	for _, scenario := range []struct {
		name, reportSystem, otherValue, want string
	}{
		{"同一对象同用途", "合成办件系统", "办件记录主库：乙机房", "fail"},
		{"不同对象", "另一定级对象", "办件记录主库：乙机房", "manual"},
		{"不同数据", "合成办件系统", "交换日志主库：乙机房", "manual"},
		{"主库与备份", "合成办件系统", "办件记录备份：乙机房", "manual"},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			const filed = "办件记录主库：甲机房"
			const issue = "表六12与报告R04的主库存储位置不一致"
			first := auditFixture(form, "备案表.docx", "系统名称：合成办件系统", filed)
			second := auditFixture(report, "定级报告.docx", "系统名称："+scenario.reportSystem, scenario.otherValue)
			first.Lines, second.Lines = wordLines([]string{first.Lines[0].Text, filed}),
				wordLines([]string{second.Lines[0].Text, scenario.otherValue})
			left, right := aiSource(1, first, first.Lines[1].Location), aiSource(2, second, second.Lines[1].Location)
			left.Prompt.Text, right.Prompt.Text = filed, scenario.otherValue
			index := map[string]preparedSource{"S1": left, "S2": right}
			refs := []aiCitation{{SourceID: "S1", Quote: filed}, {SourceID: "S2", Quote: scenario.otherValue}}
			asset := verifiedAIItem(aiItem{RuleID: "assets", Status: "fail", Message: issue, Evidence: refs,
				Findings: []aiFinding{{Kind: "cross_defect", Field: dataStorageField, Code: "R04", Subject: "办件记录",
					Text: issue, Evidence: refs}}}, index)
			results := []Result{asset, {RuleID: carriedDataRuleID, Status: "manual", Message: incompleteSummaryMessage}}
			finalizeFilingResults(results, []preparedSource{left, right})
			if len(results[0].findings) != 0 || results[1].Status != scenario.want ||
				len(results[1].findings) != 1 || len(results[1].findings[0].Evidence) != 2 {
				t.Fatalf("原文应仅在归属规则下保留，实际 %+v", results)
			}
			if issues := AuditIssues(results, nil); len(issues) != 1 || issues[0].RuleID != carriedDataRuleID {
				t.Fatalf("应仅发布一条承担该事实的事项：%+v", issues)
			}
		})
	}
}
