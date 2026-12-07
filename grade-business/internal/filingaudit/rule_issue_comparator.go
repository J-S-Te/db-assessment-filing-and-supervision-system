package filingaudit

// filingIssueComparator 判断两条确认问题是否指向同一原文事实。
type filingIssueComparator func(Issue, Issue) bool

// ruleFilingIssueComparators 登记可合并的规则专属事实比较器；未登记规则不合并。
var ruleFilingIssueComparators = map[string]filingIssueComparator{
	"protection_level": compareBusinessMatrixIssues,
	"carried_data":     compareCarriedDataIssues,
}

// filingIssueComparatorFor 用途 读取规则的事实比较器。
func filingIssueComparatorFor(ruleID string) filingIssueComparator {
	return ruleFilingIssueComparators[ruleID]
}

func compareBusinessMatrixIssues(first, second Issue) bool {
	grades := businessMatrixIssueGrades(first.Message)
	if grades == [2]string{} || grades != businessMatrixIssueGrades(second.Message) {
		return false
	}
	return sameFilingFactQuotes(first, second, func(quote string) bool {
		return levelValue(quote) == grades[0]
	})
}

func compareCarriedDataIssues(first, second Issue) bool {
	for _, issue := range []Issue{first, second} {
		if !storageExclusion(issue.Message) ||
			!containsOne(issue.Message, []string{"不一致", "矛盾", "冲突"}) {
			return false
		}
	}
	return sameFilingFactQuotes(first, second, storageExclusion) &&
		sameFilingFactQuotes(first, second, func(quote string) bool {
			return !storageExclusion(quote) &&
				containsOne(quote, []string{"存储量", "存储在", "保存于", "保存了", "修改记录"})
		})
}
