package filingaudit

import (
	"cmp"
	"regexp"
	"slices"
	"strings"
)

// 终审问题在发布前按事实归并，避免同一事实被逐窗口、摘要和补正建议重复发布。

var (
	// gradeFactPattern 匹配等级核对事实，用于把错挂到其他规则的等级问题归位。
	gradeFactPattern = regexp.MustCompile("(最终(?:安全保护)?等级|业务信息(?:安全保护)?等级|系统服务(?:安全保护)?等级|表三 ?0?3|等级矩阵|定级矩阵)")
	// personFactPattern 匹配主管人员姓名比对事实。
	personFactPattern = regexp.MustCompile("(R05|直接负责的主管人员).*(姓名|比对|一致)|姓名.*(R05|主管人员)")
	// materialListPattern 匹配表五材料清单事实。
	// factTopicKeywords 是需要按事实归并的稳定主题词。
	factTopicKeywords = []string{"建设年月", "投入运行", "定级对象名称", "系统名称", "存储位置"}
)

// genericSummaryIssues 是没有具体核对内容的摘要复述。
var genericSummaryIssues = []string{"原件内有独立事项需继续核实。", "原件内有独立事项需继续核实"}

var issueAdviceMarker = regexp.MustCompile("补正建议[：:]|怎么处理[：:]|建议")

type terminalIssueGroup struct {
	issue Issue
	index int
}

// refineTerminalIssues 用途 按事实和原件位置合并终审复述，去掉无内容的摘要。
// 参数 issues 为已归属并合并相似项的终审问题。
// 返回值 保留独立缺陷、补正建议和原出现顺序的问题列表。
func refineTerminalIssues(issues []Issue) []Issue {
	issues = consolidateAuditIssues(issues, nil, false)
	groups := make([]terminalIssueGroup, 0, len(issues))
	topics := make(map[string][]int)
	var summaries []int
	for index, issue := range issues {
		if isGenericSummaryIssue(issue) {
			continue
		}
		key := issueFactTopic(issue)
		if key == "" || issue.Source == "human" {
			groups = append(groups, terminalIssueGroup{issue: issue, index: index})
			continue
		}
		if terminalSummaryNotice(issue) {
			summaries = append(summaries, index)
			continue
		}
		positions := topics[key]
		match := slices.IndexFunc(positions, func(position int) bool {
			return sameTerminalIssueOccurrence(groups[position].issue, issue)
		})
		if match >= 0 {
			group := &groups[positions[match]]
			group.issue = mergeIssueFacts(group.issue, issue)
			continue
		}
		topics[key] = append(positions, len(groups))
		groups = append(groups, terminalIssueGroup{issue: issue, index: index})
	}
	for _, index := range summaries {
		issue := issues[index]
		groups = foldUnlocatedIssueSummary(groups, topics[issueFactTopic(issue)], issue, index)
	}
	slices.SortFunc(groups, func(first, second terminalIssueGroup) int {
		return cmp.Compare(first.index, second.index)
	})
	kept := make([]Issue, 0, len(groups))
	for _, group := range groups {
		kept = append(kept, group.issue)
	}
	return kept
}

// foldUnlocatedIssueSummary 用途 仅把无独立引文的摘要归入同主题的唯一有证据事项。
// 参数 groups、positions 为已定位事项组及同主题下标，summary、index 为摘要及原顺序。
// 返回值 已归并或独立保留本条摘要的问题组。
func foldUnlocatedIssueSummary(groups []terminalIssueGroup, positions []int, summary Issue, index int) []terminalIssueGroup {
	match := -1
	for _, position := range positions {
		issue := groups[position].issue
		if !compatibleTerminalIssueLabels(issue, summary) ||
			normalizeIssuePosition(issue.Field) != normalizeIssuePosition(summary.Field) ||
			comparable(issue.Subject) != comparable(summary.Subject) ||
			len(issue.Evidence) == 0 ||
			!issueEvidenceMatches(issue.Evidence, issue.Evidence, false) {
			continue
		}
		if match >= 0 {
			return append(groups, terminalIssueGroup{issue: summary, index: index})
		}
		match = position
	}
	if match < 0 {
		return append(groups, terminalIssueGroup{issue: summary, index: index})
	}
	group := &groups[match]
	if index < group.index {
		group.issue = mergeIssueFacts(summary, group.issue)
		group.index = index
	} else {
		group.issue = mergeIssueFacts(group.issue, summary)
	}
	return groups
}

// issueFactTopic 用途 提取归并候选的规则和事实主题。
// 参数 issue 为终审问题。
// 返回值 规则及主题组成的候选键，未识别主题时为空。
func issueFactTopic(issue Issue) string {
	for _, topic := range factTopicKeywords {
		if strings.Contains(issue.Message, topic) {
			return issue.RuleID + "|" + topic
		}
	}
	return ""
}

