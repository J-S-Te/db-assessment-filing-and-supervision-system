package filingaudit

import (
	"slices"
	"strings"
)

type filingAdjustment struct {
	original string
	finding  reviewFinding
}

// reconcileFilingResult 用途 将原件确认的字段结论用于公开结果，同时保留同项独立问题。
// 参数 result、adjustments 为初步结果及可证实、可定位的字段校正。
// 返回值 保留有效证据及必要待核事项的最终结果。
func reconcileFilingResult(result Result, adjustments []filingAdjustment) Result {
	if len(adjustments) == 0 {
		return result
	}
	lines := protectionMessageLines(result.Message)
	var corrected, remaining []string
	remainingFailure, correctedFailure, pending := false, false, false
	for _, line := range lines {
		if line == invalidEvidenceMessage || slices.ContainsFunc(adjustments, func(change filingAdjustment) bool {
			return filingAdjustmentMatches(result.RuleID, line, change)
		}) {
			continue
		}
		remaining = append(remaining, line)
		remainingFailure = remainingFailure || result.Status == "fail" && !protectionPendingLine(line) && !skipIssueLine(line)
	}
	for _, change := range adjustments {
		finding := change.finding
		label := "【已核对】"
		switch finding.Kind {
		case "defect", "cross_defect":
			correctedFailure = true
			label = "【明确缺陷】"
		case "pending", "compare":
			pending = true
			label = "【待核实】"
		}
		corrected = append(corrected, label+finding.Text)
		result.Evidence = mergeProvenIssues(result, Result{Evidence: finding.Evidence}).Evidence
	}
	switch {
	case correctedFailure:
		result.Status = "fail"
	case !remainingFailure && (result.Status == "fail" || pending && result.Status == "pass"):
		result.Status = "manual"
	}
	result.Message = strings.Join(deduplicateProtectionLines(append(remaining, corrected...)), "\n")
	return result
}

// filingAdjustmentMatches 用途 确定旧式结论行与格式化字段判断是否属于同一问题。
// 参数 rule、line、change 为规则、原始结论行及一次校正。
// 返回值 可以替换该结论行时为真。
func filingAdjustmentMatches(rule, line string, change filingAdjustment) bool {
	if reviewFilingField(rule, line) == change.finding.Field {
		return true
	}
	if change.original == "" {
		return false
	}
	plain, original := comparable(line), comparable(change.original)
	return plain != "" && original != "" &&
		(strings.Contains(plain, original) || strings.Contains(original, plain))
}

// unstructuredFilingAdjustments 用途 用原件核对未返回结构化事项的旧格式关键结论。
// 参数 result 为单项结果，index 为本次可引用证据。
// 返回值 可替换的独立意见，其他原文原样保留。
func unstructuredFilingAdjustments(result Result, index map[string]preparedSource) []filingAdjustment {
	var changes []filingAdjustment
	for _, line := range protectionMessageLines(result.Message) {
		field := reviewFilingField(result.RuleID, line)
		if field == "" {
			continue
		}
		kind := "pending"
		if result.Status == "fail" && !protectionPendingLine(line) && !skipIssueLine(line) {
			kind = "defect"
		}
		if result.Status == "pass" || result.Status == "not_applicable" {
			kind = "checked"
		}
		finding := reviewFinding{Kind: kind, Field: field, Text: line, Evidence: result.Evidence}
		if verified, ok := scopedFilingFinding(result.RuleID, finding, index); ok && len(verified.Evidence) != 0 {
			changes = append(changes, filingAdjustment{original: line, finding: verified})
		}
	}
	return changes
}
