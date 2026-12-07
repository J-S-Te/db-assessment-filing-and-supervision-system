package filingaudit

import (
	"regexp"
	"slices"
	"strings"
)

var filingNarrativeGrade = regexp.MustCompile(`第[一二三四五1-5]级`)

// unitSelectionNeedsProof 用途 识别缺少登记依据的单位类型或行业是否选对的意见。
// 参数 issue 为机器生成的单位审核事项。
// 返回值 单独的登记依据待核为真；已有证据的漏填、多选及其他字段问题保留原结论。
func unitSelectionNeedsProof(issue Issue) bool {
	if issue.RuleID != UnitInformationRuleID || issue.Status != "confirmed" ||
		issue.Source == "human" || issue.Source == "local_rules" ||
		issue.Field != "" && !unitSelectionFieldMatches(issue.Field, unitTypeSelection) &&
			!unitSelectionFieldMatches(issue.Field, unitIndustrySelection) {
		return false
	}
	if len(jointUnitSelectionProofParts(issue.Message)) > 0 {
		return !containsOne(issue.Message, []string{"不一致", "不相符", "已证实", "确认错选", "实质冲突"})
	}
	return containsOne(issue.Message, []string{"单位类型", "行业类别", "行业类型"}) &&
		containsOne(issue.Message, []string{
			"登记依据不足", "行业关联依据不足", "可能不符", "无法确认登记", "需按法人登记",
		}) && !containsOne(issue.Message, []string{
		"信用代码", "单位名称", "隶属关系", "行政区划",
		"多选", "同时勾选", "漏选", "未勾选", "未填写", "应单选", "只允许单选",
	})
}

// sameScopedFilingIssue 用途 归并有相同等级差异或存储矛盾出处的机器问题。
// 参数 first、second 为同一规则及结论下的两条机器事项。
// 返回值 相同的具体原文事实可定位到同一原件或同一对材料时为真。
func sameScopedFilingIssue(first, second Issue) bool {
	if !compatibleIssueLabel(first.Code, second.Code) || !compatibleIssueLabel(first.Place, second.Place) {
		return false
	}
	if first.Status == "pending" {
		return samePendingStorageComparison(first, second)
	}
	if first.Status != "confirmed" || !sameIssueMaterial(first.Evidence, second.Evidence) {
		return false
	}
	if compare := filingIssueComparatorFor(first.RuleID); compare != nil {
		return compare(first, second)
	}
	return false
}

// samePendingStorageComparison 用途 合并重复发布的同一双侧存储核验缺口。
// 参数 first、second 为同规则及状态的当前问题。
// 返回值 完整共用一对原件引文且补充引文不涉及其他材料时为真。
func samePendingStorageComparison(first, second Issue) bool {
	text := issueConsolidationText(storageComparisonPending)
	if first.RuleID != carriedDataRuleID || first.Field != dataStorageField || second.Field != dataStorageField ||
		issueConsolidationText(first.Message) != text || issueConsolidationText(second.Message) != text {
		return false
	}
	left, right := storageComparisonIssueEvidence(first.Evidence), storageComparisonIssueEvidence(second.Evidence)
	if len(left) != 2 || len(right) != 2 || left[0].materialKey() == left[1].materialKey() ||
		!issueEvidenceMatches(left, right, true) || !issueEvidenceMatches(right, left, true) {
		return false
	}
	return !slices.ContainsFunc(slices.Concat(first.Evidence, second.Evidence), func(ref Evidence) bool {
		return ref.materialKey() != left[0].materialKey() && ref.materialKey() != left[1].materialKey()
	})
}

// storageComparisonIssueEvidence 用途 从存储待核引文中分离只说明流转角色的同案背景。
// 参数 refs 为该张待核中的原始引文。
// 返回值 用于同一存储缺口核对的引文，展示仍保留全部可定位原文。
func storageComparisonIssueEvidence(refs []Evidence) []Evidence {
	return slices.DeleteFunc(slices.Clone(refs), func(ref Evidence) bool {
		quote := comparable(ref.Quote)
		return ref.Kind == "" && (strings.HasPrefix(quote, "数据来源单位") || strings.HasPrefix(quote, "数据流出单位"))
	})
}

// sameIssueMaterial 用途 排除涉及多个不同附件或合订范围的候选问题。
// 参数 first、second 为两条问题各自引用的原件证据。
// 返回值 双方全部引文都指向同一份原件时为真。
func sameIssueMaterial(first, second []Evidence) bool {
	if len(first) == 0 || len(second) == 0 || first[0].AttachmentID == "" {
		return false
	}
	source := first[0].materialKey()
	return !slices.ContainsFunc(slices.Concat(first, second), func(ref Evidence) bool {
		return ref.materialKey() != source
	})
}

// businessMatrixIssueGrades 用途 从底纹与正文矛盾的描述中取出实际等级和正文等级。
// 参数 message 为报告业务信息矩阵的机器问题描述。
// 返回值 仅在两侧等级按明确顺序出现且不相同时返回有效等级对。
func businessMatrixIssueGrades(message string) [2]string {
	if !containsOne(message, []string{"表一", "R09", "业务信息"}) ||
		!containsOne(message, []string{"底纹", "涂灰", "标灰", "涂黑"}) ||
		!containsOne(message, []string{"不一致", "冲突", "矛盾"}) ||
		containsOne(message, []string{"表二", "R13", "固定文字"}) {
		return [2]string{}
	}
	matrix, narrative, found := strings.Cut(message, "与正文")
	if !found {
		return [2]string{}
	}
	actual := filingNarrativeGrade.FindAllString(matrix, 2)
	expected := filingNarrativeGrade.FindAllString(narrative, 2)
	if len(actual) != 1 || len(expected) != 1 || levelValue(actual[0]) == levelValue(expected[0]) {
		return [2]string{}
	}
	return [2]string{levelValue(actual[0]), levelValue(expected[0])}
}

// storageExclusion 用途 识别材料中排除存储的数据处理声明。
// 参数 text 为机器意见或对应的原件引文。
// 返回值 明确否定存储或把活动范围限定为传输使用时为真。
func storageExclusion(text string) bool {
	return containsOne(text, []string{
		"不存储", "仅涉及数据传输与使用", "只涉及数据传输与使用", "只说明数据传输与使用",
	})
}

// sameFilingFactQuotes 用途 比对两条问题直接涉及同一事实的实填原文和坐标。
// 参数 first、second 为候选问题，match 筛选当前事实一侧的证据。
// 返回值 双方均有可定位的原文引文，且对应引文完整吻合时为真。
func sameFilingFactQuotes(first, second Issue, match func(string) bool) bool {
	refs := func(issue Issue) []Evidence {
		return slices.DeleteFunc(slices.Clone(issue.Evidence), func(ref Evidence) bool {
			return ref.Kind != "" || !match(ref.Quote)
		})
	}
	left, right := refs(first), refs(second)
	return len(left) != 0 && len(right) != 0 &&
		issueEvidenceMatches(left, right, true) && issueEvidenceMatches(right, left, true)
}
