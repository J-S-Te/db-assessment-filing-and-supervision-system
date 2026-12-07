package filingaudit

import (
	"regexp"
	"strings"
)

// 规则归属约定见 docs/audit-rule-relationships.md：
// 表五归用章与备案证明组，表六归承载数据，单位与日期字段问题归各自规则。

var (
	// unitScopePattern 匹配挂在责任主体规则下的单位名称或信用代码矛盾。
	unitScopePattern = regexp.MustCompile("统一社会信用代码|单位名称[^，。；]{0,24}(不一致|矛盾|不符)|(不一致|矛盾|不符)[^，。；]{0,24}单位名称")
	// dateScopePattern 匹配挂在责任主体规则下的日期矛盾。
	dateScopePattern = regexp.MustCompile("(定级时间|填表日期|投入运行日期|报告落款日期)[^，。；]{0,24}(不一致|矛盾|倒挂|早于|晚于)")
)

// IssueScopeViolation 用途 判断问题是否违反规则归属约定。
// 参数 issue 为待发布的问题记录。
// 返回值 违反时返回应归属的规则标识；符合约定时返回空字符串。
func IssueScopeViolation(issue Issue) string {
	if resolve := issueScopeResolverFor(issue.RuleID); resolve != nil {
		if actual := resolve(issue.Message); actual != issue.RuleID {
			return actual
		}
	}
	return ""
}

// NormalizeIssueAttribution 用途 按规则归属约定把越界问题改挂到归属规则。
// 参数 issue 为尚未生成标识的问题记录。
// 返回值 改挂后的问题；未命中约定时原样返回。
// 约束 必须在 IdentifyIssue 之前调用，保证标识与最终规则一致。
func NormalizeIssueAttribution(issue Issue) Issue {
	if rule := IssueScopeViolation(issue); rule != "" {
		issue.RuleID = rule
	}
	return issue
}

// ApplyTableApplicability 用途 按备案最终等级过滤不适用的表五与表六问题。
// 参数 issues 为已发布问题，level 为最终安全保护等级，0 表示等级未知。
// 返回值 过滤后的问题；等级未知时原样返回。
// 约束 表五要求第三级及以上，表六要求第二级及以上。
func ApplyTableApplicability(issues []Issue, level int) []Issue {
	if level <= 0 || len(issues) == 0 {
		return issues
	}
	out := make([]Issue, 0, len(issues))
	for _, issue := range issues {
		// 已确认的缺陷不随等级适用性丢弃，只有待核事项按"不适用"收掉。
		if issue.Status != "confirmed" {
			if level < 3 && strings.Contains(issue.Message, "表五") {
				continue
			}
			if level < 2 && strings.Contains(issue.Message, "表六") {
				continue
			}
		}
		out = append(out, issue)
	}
	return out
}

// FilingLevel 用途 把备案表记录的等级文本转成数值，供适用性过滤使用。
// 参数 raw 为数据库中的等级文本。
// 返回值 1–5 的等级；空值或无法识别时返回 0。
func FilingLevel(raw string) int {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0
	}
	level := 0
	for _, ch := range raw {
		if ch < '0' || ch > '9' {
			return 0
		}
		level = level*10 + int(ch-'0')
	}
	if level < 1 || level > 5 {
		return 0
	}
	return level
}
