package filingaudit

import (
	"regexp"
	"slices"
	"strings"
)

var issueTableRef = regexp.MustCompile("表[一二三四五六]|表六\\s*[0-9]{1,2}")
var issueRuleRef = regexp.MustCompile("R[0-9]{2}-[0-9]{2}")

// consolidateSimilarAuditIssues 用途 合并同规则同一事实在逐件、汇总和覆盖阶段产生的不同表述。
// 参数 issues 为已生成的问题卡片。
// 返回值 每个独立事实保留一张卡片，优先保留 confirmed 或 defect 的结论。
func consolidateSimilarAuditIssues(issues []Issue) []Issue {
	merged := make([]Issue, 0, len(issues))
	for _, issue := range issues {
		position := -1
		for index := range merged {
			if similarAuditIssue(merged[index], issue) {
				position = index
				break
			}
		}
		if position < 0 {
			merged = append(merged, issue)
			continue
		}
		merged[position] = mergeSimilarAuditIssue(merged[position], issue)
	}
	return dropDuplicateCoverageIssues(merged)
}

// similarAuditIssue 用途 判断两张卡片是否属于同一规则下的同一事实。
// 参数 first、second 为候选问题卡片。
// 返回值 同规则、同处实际缺陷且字段一致或文字高度相似时为真。
func similarAuditIssue(first, second Issue) bool {
	if first.TerminalFinding || second.TerminalFinding || first.Source == "human" || second.Source == "human" {
		return false
	}
	if same, known := keyedIssueMatch(first, second); known {
		return same
	}
	if first.Kind == "coverage" || second.Kind == "coverage" {
		return first.Kind == "coverage" && second.Kind == "coverage" &&
			first.RuleID == second.RuleID && first.CheckKey == second.CheckKey &&
			sameTerminalIssueOccurrence(first, second) &&
			issueMessageSimilarity(first.Message, second.Message) >= 0.72
	}
	if first.RuleID == "" || first.RuleID != second.RuleID || issueDetailConflict(first.Message, second.Message) {
		return false
	}
	if !sameTerminalIssueOccurrence(first, second) {
		return false
	}
	if first.Field != "" && first.Field == second.Field {
		return true
	}
	return issueMessageSimilarity(first.Message, second.Message) >= 0.55
}

// issueDetailConflict 用途 防止把同规则但不同表项、不同等级条款或不同印章位置的问题合并。
// 参数 first、second 为两条问题说明。
// 返回值 存在明确不同指向时为真。
func issueDetailConflict(first, second string) bool {
	if refsConflict(issueTableRef.FindAllString(first, -1), issueTableRef.FindAllString(second, -1)) {
		return true
	}
	if refsConflict(issueRuleRef.FindAllString(strings.ToUpper(first), -1), issueRuleRef.FindAllString(strings.ToUpper(second), -1)) {
		return true
	}
	if strings.Contains(first, "定级范围") != strings.Contains(second, "定级范围") {
		return true
	}
	for _, pair := range [][2]string{
		{"备案单位", "受理备案单位"},
		{"定级报告", "备案表封面"},
		{"拓扑", "数量"},
	} {
		if strings.Contains(first, pair[0]) != strings.Contains(second, pair[0]) &&
			strings.Contains(first, pair[1]) != strings.Contains(second, pair[1]) {
			return true
		}
	}
	return false
}

// refsConflict 用途 判断两侧明确表项是否完全不同。
// 参数 first、second 为两侧提取到的表项或条款引用。
// 返回值 两侧都有引用且没有交集时为真。
func refsConflict(first, second []string) bool {
	if len(first) == 0 || len(second) == 0 {
		return false
	}
	uniqueFirst := slices.ContainsFunc(first, func(left string) bool {
		return !slices.ContainsFunc(second, func(right string) bool {
			return left == right || strings.Contains(left, right) || strings.Contains(right, left)
		})
	})
	uniqueSecond := slices.ContainsFunc(second, func(right string) bool {
		return !slices.ContainsFunc(first, func(left string) bool {
			return left == right || strings.Contains(left, right) || strings.Contains(right, left)
		})
	})
	return uniqueFirst && uniqueSecond
}