// compatibleTerminalIssueLabels 用途 排除检查点、实体、字段或位置有冲突的问题。
// 参数 first、second 为候选的两张终审卡片。
// 返回值 双方已知的结构化标识相容时为真。
func compatibleTerminalIssueLabels(first, second Issue) bool {
	return compatibleIssueLabel(first.CheckKey, second.CheckKey) &&
		compatibleIssueLabel(first.Code, second.Code) &&
		compatibleIssueLabel(first.Field, second.Field) &&
		compatibleIssueLabel(first.Subject, second.Subject) &&
		compatibleIssueLabel(first.Place, second.Place)
}

// sameTerminalIssueOccurrence 用途 判断相同字段或主题的候选是否指向同一处独立缺陷。
// 参数 first、second 为同规则的终审候选问题。
// 返回值 结构化标识相容且双方原件引文的实际位置对应时为真。
func sameTerminalIssueOccurrence(first, second Issue) bool {
	if same, known := keyedIssueMatch(first, second); known {
		return same
	}
	if !compatibleTerminalIssueLabels(first, second) {
		return false
	}
	if len(first.Evidence) == 0 || len(second.Evidence) == 0 {
		return len(first.Evidence) == 0 && len(second.Evidence) == 0
	}
	return issueEvidenceMatches(first.Evidence, second.Evidence, false) &&
		issueEvidenceMatches(second.Evidence, first.Evidence, false)
}

// mergeIssueFacts 用途 合并同一终审主题的复述，优先采用确认结论和简明说明。
// 参数 first、second 为已判断指向同一事实的终审问题。
// 返回值 保留首条标识及双方补正建议、来源的问题。
func mergeIssueFacts(first, second Issue) Issue {
	preferSecond := second.Status == "confirmed" && first.Status != "confirmed" ||
		second.Status == first.Status && len(second.Message) < len(first.Message)
	return mergeTerminalIssue(first, second, preferSecond)
}

// mergeTerminalIssue 用途 合并同一处缺陷的结论、标识、原件引用和建议。
// 参数 first、second 为同一处缺陷的两张卡片，preferSecond 表示选用第二张的结论。
// 返回值 使用首条标识且兼有双方来源和建议的卡片。
func mergeTerminalIssue(first, second Issue, preferSecond bool) Issue {
	preferred, other := first, second
	if preferSecond {
		preferred, other = second, first
	}
	preferred.ID = first.ID
	preferred.OccurrenceKey = cmp.Or(preferred.OccurrenceKey, other.OccurrenceKey)
	preferred.TerminalFinding = first.TerminalFinding || second.TerminalFinding
	preferred.CheckKey = cmp.Or(preferred.CheckKey, other.CheckKey)
	preferred.Code = cmp.Or(preferred.Code, other.Code)
	preferred.Field = cmp.Or(preferred.Field, other.Field)
	preferred.Subject = cmp.Or(preferred.Subject, other.Subject)
	preferred.Place = cmp.Or(preferred.Place, other.Place)
	preferred.FindingType = cmp.Or(preferred.FindingType, other.FindingType)
	preferred.Expected = cmp.Or(preferred.Expected, other.Expected)
	preferred.Actual = cmp.Or(preferred.Actual, other.Actual)
	preferred.Wrong = cmp.Or(preferred.Wrong, other.Wrong)
	preferred.Correct = cmp.Or(preferred.Correct, other.Correct)
	preferred.Evidence = mergeAuditIssueCitations(preferred.Evidence, other.Evidence, false)
	preferred.ReviewLocations = mergeIssueReviewLocations(first.ReviewLocations, second.ReviewLocations)
	if advice := issueAdvice(other.Message); advice != "" && !strings.Contains(preferred.Message, advice) {
		addTerminalIssueAdvice(&preferred, advice)
	}
	return preferred
}

// issueAdvice 用途 从问题复述中提取补正建议。
// 参数 message 为问题原文。
// 返回值 含补正措辞的建议文本，没有时为空。
func issueAdvice(message string) string {
	if marker := issueAdviceMarker.FindStringIndex(message); marker != nil {
		// 从首处建议读取，以保留此前归并后追加在它之后的补正说明。
		return strings.TrimSpace(message[marker[1]:])
	}
	return ""
}

// isGenericSummaryIssue 用途 判断是否为没有具体核对内容的摘要复述。
// 参数 issue 为终审问题。
// 返回值 无来源依据且只有通用措辞时为真。
func isGenericSummaryIssue(issue Issue) bool {
	if issue.Source != "summary" || len(issue.Evidence) != 0 {
		return false
	}
	message := strings.TrimSpace(issue.Message)
	return slicesContainsString(genericSummaryIssues, message)
}

// slicesContainsString 用途 判断字符串是否在列表中。
func slicesContainsString(items []string, target string) bool {
	for _, item := range items {
		if item == target {
			return true
		}
	}
	return false
}
