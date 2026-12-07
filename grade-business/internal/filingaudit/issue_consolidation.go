package filingaudit

import (
	"regexp"
	"slices"
	"strings"
)

var issueRedactedValue = regexp.MustCompile(`\*{4}|【[^【】\n]*已脱敏】`)

type auditIssueGroup struct {
	item        Issue
	reviewedIDs []string
}

// ConsolidateAuditIssues 用途 为有明确共同事实和原件的位置生成唯一的机器问题卡片。
// 参数 issues 为按原顺序排列的快照，reviewed 判断旧标识是否已有人工意见，可为空。
// 返回值 保留首条的位置及已有意见标识，已有多份独立意见时逐份保留。
func ConsolidateAuditIssues(issues []Issue, reviewed func(string) bool) []Issue {
	return consolidateAuditIssues(issues, reviewed, false)
}

// consolidateAuditIssues 用途 合并同一问题，新批次额外识别同一原件事实的不同表述。
// 参数 issues、reviewed 为问题快照及意见查询，fresh 表示问题刚从当前审核结果生成。
// 返回值 稳定顺序的问题卡片，历史批次继续使用原有的归并口径。
func consolidateAuditIssues(issues []Issue, reviewed func(string) bool, fresh bool) []Issue {
	if len(issues) == 0 {
		return issues
	}
	groups := make([]auditIssueGroup, 0, len(issues))
	for _, issue := range issues {
		hasOpinion := reviewed != nil && reviewed(issue.ID)
		position := slices.IndexFunc(groups, func(group auditIssueGroup) bool {
			return sameAuditIssueFact(group.item, issue, fresh)
		})
		if position < 0 {
			position = len(groups)
			groups = append(groups, auditIssueGroup{item: issue})
		} else {
			prior := groups[position].item
			if same, _ := keyedIssueMatch(prior, issue); same {
				groups[position].item = mergeIssueFacts(prior, issue)
			} else {
				groups[position].item = mergeAuditIssueCards(prior, issue)
			}
		}
		if hasOpinion {
			groups[position].reviewedIDs = append(groups[position].reviewedIDs, issue.ID)
		}
	}
	result := make([]Issue, 0, len(groups))
	for _, group := range groups {
		if len(group.reviewedIDs) == 0 {
			result = append(result, group.item)
		}
		for _, id := range group.reviewedIDs {
			group.item.ID = id
			result = append(result, group.item)
		}
	}
	return result
}

// sameAuditIssueFact 用途 判断两张机器问题卡片是否明确描述同一问题。
// 参数 first、second 为同批次候选问题，fresh 表示问题刚从当前审核结果生成。
// 返回值 同规则、结论及业务归属一致，且原件和具体事实均对应时为真。
func sameAuditIssueFact(first, second Issue, fresh bool) bool {
	if same, known := keyedIssueMatch(first, second); known {
		return same
	}
	if first.TerminalFinding || second.TerminalFinding {
		return first.TerminalFinding && second.TerminalFinding && first.ID != "" && first.ID == second.ID
	}
	if first.RuleID == "" || first.RuleID != second.RuleID ||
		first.Kind != second.Kind || first.Status != second.Status || first.Source == "human" ||
		second.Source == "human" || first.Kind == "coverage" || len(first.Evidence) == 0 {
		return false
	}
	if !compatibleIssueLabel(first.CheckKey, second.CheckKey) ||
		!compatibleIssueLabel(first.Field, second.Field) ||
		!compatibleIssueLabel(first.Subject, second.Subject) {
		return false
	}
	if fresh && sameScopedFilingIssue(first, second) {
		return true
	}
	if first.Code != second.Code || !compatibleIssueLabel(first.Place, second.Place) {
		return false
	}
	credit, firstValues := issueCreditMismatch(first)
	otherCredit, secondValues := issueCreditMismatch(second)
	if credit != (issueCreditDifference{}) && credit == otherCredit {
		return issueEvidenceMatches(firstValues, secondValues, false) &&
			issueEvidenceMatches(secondValues, firstValues, false)
	}
	// 脱敏后相同的个人号码片段不足以证明机器问题重复。
	text := issueConsolidationText(first.Message)
	return text != "" && !issueRedactedValue.MatchString(text) && text == issueConsolidationText(second.Message) &&
		issueEvidenceMatches(first.Evidence, second.Evidence, true) &&
		issueEvidenceMatches(second.Evidence, first.Evidence, true)
}

// compatibleIssueLabel 用途 判断两条问题的结构化标签是否冲突。
// 参数 first、second 为同一标签在两条记录中的值，摘要可能缺少标签。
// 返回值 一侧缺失或两侧的实际标签相同时为真。
func compatibleIssueLabel(first, second string) bool {
	first, second = normalizeIssuePosition(first), normalizeIssuePosition(second)
	return first == "" || second == "" || first == second
}

