package filingaudit

import (
	"regexp"
	"slices"
	"strings"
)

var unitNameRecapHeading = regexp.MustCompile(`^(?:备案表)?(?:表一01)?单位名称`)
var sameUnitDirectoryRecap = regexp.MustCompile(
	`^(?:与|和|同)(?:封面备案单位(?:和|与|及)?)?(?:系统绑定|本地单位|系统)?名录(?:单位)?(?:名称)?(?:一致|相同|相符)$`)

const verifiedUnitNameSummary = "【已核对】备案表表一 01 实填单位名称与本次绑定单位名录一致。"

// reconcileUnitSelectionPublishedSummary 用途 在本次同法人查验后收拢已发布的重复和正向说明。
// 参数 check 为单位规则，rows 为同表两栏，name 为已核名称，receipts 为本次字段回执。
// 返回值 无。独立问题、不同法人和尚无实填卡的说明继续保留。
func reconcileUnitSelectionPublishedSummary(check *Result, rows [2]unitSelectionRow, name identityFieldReading,
	receipts []AuditSubcheck,
) {
	if unitSelectionHasProofCard(check, rows[0]) && unitSelectionHasProofCard(check, rows[1]) {
		checkedMarks := unitSelectionHasCheckedMark(rows[0], receipts) && unitSelectionHasCheckedMark(rows[1], receipts)
		reconcileJointUnitSelectionProof(check, rows, name, name.text, checkedMarks)
	}
	for _, row := range rows {
		if unitSelectionHasProofCard(check, row) && unitSelectionHasCheckedMark(row, receipts) {
			foldPublishedUnitSelectionProof(check, row, name)
		}
	}
	lines := protectionMessageLines(check.Message)
	remaining := slices.DeleteFunc(slices.Clone(lines), func(line string) bool {
		text := unitNameRecapHeading.ReplaceAllString(auditIssueTextKey(line), "")
		rest, matched := strings.CutPrefix(text, comparable(name.text))
		return matched && sameUnitDirectoryRecap.MatchString(rest)
	})
	if len(remaining) == len(lines) {
		return
	}
	if !slices.Contains(remaining, verifiedUnitNameSummary) {
		// 名称回执确认表一01和单位名录。封面结论仍由其已有原件依据承担。
		remaining = append(remaining, verifiedUnitNameSummary)
	}
	check.Message = strings.Join(remaining, "\n")
}

// unitSelectionHasProofCard 用途 验证已发布的本地待核确实带该栏实填引用。
// 参数 check 为终态单位规则，row 为当前表中对应实填。
// 返回值 单一且完整的局部原件已有同范围主卡时为真。
func unitSelectionHasProofCard(check *Result, row unitSelectionRow) bool {
	return unitSelectionReady(row) && slices.ContainsFunc(check.findings, func(finding reviewFinding) bool {
		return finding.Kind == "pending" && finding.Source == "local_rules" &&
			unitSelectionFindingInScope(finding, row, identityFieldReading{})
	})
}

// unitSelectionHasCheckedMark 用途 检查这一物理选项已由当前适用字段回执读全。
// 参数 row 为唯一候选栏，receipts 为当前材料的字段回执。
// 返回值 唯一已核回执与同栏实填存在精确原文匹配时为真。
func unitSelectionHasCheckedMark(row unitSelectionRow, receipts []AuditSubcheck) bool {
	matched := false
	for _, receipt := range receipts {
		if receipt.RuleID != UnitInformationRuleID || receipt.Key != row.field.key ||
			!slices.ContainsFunc(receipt.Evidence, func(ref Evidence) bool {
				return ref.materialKey() == row.marks[0].materialKey()
			}) {
			continue
		}
		if matched || receipt.Status != "checked" || len(receipt.Evidence) != 1 ||
			!issueEvidenceMatches(receipt.Evidence, row.marks, true) {
			return false
		}
		matched = true
	}
	return matched
}

// foldPublishedUnitSelectionProof 用途 将挂在已读勾选字段上的同法人业务缺证归回原文主卡。
// 参数 check 为终态规则，row 为已有已核回执和主卡的实填，name 为本次名录已核单位。
// 返回值 无。保留多选、外部确证冲突、其他实体范围和独立待核。
func foldPublishedUnitSelectionProof(check *Result, row unitSelectionRow, name identityFieldReading) {
	var obsolete []string
	original := check.findings
	check.findings = slices.DeleteFunc(slices.Clone(original), func(finding reviewFinding) bool {
		if finding.Source == "local_rules" || (finding.Kind != "pending" && finding.Kind != "compare") ||
			!terminalUnitSubjectMatches(finding.Subject, name) ||
			!unitSelectionFindingInScope(finding, row, name) ||
			!publishedUnitSelectionProofRecap(finding.Text, row, name) {
			return false
		}
		obsolete = append(obsolete, auditIssueTextKey(finding.Text))
		return true
	})
	if len(obsolete) == 0 {
		return
	}
	lines := slices.DeleteFunc(protectionMessageLines(check.Message), func(line string) bool {
		key := auditIssueTextKey(line)
		return slices.Contains(obsolete, key) && !slices.ContainsFunc(check.findings, func(finding reviewFinding) bool {
			return auditIssueTextKey(finding.Text) == key
		})
	})
	check.Message = strings.Join(lines, "\n")
}

// publishedUnitSelectionProofRecap 用途 分别验证同栏位置、原件选项、法人和独立缺证语义。
// 参数 message 为模型的单栏说明，row、name 为当前同范围原件事实。
// 返回值 只陈述这一法人登记性质或所属行业尚需复核时为真。
func publishedUnitSelectionProofRecap(message string, row unitSelectionRow, name identityFieldReading) bool {
	before, after, found := strings.Cut(unitSelectionComparisonText(auditIssueTextKey(message)),
		unitSelectionComparisonText(row.marks[0].Quote))
	if !found {
		return false
	}
	matchesField := unitTypeRecapStart.MatchString(before) && row.field.ordinal == "12" ||
		industryRecapStart.MatchString(before) && row.field.ordinal == "13"
	lead, tail, hasName := strings.Cut(after, comparable(name.text))
	if !matchesField || !hasName || !unitSelectionMissingProofPrefix(lead) {
		return false
	}
	reason := lead + tail
	scope := "登记"
	if row.field.ordinal == "13" {
		scope = "行业"
	}
	return strings.Contains(reason, scope) && unitSelectionReviewReason(reason)
}

// terminalUnitSubjectMatches 用途 确认原意见主体未指向其他法人。
// 参数 subject 为意见声明的主体，name 为绑定名录且已核的本表名称。
// 返回值 无单独主体说明或主体确为本表法人时为真。
func terminalUnitSubjectMatches(subject string, name identityFieldReading) bool {
	return subject == "" || comparable(subject) == comparable(name.text)
}
