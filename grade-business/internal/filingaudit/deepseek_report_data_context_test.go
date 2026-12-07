package filingaudit

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
)

const summaryR04Actual = "本对象的办件记录主库存放在单位机房，每日推送目录给另一业务系统。"
const summaryR06Actual = "办件记录属于一般数据，规模约五万条，单位联系人为13800001234。"
const summaryR06Masked = "办件记录属于一般数据，规模约五万条，单位联系人为138****1234。"
const summaryR05Foreign = "安全责任部门保存另一业务系统的人员档案。"
const summaryDataTemplate = "示例：测试记录主库位于异地机房。"

// TestCarriedDataSummaryKeepsBothReportSections 用途 验证密集材料分组保留 R04、R06 两处原文。
// 参数 t 为带有超过通用来源额度和合订材料不同范围的回环测试上下文。
// 返回值 无。
func TestCarriedDataSummaryKeepsBothReportSections(t *testing.T) {
	files := reportDataSummaryFixture()
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		input, raw := readSummaryEvidenceInput(t, r)
		if strings.Contains(raw, "13800001234") {
			t.Error("终审请求不应包含报告中的完整手机号")
		}
		var results []aiItem
		for _, rule := range input.Rules {
			item := aiItem{RuleID: rule.ID, Status: "manual", Message: "请复核本项其他适用字段"}
			if rule.ID == "protection_level" && !slices.ContainsFunc(input.Sources, func(source promptSource) bool {
				return source.DataSection == "R06" && source.Text == summaryR06Masked
			}) {
				t.Error("等级组在通用来源已满时也应收到报告 R06 的原文")
			}
			if rule.ID == "carried_data" {
				calls.Add(1)
				if input.Group != "assets_data" {
					t.Errorf("应在资产与数据分组内核对承载数据，实际组别 %q", input.Group)
				}
				item.Evidence = reportDataSummaryCitations(t, input.Sources)
				if len(item.Evidence) == 2 {
					item.Status, item.Message = "pass", "已核对同一报告的存储、流转、类别、级别和规模"
				}
			}
			results = append(results, item)
		}
		writeSummaryEvidenceOutput(t, w, results...)
	}))
	defer server.Close()
	model := newDeepSeek(defaultDeepSeekConfig(), "fixture-key")
	model.endpoint = server.URL
	results, err := model.summarizeReviews(t.Context(), files, Unit{}, nil)
	data := filingRuleResult(t, results, "carried_data")
	wanted := files[1].doc
	if err != nil || calls.Load() != 1 || data.Status != "pass" || len(data.Evidence) != 2 ||
		slices.ContainsFunc(data.Evidence, func(ref Evidence) bool { return ref.materialKey() != wanted.materialKey() }) {
		t.Fatalf("终审应从同一合订范围恢复两处真实引文：%+v，%v", data, err)
	}
}