// issueConsolidationText 用途 比较同一问题的显示文字，忽略展开时添加的状态和编号。
// 参数 message 为一条已拆分的问题说明。
// 返回值 保留具体文字、数值及有关标点的比较值。
func issueConsolidationText(message string) string {
	message = issueNumber.ReplaceAllString(strings.TrimSpace(message), "")
	message = issueStatusPrefix.ReplaceAllString(message, "")
	return strings.TrimRight(normalizeIssuePosition(message), ".。")
}

// issueEvidenceMatches 用途 检查本侧每条引文在另一侧都有兼容的实际位置。
// 参数 first、second 为两侧的原件依据，exactQuote 表示两侧引用文字也须相同。
// 返回值 附件、范围、位置、原文类型及可用 Word 坐标相符时为真。
func issueEvidenceMatches(first, second []Evidence, exactQuote bool) bool {
	for _, ref := range first {
		anchor := typedIssueAnchor(ref)
		quote := normalizeIssuePosition(ref.Quote)
		if ref.AttachmentID == "" || anchor.location == "" ||
			(quote == "" && ref.VisualRegionID == "") || issueRedactedValue.MatchString(quote) {
			return false
		}
		matched := false
		for _, other := range second {
			if anchor != typedIssueAnchor(other) {
				continue
			}
			if !compatibleIssueWordAnchor(ref.WordAnchor, other.WordAnchor) ||
				!compatibleIssuePDFAnchor(ref.PDFAnchor, other.PDFAnchor) {
				continue
			}
			matched = matched || !exactQuote || quote == normalizeIssuePosition(other.Quote)
		}
		if !matched {
			return false
		}
	}
	return true
}

// compatibleIssueWordAnchor 用途 核对同一展示位置的实际 Word 段落与单元格坐标。
// 参数 first、second 为两侧存在时可信的 Word 坐标。
// 返回值 一侧没有细粒度坐标或双方指向同一原文位置时为真。
func compatibleIssueWordAnchor(first, second WordEvidenceAnchor) bool {
	return first == second || first == (WordEvidenceAnchor{}) || second == (WordEvidenceAnchor{})
}

// compatibleIssuePDFAnchor 用途 防止同一物理页中的独立引文被合并。
// 参数 first、second 为两个 PDF 锚点。
// 返回值 可用坐标或页码未发生冲突时为真。
func compatibleIssuePDFAnchor(first, second PDFEvidenceAnchor) bool {
	if first.Page > 0 && second.Page > 0 && first.Page != second.Page {
		return false
	}
	if first.Normalized.Page > 0 && second.Normalized.Page > 0 {
		return first.Normalized == second.Normalized
	}
	empty := [4]float64{}
	return first.BBox == empty || second.BBox == empty || first.BBox == second.BBox
}

type issueCreditDifference struct {
	actual    string
	directory string
}

var issueCreditCode = regexp.MustCompile(`(?i)\b[0-9A-Z]{18}\b`)

// issueCreditMismatch 用途 从有原件支撑的备案表与名录差异中提取对应的两个实际值。
// 参数 issue 为本地规则或摘要生成的单位信息卡片。
// 返回值 备案表实填和名录代码及值格证据，来源不清或存在多个候选值时为空。
func issueCreditMismatch(issue Issue) (issueCreditDifference, []Evidence) {
	message := strings.ToLower(issue.Message)
	if issue.RuleID != UnitInformationRuleID || issue.Kind != "defect" || issue.Status != "confirmed" ||
		issue.Field != "" && issue.Field != "filing_unit_credit_code" ||
		!strings.Contains(message, "信用代码") ||
		!containsOne(message, []string{"不一致", "不符", "不相符", "不同"}) {
		return issueCreditDifference{}, nil
	}
	matches := issueCreditCode.FindAllStringIndex(message, 3)
	if len(matches) != 2 {
		return issueCreditDifference{}, nil
	}
	first, second := matches[0], matches[1]
	before, between := message[:first[0]], message[first[1]:second[0]]
	actual := filingCreditCodeValue(message[first[0]:first[1]])
	directory := filingCreditCodeValue(message[second[0]:second[1]])
	if !containsOne(between, []string{"名录", "unit.code"}) {
		if !containsOne(before, []string{"名录", "unit.code"}) ||
			!containsOne(between, []string{"备案表", "表一", "实填"}) {
			return issueCreditDifference{}, nil
		}
		actual, directory = directory, actual
	}
	valueRefs := filingCreditValueEvidence(issue.Evidence, actual)
	if actual == directory || len(valueRefs) == 0 {
		return issueCreditDifference{}, nil
	}
	return issueCreditDifference{actual: actual, directory: directory}, valueRefs
}

