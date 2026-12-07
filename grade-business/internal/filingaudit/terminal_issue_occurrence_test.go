package filingaudit

import (
	"slices"
	"strings"
	"testing"
)

// TestPublishTerminalAuditIssuesKeepsDistinctStorageOccurrences 用途 验证相同主题的独立存储缺陷保留各自记录。
// 参数 t 为终审发布测试上下文。
// 返回值 无。
func TestPublishTerminalAuditIssuesKeepsDistinctStorageOccurrences(t *testing.T) {
	for _, test := range []struct {
		name     string
		terminal bool
		sameKey  bool
		wordCell bool
	}{
		{name: "相似文字归并"},
		{name: "终审主题归并", terminal: true},
		{name: "同一检查点的两处实际缺陷", terminal: true, sameKey: true},
		{name: "同一展示位置的不同实填格", sameKey: true, wordCell: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			left := storageOccurrenceIssue("a", "carried_data.storage_business", "第 24 段")
			right := storageOccurrenceIssue("b", "carried_data.storage_log", "第 35 段")
			left.TerminalFinding, right.TerminalFinding = test.terminal, test.terminal
			if test.sameKey {
				right.CheckKey, right.Place = left.CheckKey, left.Place
			}
			if test.wordCell {
				right.Evidence[0].Location = left.Evidence[0].Location
				left.Evidence[0].WordAnchor = WordEvidenceAnchor{Paragraph: 24, Table: 6, Row: 12, Column: 2}
				right.Evidence[0].WordAnchor = WordEvidenceAnchor{Paragraph: 24, Table: 6, Row: 13, Column: 2}
			}

			issues := PublishTerminalAuditIssues([]Result{
				{RuleID: "carried_data", Issues: []Issue{left, right}},
			}, nil, nil)
			if len(issues) != 2 {
				t.Fatalf("应发布两处独立缺陷，实际 %d：%+v", len(issues), issues)
			}
			for index, want := range []Issue{left, right} {
				got := issues[index]
				if got.ID != want.ID || got.Status != "confirmed" || got.CheckKey != want.CheckKey ||
					got.Place != want.Place || len(got.Evidence) != 1 || got.Evidence[0] != want.Evidence[0] {
					t.Errorf("缺陷 %d 的标识、结论或引文发生变化：%+v", index+1, got)
				}
			}
		})
	}
}

// TestPublishTerminalAuditIssuesMergesSameStorageOccurrence 用途 验证同一处缺陷的跨阶段复述保留证据和建议。
// 参数 t 为终审发布测试上下文。
// 返回值 无。
func TestPublishTerminalAuditIssuesMergesSameStorageOccurrence(t *testing.T) {
	first := storageOccurrenceIssue("a", "carried_data.storage_business", "第 24 段")
	first.Kind, first.Status = "pending", "pending"
	first.Message += "建议补齐数据类别。"
	local := storageOccurrenceIssue("b", "", first.Place)
	local.Source = "local_rules"
	local.Evidence[0].Quote = "业务数据实际存放在主机房"
	local.Evidence[0].WordAnchor = WordEvidenceAnchor{Paragraph: 24, Table: 6, Row: 12, Column: 2}
	local.Message += "建议补齐存储责任。"
	summary := storageOccurrenceIssue("c", "", first.Place)
	summary.Kind, summary.Status, summary.Source = "pending", "pending", "summary"
	summary.Field, summary.Subject = "", ""
	summary.Message += "怎么处理：标明备份策略。"
	summary.Evidence[0].WordAnchor = local.Evidence[0].WordAnchor
	summary.Evidence[0].VerificationStatus = evidenceVerified
	summary.ReviewLocations = []IssueReviewLocation{{Evidence: Evidence{
		AttachmentID: "report", Location: "第 25 段",
	}, Label: "查看备份说明"}}

	terminal := storageOccurrenceIssue("d", first.CheckKey, first.Place)
	terminal.TerminalFinding = true
	terminal.Message = "存储位置不明确。"

	issues := PublishTerminalAuditIssues([]Result{
		{RuleID: "carried_data", Issues: []Issue{first, local, summary, terminal}},
	}, nil, nil)
	if len(issues) != 1 {
		t.Fatalf("同一处缺陷只应发布一次：%+v", issues)
	}
	got := issues[0]
	if got.ID != first.ID || got.Status != "confirmed" || got.Kind != "defect" ||
		got.CheckKey != first.CheckKey || got.Subject != first.Subject || len(got.Evidence) != 2 ||
		!slices.Contains(got.Evidence, summary.Evidence[0]) || !slices.Contains(got.Evidence, local.Evidence[0]) ||
		len(got.ReviewLocations) != 1 || got.ReviewLocations[0] != summary.ReviewLocations[0] {
		t.Fatalf("应保留首条标识、确认结果和完整来源：%+v", got)
	}
	for _, advice := range []string{"补齐数据类别", "补齐存储责任", "标明备份策略"} {
		if !strings.Contains(got.Message, advice) {
			t.Errorf("缺少补正建议 %q：%q", advice, got.Message)
		}
	}
}

