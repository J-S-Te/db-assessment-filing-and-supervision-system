package filingaudit

import (
	"strings"
	"testing"
)

const fixtureFilingCredit = "91330000000000000A"
const fixtureDirectoryCredit = "91330000000000000B"

// creditDuplicateFixture 用途 构造同一原件位置和信用代码事实的本地规则及摘要。
// 参数 无。所有编号与引用均为合成数据。
// 返回值 结构化的本地缺陷与两种摘要用语。
func creditDuplicateFixture() (reviewFinding, []string) {
	ref := Evidence{AttachmentID: "fixture-filing", FileName: "合成备案表.docx", ScopeID: "filing_form",
		Location: "第 77 段", Quote: fixtureFilingCredit}
	local := reviewFinding{Kind: "defect", Field: "filing_unit_credit_code", Source: "local_rules",
		Place: "表一 02 统一社会信用代码与名录", Evidence: []Evidence{ref},
		Text: "统一社会信用代码与本地单位名录不一致（备案表实填 " + fixtureFilingCredit +
			"，名录 " + fixtureDirectoryCredit + "）"}
	return local, []string{
		"表一02单位统一社会信用代码填“" + fixtureFilingCredit + "”，系统名录显示 unit.Code 为“" +
			fixtureDirectoryCredit + "”，两者不一致，需核实以哪一个为准并更正。",
		"备案表统一社会信用代码“" + fixtureFilingCredit + "”与单位名录“" + fixtureDirectoryCredit + "”不一致。",
	}
}

// TestAuditIssuesMergesCreditMismatchRephrasings 用途 验证同一信用代码差异只产生一个问题及一个原件定位。
// 参数 t 为本地缺陷与合成摘要的测试上下文。
// 返回值 无。
func TestAuditIssuesMergesCreditMismatchRephrasings(t *testing.T) {
	local, summaries := creditDuplicateFixture()
	summaries = append(summaries, "该统一社会信用代码格式需另行检查："+fixtureFilingCredit+"。")
	result := Result{RuleID: UnitInformationRuleID, Status: "fail", Evidence: local.Evidence,
		Message: strings.Join(summaries, "\n"), findings: []reviewFinding{local}}
	issues := AuditIssues([]Result{result}, nil)
	if len(issues) != 2 || len(issues[0].Evidence) != 1 || issues[0].Evidence[0].Location != "第 77 段" ||
		issues[0].Field != local.Field || !strings.Contains(issues[0].Message, fixtureDirectoryCredit) ||
		!strings.Contains(issues[0].Message, "更正") {
		t.Fatalf("应合并同一名录差异，并保留同一位置的其他问题：%+v", issues)
	}
}

// TestConsolidateAuditIssuesRetainsReviewedAliases 用途 验证历史批次归并时保留已有意见的标识。
// 参数 t 为历史快照与逐条复核意见的测试上下文。
// 返回值 无。
func TestConsolidateAuditIssuesRetainsReviewedAliases(t *testing.T) {
	local, summaries := creditDuplicateFixture()
	label := local.Evidence[0]
	label.Location, label.Quote = "第 76 段", "单位统一社会信用代码"
	raw := []Issue{
		{ID: "structured", RuleID: UnitInformationRuleID, Field: local.Field, Place: local.Place,
			Kind: "defect", Status: "confirmed", Source: local.Source, Message: local.Text, Evidence: local.Evidence},
		{ID: "reviewed-summary", RuleID: UnitInformationRuleID, Kind: "defect", Status: "confirmed",
			Source: "summary", Message: summaries[0], Evidence: []Evidence{label, local.Evidence[0]}},
		{ID: "other-summary", RuleID: UnitInformationRuleID, Kind: "defect", Status: "confirmed",
			Source: "summary", Message: summaries[1], Evidence: []Evidence{local.Evidence[0], label}},
	}
	t.Run("single opinion", func(t *testing.T) {
		items := ConsolidateAuditIssues(raw, func(id string) bool { return id == "reviewed-summary" })
		if len(items) != 1 || items[0].ID != "reviewed-summary" || items[0].Field != local.Field ||
			len(items[0].Evidence) != 1 || items[0].Evidence[0].Location != "第 77 段" ||
			strings.Count(items[0].Message, fixtureFilingCredit) != 1 ||
			strings.Count(items[0].Message, fixtureDirectoryCredit) != 1 ||
			!strings.Contains(items[0].Message, "更正") {
			t.Fatalf("已有意见的标识须指向唯一的归并卡片：%+v", items)
		}
		if raw[0].Message != local.Text || raw[1].Message != summaries[0] {
			t.Fatalf("不能改写历史快照：%+v", raw)
		}
	})
	t.Run("separate opinions", func(t *testing.T) {
		items := ConsolidateAuditIssues(raw, func(id string) bool { return id != "structured" })
		if len(items) != 2 || items[0].ID != raw[1].ID || items[1].ID != raw[2].ID {
			t.Fatalf("同一问题历史上分别复核时须保留两份独立意见：%+v", items)
		}
	})
}

