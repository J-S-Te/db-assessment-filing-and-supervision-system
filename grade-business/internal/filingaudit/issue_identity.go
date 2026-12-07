package filingaudit

import (
	"slices"
	"strconv"
	"strings"
)

// IssueStableKey 用途 生成与措辞无关的问题身份，用于跨批次沿用人工决定。
// 参数 issue 为已发布的问题。
// 返回值 由规则、字段、位置、问题类型和原件锚点组成的稳定键。
// 约束 常规问题不含原始引文，暂无锚点时使用归一化说明。引文复核只按精确标识沿用决定。
func IssueStableKey(issue Issue) string {
	if issue.Field == evidenceLocationIssueField && issue.Source == "local_rules" {
		return evidenceLocationIssueField + "\x00" + issue.ID
	}
	parts := []string{issue.RuleID, issue.CheckKey, issue.Code, issue.Field, issue.Subject, issue.Place, issue.Kind}
	anchors := make([]string, 0, len(issue.Evidence))
	for _, ref := range issue.Evidence {
		anchors = append(anchors, strings.Join([]string{
			ref.AttachmentID, ref.ScopeID, ref.Location, ref.Kind,
			strconv.Itoa(ref.WordAnchor.Paragraph), strconv.Itoa(ref.WordAnchor.Table),
			strconv.Itoa(ref.WordAnchor.Row), strconv.Itoa(ref.WordAnchor.Column),
			ref.VisualRegionID,
		}, "\x1f"))
	}
	slices.Sort(anchors)
	anchors = slices.Compact(anchors)
	parts = append(parts, anchors...)
	if len(anchors) == 0 {
		// 没有原件锚点时，只去掉编号和状态标签，避免同一事实因排版变化换键。
		parts = append(parts, auditIssueTextKey(issue.Message))
	}
	return strings.Join(parts, "\x00")
}

// MatchIssueDecisions 用途 按精确问题标识或稳定身份把旧批次的人工决定映射到新批次。
// 参数 oldIssues、newIssues 为两批问题，decided 为旧批次中已有决定的 issue ID 集合。
// 返回值 旧 issue ID → 新 issue ID；身份不唯一或无法确认时不映射。
func MatchIssueDecisions(oldIssues, newIssues []Issue, decided map[string]bool) map[string]string {
	result := make(map[string]string)
	if len(decided) == 0 {
		return result
	}
	newIDs := make(map[string]bool, len(newIssues))
	newByKey := make(map[string]string, len(newIssues))
	newKeyCount := make(map[string]int, len(newIssues))
	for _, issue := range newIssues {
		if issue.ID == "" {
			continue
		}
		newIDs[issue.ID] = true
		key := IssueStableKey(issue)
		newKeyCount[key]++
		newByKey[key] = issue.ID
	}
	oldKeys := make(map[string]string, len(oldIssues))
	oldKeyCount := make(map[string]int, len(oldIssues))
	for _, issue := range oldIssues {
		if !decided[issue.ID] {
			continue
		}
		key := IssueStableKey(issue)
		oldKeys[issue.ID] = key
		oldKeyCount[key]++
	}
	for oldID, key := range oldKeys {
		if newIDs[oldID] {
			result[oldID] = oldID
			continue
		}
		// 只有新旧两侧都唯一时才按稳定身份迁移，避免把决定挂到同键的其他问题上。
		if oldKeyCount[key] != 1 || newKeyCount[key] != 1 {
			continue
		}
		if newID, ok := newByKey[key]; ok {
			result[oldID] = newID
		}
	}
	return result
}