// TestPublishTerminalAuditIssuesKeepsAmbiguousStorageSummary 用途 验证无定位的多候选摘要不归入任一独立缺陷。
// 参数 t 为终审发布测试上下文。
// 返回值 无。
func TestPublishTerminalAuditIssuesKeepsAmbiguousStorageSummary(t *testing.T) {
	left := storageOccurrenceIssue("a", "carried_data.storage_business", "第 24 段")
	right := storageOccurrenceIssue("b", "carried_data.storage_log", "第 35 段")
	left.Field, right.Field = "", ""
	summary := Issue{ID: strings.Repeat("c", 64), RuleID: "carried_data", Kind: "pending",
		Status: "pending", Subject: left.Subject, Source: "summary", Message: "存储位置待核。建议区分主备环境。"}

	issues := PublishTerminalAuditIssues([]Result{
		{RuleID: "carried_data", Issues: []Issue{left, summary, right}},
	}, nil, nil)
	if len(issues) != 3 || issues[0].ID != left.ID || issues[1].ID != summary.ID ||
		issues[1].Status != "pending" || issues[2].ID != right.ID {
		t.Fatalf("不能用无独立定位的摘要将两处已确认缺陷误归并：%+v", issues)
	}
}

// TestPublishTerminalAuditIssuesKeepsPendingAtDifferentCell 用途 验证确认结果只替换同一实填处的待核结果。
// 参数 t 为终审发布测试上下文。
// 返回值 无。
func TestPublishTerminalAuditIssuesKeepsPendingAtDifferentCell(t *testing.T) {
	pending := storageOccurrenceIssue("a", "carried_data.storage", "表六 12")
	pending.Kind, pending.Status = "pending", "pending"
	pending.Evidence[0].WordAnchor = WordEvidenceAnchor{Paragraph: 24, Table: 6, Row: 12, Column: 2}
	confirmed := storageOccurrenceIssue("b", pending.CheckKey, pending.Place)
	confirmed.Evidence[0].WordAnchor = WordEvidenceAnchor{Paragraph: 24, Table: 6, Row: 12, Column: 3}

	issues := PublishTerminalAuditIssues([]Result{
		{RuleID: "carried_data", Issues: []Issue{pending, confirmed}},
	}, nil, nil)
	if len(issues) != 2 || issues[0].ID != pending.ID || issues[0].Status != "pending" ||
		issues[1].ID != confirmed.ID || issues[1].Status != "confirmed" {
		t.Fatalf("不同实填格的待核与确认必须分别保留：%+v", issues)
	}
}

// TestPublishTerminalAuditIssuesKeepsDistinctChecksAtSharedCitation 用途 验证共用段落不能覆盖不同检查点。
// 参数 t 为终审发布和历史读取测试上下文。
// 返回值 无。
func TestPublishTerminalAuditIssuesKeepsDistinctChecksAtSharedCitation(t *testing.T) {
	left := storageOccurrenceIssue("a", "carried_data.storage_business", "第 24 段")
	right := storageOccurrenceIssue("b", "carried_data.storage_log", left.Place)
	left.Evidence[0].Quote = "业务库和日志库均存放在机房"
	right.Evidence[0] = left.Evidence[0]

	published := PublishTerminalAuditIssues([]Result{
		{RuleID: "carried_data", Issues: []Issue{left, right}},
	}, nil, nil)
	if len(published) != 2 || published[0].ID != left.ID || published[1].ID != right.ID {
		t.Fatalf("发布时应保留同段落内分别核查的数据：%+v", published)
	}
	historical := ConsolidateAuditIssues(published, nil)
	if len(historical) != 2 || historical[0].ID != left.ID || historical[1].ID != right.ID {
		t.Fatalf("历史读取时应保留两条独立检查的已有标识：%+v", historical)
	}
}