// TestConsolidateAuditIssuesKeepsDifferentCreditFacts 用途 防止卡片归并丢失其他位置或不同名录事实。
// 参数 t 为具有不同原件和信用代码组合的测试上下文。
// 返回值 无。
func TestConsolidateAuditIssuesKeepsDifferentCreditFacts(t *testing.T) {
	local, summaries := creditDuplicateFixture()
	structured := Issue{ID: "structured", RuleID: UnitInformationRuleID, Field: local.Field, Place: local.Place,
		Kind: "defect", Status: "confirmed", Source: local.Source, Message: local.Text, Evidence: local.Evidence}
	original := local.Evidence[0]
	otherParagraph := original
	otherParagraph.Location = "第 79 段"
	otherScope := original
	otherScope.ScopeID = "another_form"
	report := original
	report.AttachmentID = "fixture-report"
	reportLabel := report
	reportLabel.Location, reportLabel.Quote = "第 76 段", "单位统一社会信用代码"
	otherField := original
	otherField.Location, otherField.Quote = "第 75 段", "单位名称：合成单位"

	cases := []struct {
		name, message string
		evidence      []Evidence
	}{
		{"other directory code", strings.Replace(summaries[0], fixtureDirectoryCredit, "91330000000000000C", 1),
			[]Evidence{original}},
		{"reversed sources", "备案表实填 " + fixtureDirectoryCredit + "，单位名录 " + fixtureFilingCredit + "，两者不一致。",
			[]Evidence{original}},
		{"alternative filing code", summaries[0] + "另有候选值 91330000000000000C。", []Evidence{original}},
		{"other paragraph", summaries[0], []Evidence{otherParagraph}},
		{"other material scope", summaries[0], []Evidence{otherScope}},
		{"cross material evidence", summaries[0], []Evidence{original, report}},
		{"cross material label", summaries[0], []Evidence{original, reportLabel}},
		{"additional substantive evidence", summaries[0], []Evidence{original, otherField}},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			summary := Issue{ID: "summary", RuleID: UnitInformationRuleID, Kind: "defect", Status: "confirmed",
				Source: "summary", Message: test.message, Evidence: test.evidence}
			items := ConsolidateAuditIssues([]Issue{structured, summary}, nil)
			if len(items) != 2 || len(items[1].Evidence) != len(test.evidence) {
				t.Fatalf("不同事实或定位须独立保留：%+v", items)
			}
		})
	}
}

