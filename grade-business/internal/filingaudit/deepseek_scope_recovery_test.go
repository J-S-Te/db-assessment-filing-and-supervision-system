package filingaudit

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
)

// scopeRecoverySources 用途 为错归、独立报告问题和缺失原文提供可定位的测试来源。
// 参数 无。
// 返回值 两处 R04 存储原文及一处 R02 技术应用原文。
func scopeRecoverySources() []preparedSource {
	doc := auditFixture(report, "合成定级报告.docx",
		"办件记录主库位于甲机房。", "办件记录主库位于乙机房。", "新技术应用：采用物联网。")
	var sources []preparedSource
	for i, line := range doc.Lines {
		line.Location = fmt.Sprintf("第 %d 段", i+1)
		source := aiSource(i+1, doc, line.Location)
		source.Prompt.Text, source.Ref = line.Text, doc.evidenceAt(line.Location, line.Text)
		source.Prompt.DataSection = reportCarriedData
		if i == 2 {
			source.Prompt.DataSection = ""
		}
		sources = append(sources, source)
	}
	return sources
}

// TestWindowLedgerAcceptsVerifiedRoutedFinding 用途 验证长文错归事实的正常回执和无效引文的状态差异。
// 参数 t 为带结构化错归回执的窗口台账用例。
// 返回值 无。
func TestWindowLedgerAcceptsVerifiedRoutedFinding(t *testing.T) {
	sources := scopeRecoverySources()
	rules := []Rule{{ID: "assets"}}
	item := aiItem{
		RuleID: "assets", Status: "fail", Message: "报告内办件记录主库存储位置不一致",
		Evidence: []aiCitation{{sources[0].Prompt.ID, sources[0].Prompt.Text}, {sources[1].Prompt.ID, sources[1].Prompt.Text}},
	}
	item.Findings = []aiFinding{{Kind: "defect", Field: "report_data_storage_scope", Code: "R04",
		Subject: "办件记录", Text: item.Message, Evidence: slices.Clone(item.Evidence)}}
	item.Findings[0].Evidence[0].Quote = "窗口外内容"
	if windowResponseClaimsInScope(item, sources) {
		t.Fatal("错归不应让窗口外的引文通过核验")
	}
	item.Findings[0].Evidence = slices.Clone(item.Evidence)
	raw, err := json.Marshal(map[string][]aiItem{"items": {item}})
	if err != nil {
		t.Fatal(err)
	}
	for _, attribution := range []string{"", carriedDataRuleID} {
		t.Run(attribution, func(t *testing.T) {
			windowSources := slices.Clone(sources)
			for i := range windowSources[:2] {
				windowSources[i].Prompt.RuleID = attribution
			}
			tracker, err := newWindowLedgerTracker("report", nil, windowSources, reviewWindow{}, Unit{}, rules, nil, false)
			if err != nil {
				t.Fatal(err)
			}
			attempt := &windowLedgerHTTP{
				call: &windowLedgerRequest{tracker: tracker, rules: rules}, written: true, complete: true,
			}
			ctx := context.WithValue(t.Context(), windowLedgerHTTPKey{}, attempt)
			observeDocumentWindowResponse(ctx, raw)
			got := tracker.coverage.Obligations[0]
			if !got.Parsed || !got.Verified || got.Outcome != "business_pending" {
				t.Fatalf("实际回执完整且错归证据已核，应记录业务待核：%+v", got)
			}
		})
	}
}

// TestFreeTextScopeRetainsIndependentAndRoutedEvidence 用途 验证旧式合并说明不漏掉独立问题。
// 参数 t 为无逐条发现且同时含两条异常的回包用例。
// 返回值 无。
func TestFreeTextScopeRetainsIndependentAndRoutedEvidence(t *testing.T) {
	sources := scopeRecoverySources()
	index := make(map[string]preparedSource, len(sources))
	var evidence []aiCitation
	for _, source := range sources {
		index[source.Prompt.ID] = source
		evidence = append(evidence, aiCitation{source.Prompt.ID, source.Prompt.Text})
	}
	item := aiItem{RuleID: "assets", Status: "fail",
		Message: "报告内办件记录主库存储位置不一致，R02-08 未说明物联网应用方式。", Evidence: evidence}
	checks := []Result{verifiedAIItem(item, index), {
		RuleID: carriedDataRuleID, Status: "manual", Message: incompleteSummaryMessage,
	}}
	PublishRoutedAuditFacts(checks)
	if checks[0].Status != "fail" || !strings.Contains(checks[0].Message, "未说明物联网") ||
		strings.Contains(checks[0].Message, "主库存储") {
		t.Fatalf("资产应保留独立 R02-08 问题：%+v", checks[0])
	}
	if !slices.ContainsFunc(checks[1].findings, func(finding reviewFinding) bool {
		return finding.Kind == "pending" && finding.Field == "report_data_storage_scope" &&
			len(finding.Evidence) == 2 && finding.Evidence[0].Location != finding.Evidence[1].Location
	}) {
		t.Fatalf("承载数据待核应保留两处存储原文，排除 R02-08 原文：%+v", checks[1])
	}
}