// TestPublishTerminalAuditIssuesDoesNotAssignUnscopedSummary 用途 验证无引文的对象未明摘要仍待核。
// 参数 t 为终审发布测试上下文。
// 返回值 无。
func TestPublishTerminalAuditIssuesDoesNotAssignUnscopedSummary(t *testing.T) {
	located := storageOccurrenceIssue("a", "carried_data.storage_business", "第 24 段")
	summary := Issue{ID: strings.Repeat("b", 64), RuleID: "carried_data", Kind: "pending",
		Status: "pending", Source: "summary", Message: "存储位置待核。建议区分主备环境。"}

	issues := PublishTerminalAuditIssues([]Result{
		{RuleID: "carried_data", Issues: []Issue{located, summary}},
	}, nil, nil)
	if len(issues) != 2 || issues[0].ID != located.ID || issues[1].ID != summary.ID ||
		issues[1].Status != "pending" {
		t.Fatalf("无出处的摘要不能归给具有独立字段和对象的缺陷：%+v", issues)
	}
}

// storageOccurrenceIssue 用途 构建具有历史标识和原文证据的承载数据检查结果。
// 参数 idSeed 为标识用单个十六进制字符，key 为检查点，place 为原文位置。
// 返回值 已确认且可定位的存储位置缺陷。
func storageOccurrenceIssue(idSeed, key, place string) Issue {
	return Issue{
		ID: strings.Repeat(idSeed, 64), RuleID: "carried_data", Code: "R04", Field: dataStorageField,
		CheckKey: key, Subject: "甲业务系统", Place: place, Kind: "defect", Status: "confirmed",
		Source: "deepseek", Message: "未明确具体数据的存储位置。",
		Evidence: []Evidence{{AttachmentID: "report", FileName: "甲定级报告.docx", ScopeID: "service",
			Location: place, Quote: "数据存放在机房"}},
	}
}

// TestPublishTerminalAuditIssuesRetainsGeneratedWordOccurrences 用途 验证同历史标识的不同原格各有稳定卡片。
// 参数 t 为终审发布测试上下文。
// 返回值 无。
func TestPublishTerminalAuditIssuesRetainsGeneratedWordOccurrences(t *testing.T) {
	first := storageOccurrenceIssue("a", "carried_data.storage", "表六 12")
	first.ID = ""
	first.Evidence[0].WordAnchor = WordEvidenceAnchor{Paragraph: 24, Table: 6, Row: 12, Column: 2}
	second := first
	second.Evidence = slices.Clone(first.Evidence)
	second.Evidence[0].WordAnchor.Row = 13
	wantFirstID := IdentifyIssue(first).ID
	if IdentifyIssue(second).ID != wantFirstID {
		t.Fatal("两条输入应触发同一个历史标识")
	}
	checks := []Result{{RuleID: first.RuleID, Status: "fail", findings: []reviewFinding{
		storageOccurrenceFinding(first), storageOccurrenceFinding(second), storageOccurrenceFinding(second),
	}}}
	issues := PublishTerminalAuditIssues(checks, nil, nil)
	if len(issues) != 2 || issues[0].ID != wantFirstID || issues[1].ID == wantFirstID ||
		!validIssueIdentifier(issues[1].ID) || issues[1].Evidence[0] != second.Evidence[0] {
		t.Fatalf("应保留首条旧标识及第二原格的独立标识：%+v", issues)
	}
	repeated := PublishTerminalAuditIssues(checks, nil, nil)
	if len(repeated) != len(issues) || repeated[1].ID != issues[1].ID {
		t.Fatalf("重复发布的第二原格标识须稳定：%+v", repeated)
	}
	coarse := storageOccurrenceFinding(first)
	coarse.Evidence = slices.Clone(coarse.Evidence)
	coarse.Evidence[0].WordAnchor = WordEvidenceAnchor{}
	checks[0].findings = append([]reviewFinding{coarse}, checks[0].findings...)
	withCoarse := PublishTerminalAuditIssues(checks, nil, nil)
	if len(withCoarse) != 2 || withCoarse[0].ID != wantFirstID ||
		withCoarse[0].Evidence[0] != first.Evidence[0] || withCoarse[1].ID != issues[1].ID {
		t.Fatalf("早期粗略位置应吸收首个实填格，后续不同实填格仍须独立：%+v", withCoarse)
	}
}