// mergeSimilarAuditIssue 用途 合并真实重复的问题卡片，优先采用确认的详细结论。
// 参数 first、second 为同一事实的两张卡片。
// 返回值 保留首条标识及双方原件和建议的卡片。
func mergeSimilarAuditIssue(first, second Issue) Issue {
	firstConfirmed, secondConfirmed := issueConfirmed(first), issueConfirmed(second)
	preferSecond := !firstConfirmed && secondConfirmed ||
		firstConfirmed == secondConfirmed && len([]rune(second.Message)) > len([]rune(first.Message))
	return mergeTerminalIssue(first, second, preferSecond)
}

// issueConfirmed 用途 判断卡片是否已确认或属于明确缺陷。
// 参数 issue 为问题卡片。
// 返回值 confirmed 或 defect/cross_defect 时为真。
func issueConfirmed(issue Issue) bool {
	return issue.Status == "confirmed" || issue.Kind == "defect" || issue.Kind == "cross_defect"
}

// issueMessageSimilarity 用途 比较两条问题说明的字符二元组相似度。
// 参数 first、second 为问题说明。
// 返回值 0 到 1 的相似度。
func issueMessageSimilarity(first, second string) float64 {
	left, right := issueTextBigrams(first), issueTextBigrams(second)
	if len(left) == 0 || len(right) == 0 {
		return 0
	}
	common := 0
	for token := range left {
		if right[token] {
			common++
		}
	}
	return 2 * float64(common) / float64(len(left)+len(right))
}

// 问题说明规范化使用的固定正则，避免每条问题都重新编译。
var (
	issueParagraphLocation = regexp.MustCompile("第\\s*[0-9一二三四五六七八九十]+\\s*[—\\-至]?\\s*[0-9一二三四五六七八九十]*\\s*段")
	issueTextPunctuation   = regexp.MustCompile("[\\s，。；：、（）()“”'、,.!?;:]+")
)

// issueTextBigrams 用途 规范化问题说明并生成字符二元组集合。
// 参数 message 为问题说明。
// 返回值 去掉状态、编号、段落位置和标点后的二元组。
func issueTextBigrams(message string) map[string]bool {
	message = issueStatusPrefix.ReplaceAllString(message, "")
	message = issueNumber.ReplaceAllString(message, "")
	message = issueParagraphLocation.ReplaceAllString(message, "")
	message = strings.NewReplacer("定级报告", "", "备案表", "", "服务端已保留", "", "怎么处理：", "").Replace(message)
	message = issueTextPunctuation.ReplaceAllString(message, "")
	runes := []rune(strings.ToLower(message))
	if len(runes) < 8 {
		return map[string]bool{string(runes): true}
	}
	result := make(map[string]bool, len(runes)-1)
	for index := 0; index+1 < len(runes); index++ {
		result[string(runes[index:index+2])] = true
	}
	return result
}

// dropDuplicateCoverageIssues 用途 删除已被具体规则问题覆盖的笼统覆盖缺口。
// 参数 issues 为合并后的问题卡片。
// 返回值 保留有独立规则的规则问题和未被覆盖的覆盖缺口。
func dropDuplicateCoverageIssues(issues []Issue) []Issue {
	rules := make(map[string]bool)
	for _, issue := range issues {
		if issue.Kind != "coverage" && issue.RuleID != "" {
			rules[issue.RuleID] = true
		}
	}
	out := make([]Issue, 0, len(issues))
	for _, issue := range issues {
		if issue.Kind == "coverage" && issue.RuleID == "" && issue.CheckKey == "" {
			if rule := coverageRuleHint(issue.Message); rule != "" && rules[rule] {
				continue
			}
		}
		out = append(out, issue)
	}
	return out
}

// coverageRuleHint 用途 将覆盖缺口说明映射到已被具体问题覆盖的规则。
// 参数 message 为覆盖缺口文字。
// 返回值 可明确归属的规则标识，否则为空。
func coverageRuleHint(message string) string {
	message = comparable(message)
	switch {
	case containsOne(message, []string{"主管人员", "r05"}):
		return "responsible_person"
	case containsOne(message, []string{"单位名称", "统一社会信用代码", "单位信息"}):
		return UnitInformationRuleID
	case containsOne(message, []string{"对象归属", "表二01", "表二 01", "r14"}):
		return SystemInformationRuleID
	case containsOne(message, []string{"网络互联", "表二07", "表二 07"}):
		return "business_description"
	case containsOne(message, []string{"表四", "表六"}):
		return "object_number"
	}
	return ""
}