// TestSummaryReusesR06ProtectionSource 用途 确认已有 R06 原文可同时用于承载数据和保护等级终审。
// 参数 t 为一份同时包含数据描述和后续等级论证的定级报告测试上下文。
// 返回值 无。
func TestSummaryReusesR06ProtectionSource(t *testing.T) {
	doc := reportDataSummaryFixture()[1].doc
	reviews, sources := summarySources([]reviewedDocument{{doc: doc}})
	count := 0
	for _, source := range sources {
		if source.Ref.Quote == summaryR06Masked {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("R06 同处原文在来源表中应只占一条，实际 %d 条", count)
	}
	for _, rule := range []string{"protection_level", "carried_data"} {
		rules := summaryEvidenceRules(rule)
		group := boundedSummaryGroup{group: selectedAuditRuleGroups(rules)[0], files: reviews, sources: sources}
		_, selected := group.scopedInput(rules)
		at := slices.IndexFunc(selected, func(source preparedSource) bool {
			return source.Prompt.Text == summaryR06Masked
		})
		if at < 0 || !modelCitationInRule(rule, aiCitation{Quote: summaryR06Masked}, selected[at]) {
			t.Errorf("%s 应收到并能引用同一 R06 原文", rule)
		}
	}
}

// TestSummaryDataExcerptBudgetKeepsLateFields 用途 验证两节各自限量并保留后段的流转、规模和级别。
// 参数 t 提供长报告、表格独立数值和带标号小节的合成上下文。
// 返回值 无。
func TestSummaryDataExcerptBudgetKeepsLateFields(t *testing.T) {
	const flow = "4、数据流转：每晚向监管系统推送办件目录。"
	const volume = "2.5 GB"
	const level = "2025年度办件目录归为一般数据。"
	lines := []string{"R04 （四）承载数据"}
	for i := range 12 {
		lines = append(lines, fmt.Sprintf("库房第 %d 区保存办件记录。", i+1))
	}
	lines = append(lines, flow, "（五）安全责任", summaryR05Foreign,
		"R06：1、业务信息描述", "数据规模", volume, level)
	doc := auditFixture(report, "合成报告.docx", lines...)
	doc.AttachmentID = "report-budget"
	_, sources := summarySources([]reviewedDocument{{doc: doc}})
	counts := make(map[string]int)
	required := map[string]string{flow: "R04", volume: "R06", level: "R06"}
	for _, source := range sources {
		if source.Prompt.DataSection == "" {
			continue
		}
		counts[source.Prompt.DataSection]++
		if section := required[source.Prompt.Text]; source.Prompt.DataSection == section {
			delete(required, source.Prompt.Text)
		}
	}
	if len(required) != 0 || counts["R04"] != 4 || counts["R06"] > 4 {
		t.Fatalf("请保留每节限定数量的关键晚段，缺少 %v，实际各节 %v", required, counts)
	}
}

// reportDataSummaryFixture 用途 构造具有真实章节、其他材料范围和大量已核验引用的合成材料。
// 参数 无。
// 返回值 已准备进入终审的三份材料及前序结论。
func reportDataSummaryFixture() []reviewedDocument {
	doc := auditFixture(report, "合成备案材料.docx", "（四）承载数据", summaryDataTemplate,
		summaryR04Actual, "（五）安全责任", summaryR05Foreign, "1、业务信息描述", summaryR06Actual,
		"2、业务信息受到破坏时所侵害客体的确定", "社会秩序和公共利益。")
	doc.AttachmentID, doc.ScopeID = "combined-data", "report-a"
	other := auditFixture(report, doc.FileName, "（四）承载数据", "历史档案由本对象保管。")
	other.AttachmentID, other.ScopeID = doc.AttachmentID, "report-b"
	filing := auditFixture(form, "合成备案表.docx")
	filing.AttachmentID = "filing-data"
	var prior []Evidence
	for i := range 200 {
		location := fmt.Sprintf("前序第 %d 段", i+1)
		const quote = "此处记录了已核验的责任主体背景。"
		filing.Lines = append(filing.Lines, Line{Location: location, Text: quote})
		prior = append(prior, filing.evidenceAt(location, quote))
	}
	return []reviewedDocument{
		{doc: filing, checks: []Result{{RuleID: "responsible_entity", Status: "manual",
			Message: "责任主体待复核", Evidence: prior}}},
		{doc: doc, checks: []Result{{RuleID: "carried_data", Status: "manual", Message: "数据正文待复核"}}},
		{doc: other, checks: []Result{{RuleID: "carried_data", Status: "manual", Message: "另一定级对象的正文待复核"}}},
	}
}

// reportDataSummaryCitations 用途 从实际送审来源中验证报告章节隔离及必要引文。
// 参数 t、sources 为回环测试上下文与本次模型可见的出处。
// 返回值 R04 存储流转和 R06 类别级别规模的两处原文引用。
func reportDataSummaryCitations(t *testing.T, sources []promptSource) []aiCitation {
	t.Helper()
	var results []aiCitation
	for _, source := range sources {
		switch source.Text {
		case summaryR04Actual, summaryR06Masked:
			if source.Text == summaryR04Actual && source.DataSection != "R04" ||
				source.Text == summaryR06Masked && source.DataSection != "R06" {
				t.Errorf("送审原文应保留原件章节标签：%+v", source)
			}
			results = append(results, aiCitation{SourceID: source.ID, Quote: source.Text})
		case summaryDataTemplate, summaryR05Foreign, "社会秩序和公共利益。":
			t.Errorf("不应将模板或相邻小节正文作为承载数据来源：%+v", source)
		}
	}
	if len(results) != 2 {
		t.Errorf("承载数据分组缺少 R04 或 R06，实际送审 %d 个必要出处", len(results))
	}
	return results
}