// TestMergeReviewFindingsRetainsDistinctStorageOccurrences 用途 验证上游发现归并保留不同检查点和原格。
// 参数 t 为阶段结果归并测试上下文。
// 返回值 无。
func TestMergeReviewFindingsRetainsDistinctStorageOccurrences(t *testing.T) {
	first := storageOccurrenceIssue("a", "carried_data.storage", "表六 12")
	first.Evidence[0].WordAnchor = WordEvidenceAnchor{Paragraph: 24, Table: 6, Row: 12, Column: 2}
	find := storageOccurrenceFinding(first)
	otherKey := find
	otherKey.CheckKey = "carried_data.storage_backup"
	otherRow := find
	otherRow.Evidence = slices.Clone(find.Evidence)
	otherRow.Evidence[0].WordAnchor.Row = 13
	for _, variant := range []reviewFinding{otherKey, otherRow} {
		merged := mergeReviewFindings([]reviewFinding{find}, []reviewFinding{variant, variant})
		if len(merged) != 2 || merged[1].CheckKey != variant.CheckKey ||
			merged[1].Evidence[0] != variant.Evidence[0] {
			t.Errorf("应保留不同的检查点或实填格，只去掉真正重复项：%+v", merged)
		}
	}
}

// TestConsolidateAuditIssuesRetainsAllWordReferences 用途 验证同一组实际原格和导航可在历史卡片合并时汇总。
// 参数 t 为历史问题读取测试上下文。
// 返回值 无。
func TestConsolidateAuditIssuesRetainsAllWordReferences(t *testing.T) {
	first := storageOccurrenceIssue("a", "carried_data.storage", "表六 12")
	first.Evidence[0].WordAnchor = WordEvidenceAnchor{Paragraph: 24, Table: 6, Row: 12, Column: 2}
	first.ReviewLocations = []IssueReviewLocation{{Evidence: Evidence{
		AttachmentID: "report", Location: "第 25 段",
	}, Label: "查看第一处说明"}}
	second := first
	second.ID = strings.Repeat("b", 64)
	second.ReviewLocations = []IssueReviewLocation{{Evidence: Evidence{
		AttachmentID: "report", Location: "第 26 段",
	}, Label: "查看第二处说明"}}
	other := first.Evidence[0]
	other.WordAnchor.Row = 13
	for _, bothCells := range []bool{false, true} {
		if bothCells {
			first.Evidence = append(slices.Clone(first.Evidence), other)
			second.Evidence = []Evidence{other, second.Evidence[0]}
		}
		issues := ConsolidateAuditIssues([]Issue{first, second}, nil)
		if len(issues) != 1 || issues[0].ID != first.ID ||
			len(issues[0].Evidence) != len(first.Evidence) || len(issues[0].ReviewLocations) != 2 {
			t.Errorf("合并须保留旧标识及双方原件和导航（多单元格 %t）：%+v", bothCells, issues)
		}
	}
}

// storageOccurrenceFinding 用途 构造与终审问题对应的原始核验发现。
// 参数 issue 为要在规则结果中重放的缺陷。
// 返回值 尚未生成持久化问题标识的规则发现。
func storageOccurrenceFinding(issue Issue) reviewFinding {
	return reviewFinding{
		Kind: issue.Kind, CheckKey: issue.CheckKey, Code: issue.Code, Field: issue.Field,
		Subject: issue.Subject, Place: issue.Place, Text: issue.Message, Source: issue.Source,
		Evidence: issue.Evidence,
	}
}