// TestTerminalFlowReceiptCoversEverySentReport 用途 验证流转回执不能用另一报告排除应审的双侧证据。
// 参数 t 为两份定级报告的独立调用和流转范围。
// 返回值 无。
func TestTerminalFlowReceiptCoversEverySentReport(t *testing.T) {
	first := auditFixture(report, "甲报告.docx", "本系统调用档案目录。", "档案通过交换平台流入。")
	second := auditFixture(report, "乙报告.docx", "配置数据在系统内部流转。")
	first.Lines[0].Location, first.Lines[1].Location = "第 1 段", "第 2 段"
	second.AttachmentID = "second-report"
	index := make(map[string]preparedSource)
	var citations []aiCitation
	for i, row := range []struct {
		doc     Document
		line    Line
		section string
	}{
		{first, first.Lines[0], reportDataCall},
		{first, first.Lines[1], reportCarriedData},
		{second, second.Lines[0], reportCarriedData},
	} {
		source := aiSource(i+1, row.doc, row.line.Location)
		source.Prompt.DataSection, source.Prompt.Text = row.section, row.line.Text
		source.Ref = row.doc.evidenceAt(row.line.Location, row.line.Text)
		index[source.Prompt.ID] = source
		citations = append(citations, aiCitation{source.Prompt.ID, row.line.Text})
	}
	if terminalDataFlowProof(citations[2:], index) || terminalDataFlowProof(citations[:2], index) {
		t.Fatal("缺任一份实际送审的 R04 原文都不得结清该回执")
	}
	if !terminalDataFlowProof(citations, index) {
		t.Fatal("每份 R04 以及甲报告相应 R03 均被定位时可结清流转回执")
	}
}

// TestTerminalFlowReceiptSupportsMoreThanEightCitations 用途 验证多报告流转回执可以逐份引用发送过的原文。
// 参数 t 为 5 份都有调用与流转原文的合成终审回包。
// 返回值 无。
func TestTerminalFlowReceiptSupportsMoreThanEightCitations(t *testing.T) {
	index := make(map[string]preparedSource)
	var citations []aiCitation
	for i := range 5 {
		doc := auditFixture(report, fmt.Sprintf("报告 %d.docx", i+1), "本系统调用档案目录。", "档案通过平台流入。")
		doc.AttachmentID = fmt.Sprintf("report-%d", i+1)
		for j, section := range []string{reportDataCall, reportCarriedData} {
			line := doc.Lines[j]
			line.Location = fmt.Sprintf("第 %d 段", j+1)
			source := aiSource(i*2+j+1, doc, line.Location)
			source.Prompt.DataSection, source.Prompt.Text = section, line.Text
			source.Ref = doc.evidenceAt(line.Location, line.Text)
			index[source.Prompt.ID] = source
			citations = append(citations, aiCitation{source.Prompt.ID, line.Text})
		}
	}
	item := aiItem{RuleID: carriedDataRuleID, Status: "pass",
		Findings: []aiFinding{{Field: "terminal_data_flows", Kind: "checked", Text: "逐份核对调用与流转", Evidence: citations}}}
	if err := normalizeTerminalSummaryItem(&item, index); err != nil || !terminalDataFlowProof(citations, index) {
		t.Fatalf("全部五份报告的调用和流转已逐字定位，应接受回执：%v", err)
	}
	item.Findings[0].Field = "terminal_data_storage_roles"
	if err := normalizeTerminalSummaryItem(&item, index); err == nil {
		t.Fatal("其他职责仍沿用原有的单条引用限制")
	}
}
