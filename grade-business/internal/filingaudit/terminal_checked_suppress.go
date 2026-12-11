package filingaudit

import (
	"regexp"
	"slices"
	"strings"
)

// checkedPendingTopics 记录本地已检查子项覆盖的事实主题。
var (
	finalGradePendingPattern = regexp.MustCompile("(未见|未定位|待核对|待调阅|需核对).*(最终(?:安全保护)?等级|R14)|(最终(?:安全保护)?等级|R14).*(未见|未定位|待核对|待调阅|需核对)")
	personPendingPattern     = regexp.MustCompile("(R05|主管人员).*(姓名|比对)|姓名.*(R05|主管人员)")
	formDatePendingPattern   = regexp.MustCompile("定级时间.*填表日期|填表日期.*定级时间")
	objectNamePendingPattern = regexp.MustCompile("(定级对象名称|系统名称).*(核对|比对|一致)")
)

// suppressCheckedPendingIssues 用途 丢弃已被本地已检查子项证实、却仍以待核发布的重复事项。
// 参数 issues 为归并后的终审问题，coverage 为同批子项回执。
// 返回值 不再包含与已检查回执矛盾的事项；不同对象的待核、明确缺陷与人工意见保持不变。
func suppressCheckedPendingIssues(issues []Issue, coverage *Coverage) []Issue {
	if coverage == nil || len(coverage.Subchecks) == 0 {
		return issues
	}
	checked := make(map[string][]Evidence)
	for _, subcheck := range coverage.Subchecks {
		if subcheck.Status != "checked" || subcheck.partial {
			continue
		}
		topic := checkedSubcheckTopic(subcheck)
		if topic == "" {
			continue
		}
		key := suppressionTopicKey(subcheck.RuleID, topic)
		checked[key] = append(checked[key], subcheck.Evidence...)
	}
	if len(checked) == 0 {
		return issues
	}
	return slices.DeleteFunc(issues, func(issue Issue) bool {
		// 明确缺陷和人工意见永远不能被“已检查”兜底回执吞掉。
		if issue.Status != "pending" || issue.Source == "human" || issue.Kind == "defect" {
			return false
		}
		topic := pendingIssueTopic(issue)
		refs, covered := checked[suppressionTopicKey(issue.RuleID, topic)]
		if topic == "" || !covered {
			return false
		}
		// 有检查点的待核全部由位置字典处理，标题相近不能证明职责一致。
		if issue.CheckKey != "" || issue.Field != "" {
			return false
		}
		// 无原件的历史回执只代表同样无原件的旧主题摘要。
		if len(refs) == 0 {
			return len(issue.Evidence) == 0
		}
		return len(issue.Evidence) != 0 && issueEvidenceMatches(issue.Evidence, refs, false)
	})
}

// checkedSubcheckTopic 用途 从已检查子项标题识别它覆盖的事实主题。
// 参数 subcheck 为一条状态为 checked 的子项回执。
// 返回值 事实主题；不是可抑制主题时为空。
func checkedSubcheckTopic(subcheck AuditSubcheck) string {
	title := subcheck.Title
	switch {
	case strings.Contains(title, "最终安全保护等级") || strings.Contains(title, "最终等级"):
		return "final_grade"
	case strings.Contains(title, "R05") || strings.Contains(title, "主管人员"):
		return "person_name"
	case strings.Contains(title, "定级时间与填表日期"):
		return "form_dates"
	case strings.Contains(title, "定级对象名称"):
		return "object_name"
	case strings.Contains(title, "表五") && (strings.Contains(title, "不适用") || strings.Contains(title, "适用性")):
		return "table5_applicability"
	}
	return ""
}

// pendingIssueTopic 用途 识别待核事项对应的事实主题。
// 参数 issue 为终审问题。
// 返回值 事实主题；无法归入已检查主题时为空。
func pendingIssueTopic(issue Issue) string {
	message := issue.Message
	switch {
	case finalGradePendingPattern.MatchString(message):
		return "final_grade"
	case personPendingPattern.MatchString(message):
		return "person_name"
	case formDatePendingPattern.MatchString(message):
		return "form_dates"
	case objectNamePendingPattern.MatchString(message):
		return "object_name"
	case strings.Contains(message, "表五") && strings.Contains(message, "不适用"):
		return "table5_applicability"
	}
	return ""
}

// suppressionTopicKey 用途 把规则与事实主题组合成抑制键，避免不同规则的相同主题互相覆盖。
func suppressionTopicKey(ruleID, topic string) string {
	if ruleID == "" {
		return topic
	}
	return ruleID + "|" + topic
}