// filingCreditValueEvidence 用途 取出同一份备案表中引用实填信用代码的原件位置。
// 参数 refs 为该问题的原件依据，actual 为按备案表来源提取的实填代码。
// 返回值 支撑比较的值格证据。同一材料的独立标签仅用于说明栏目，其他依据须明确引用实填代码。
func filingCreditValueEvidence(refs []Evidence, actual string) []Evidence {
	if len(refs) == 0 {
		return nil
	}
	material := refs[0].materialKey()
	values := make([]Evidence, 0, len(refs))
	for _, ref := range refs {
		if ref.materialKey() != material || ref.AttachmentID == "" || ref.Kind != "" ||
			normalizeIssuePosition(ref.Location) == "" {
			return nil
		}
		if auditFieldLabels[strings.TrimPrefix(comparable(ref.Quote), "02")] == "credit" {
			continue
		}
		codes := issueCreditCode.FindAllString(ref.Quote, 2)
		if len(codes) != 1 || filingCreditCodeValue(codes[0]) != actual {
			return nil
		}
		values = append(values, ref)
	}
	return values
}

// mergeAuditIssueCards 用途 合并同一事实的说明、结构化标签和必要定位。
// 参数 first、second 已确认为同一问题，first 的标识保持稳定。
// 返回值 优先保留结构化标签的快照，同一信用代码问题提供一条更正说明。
func mergeAuditIssueCards(first, second Issue) Issue {
	credit, firstValues := issueCreditMismatch(first)
	otherCredit, secondValues := issueCreditMismatch(second)
	isCredit := credit != (issueCreditDifference{}) && credit == otherCredit
	if first.Source == "summary" && second.Source != "summary" {
		first.Source, first.Message = second.Source, second.Message
	}
	if first.CheckKey == "" {
		first.CheckKey = second.CheckKey
	}
	if first.Code == "" {
		first.Code = second.Code
	}
	if first.Field == "" {
		first.Field = second.Field
	}
	if first.Subject == "" {
		first.Subject = second.Subject
	}
	if first.Place == "" {
		first.Place = second.Place
	}
	if isCredit {
		first.Message = "统一社会信用代码与单位名录不一致（备案表实填 " + credit.actual +
			"，单位名录 " + credit.directory + "）。请根据有效登记信息核实正确代码后更正对应记录。"
		first.Evidence, second.Evidence = firstValues, secondValues
	}
	first.Evidence = mergeAuditIssueCitations(first.Evidence, second.Evidence, isCredit)
	first.ReviewLocations = mergeIssueReviewLocations(first.ReviewLocations, second.ReviewLocations)
	return first
}

// mergeIssueReviewLocations 用途 合并同一事实的原件导航并保留已有顺序。
// 参数 first、second 为已确认对应同一事实的两组导航。
// 返回值 保留标注的无重复导航列表。
func mergeIssueReviewLocations(first, second []IssueReviewLocation) []IssueReviewLocation {
	merged := slices.Clone(first)
	for _, ref := range second {
		if !slices.Contains(merged, ref) {
			merged = append(merged, ref)
		}
	}
	return merged
}

// mergeAuditIssueCitations 用途 保留每条必要引文并优先选用带有精确 Word 坐标的定位。
// 参数 first、second 为两组已确认归属的证据，sameCredit 表示同一位置引用同一信用代码。
// 返回值 独立原件位置与必要引文，带完整定位的引用替代信息较少的引用。
func mergeAuditIssueCitations(first, second []Evidence, sameCredit bool) []Evidence {
	merged := make([]Evidence, 0, len(first))
	for _, refs := range [][]Evidence{first, second} {
		for _, ref := range refs {
			position := slices.IndexFunc(merged, func(prior Evidence) bool {
				return typedIssueAnchor(ref) == typedIssueAnchor(prior) &&
					compatibleIssueWordAnchor(ref.WordAnchor, prior.WordAnchor) &&
					compatibleIssuePDFAnchor(ref.PDFAnchor, prior.PDFAnchor) &&
					(sameCredit || normalizeIssuePosition(ref.Quote) == normalizeIssuePosition(prior.Quote))
			})
			if position < 0 {
				merged = append(merged, ref)
				continue
			}
			prior := &merged[position]
			if prior.WordAnchor == (WordEvidenceAnchor{}) {
				prior.WordAnchor = ref.WordAnchor
			}
			if prior.PDFAnchor == (PDFEvidenceAnchor{}) {
				prior.PDFAnchor = ref.PDFAnchor
			}
			if prior.VerificationStatus == "" {
				prior.VerificationStatus = ref.VerificationStatus
			}
		}
	}
	return merged
}