// TestConsolidateAuditIssuesUsesAllEvidence 用途 验证完全重复的跨材料卡片保留两边原件。
// 参数 t 为同时具有两份原件和同规则无关问题的测试上下文。
// 返回值 无。
func TestConsolidateAuditIssuesUsesAllEvidence(t *testing.T) {
	form := Evidence{AttachmentID: "form", FileName: "合成表.docx", ScopeID: "form",
		Location: "第 4 段", Quote: "一等"}
	report := Evidence{AttachmentID: "report", FileName: "合成报告.docx", ScopeID: "report",
		Location: "第 5 段", Quote: "二等"}
	issue := Issue{ID: "source", RuleID: "protection_level", Field: "protection_level",
		Kind: "cross_defect", Status: "confirmed", Source: "local_rules",
		Message: "备案表与报告等级不一致。", Evidence: []Evidence{form, report}}
	repeated := Issue{ID: "repeat", RuleID: issue.RuleID, Kind: issue.Kind, Status: issue.Status,
		Source: "summary", Message: "【明确缺陷】备案表与报告等级不一致", Evidence: []Evidence{report, form}}
	other := repeated
	other.ID = "other"
	otherReport := report
	otherReport.WordAnchor = WordEvidenceAnchor{Paragraph: 5, Table: 2, Row: 3, Column: 1}
	other.Evidence = []Evidence{form, otherReport}
	issue.Evidence[1].WordAnchor = WordEvidenceAnchor{Paragraph: 5, Table: 2, Row: 3, Column: 2}
	items := ConsolidateAuditIssues([]Issue{issue, repeated, other}, nil)
	if len(items) != 2 || items[0].ID != issue.ID || len(items[0].Evidence) != 2 ||
		items[0].Evidence[0] != form || items[0].Evidence[1] != issue.Evidence[1] || items[1].ID != other.ID {
		t.Fatalf("归并须保留两侧原件及不同的具体单元格：%+v", items)
	}
}

// TestConsolidateAuditIssuesUsesUnmaskedFacts 用途 验证脱敏后相同的说明或引文不足以归并问题。
// 参数 t 为使用系统脱敏占位符构造的历史快照测试。
// 返回值 无。
func TestConsolidateAuditIssuesUsesUnmaskedFacts(t *testing.T) {
	for _, marker := range []string{"【身份证号已脱敏】", "【平台备案编号已脱敏】"} {
		for _, portion := range []string{"说明", "引文"} {
			t.Run(portion+marker, func(t *testing.T) {
				ref := Evidence{AttachmentID: "form", ScopeID: "form", Location: "第 6 段", Quote: "填报编号"}
				first := Issue{ID: "first", RuleID: UnitInformationRuleID, Source: "local_rules",
					Kind: "defect", Status: "confirmed", Message: "填报编号不一致。"}
				if portion == "说明" {
					first.Message = "填报编号为" + marker + "，与登记记录不一致。"
				} else {
					ref.Quote += marker
				}
				first.Evidence = []Evidence{ref}
				second := first
				second.ID, second.Source = "second", "summary"

				issues := ConsolidateAuditIssues([]Issue{first, second}, nil)
				if len(issues) != 2 {
					t.Fatalf("占位符不能证明两个问题是同一事实：%+v", issues)
				}
			})
		}
	}
}

// TestAuditIssuesMergeSamePendingStoragePair 用途 核对同一双边存储引文只发布一个待核事项。
// 参数 t 为不同证据附件、原文段及归属的测试上下文。
// 返回值 无。
func TestAuditIssuesMergeSamePendingStoragePair(t *testing.T) {
	form := Evidence{AttachmentID: "form", ScopeID: "form", Location: "第 10 段", Quote: "本单位机房"}
	report := Evidence{AttachmentID: "report", ScopeID: "report", Location: "第 48 段", Quote: "数据存储在云平台"}
	extra := form
	extra.Location, extra.Quote = "第 12 段", "数据来源单位为本单位"
	different := form
	different.Location = "第 17 段"
	main := reviewFinding{Field: dataStorageField, Kind: "pending", Code: "R04", Subject: "合成系统",
		Place: "表六第12项和报告第48段", Text: storageComparisonPending, Evidence: []Evidence{form, report}}
	alias := pendingCarriedDataPair(dataStorageField, []Evidence{report, form})
	superset := pendingCarriedDataPair(dataStorageField, []Evidence{extra, report, form})
	other := pendingCarriedDataPair(dataStorageField, []Evidence{different, report})

	cards := AuditIssues([]Result{{RuleID: carriedDataRuleID, Status: "manual",
		findings: []reviewFinding{main, alias, superset, other}}}, nil)
	if len(cards) != 2 || len(cards[0].Evidence) != 3 || cards[0].Subject != main.Subject ||
		cards[1].Evidence[0].Location != different.Location {
		t.Fatalf("同一双侧存储待核应归并并保留依据，另一个存储字段保留：%+v", cards)
	}
}
