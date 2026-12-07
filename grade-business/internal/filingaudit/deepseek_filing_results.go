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
	var verifiedEvidence, fieldEvidence evaluation
	remainingFailure := slices.ContainsFunc(result.findings, func(finding reviewFinding) bool {
		return finding.Kind == "defect" || finding.Kind == "cross_defect"
	})
	correctedFailure, pending := false, false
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
			if result.RuleID == carriedDataRuleID && isCarriedDataPairField(finding.Field) &&
				len(finding.Evidence) != 0 {
				result.findings = mergeReviewFindings(result.findings, []reviewFinding{finding})
			}
		}
		corrected = append(corrected, label+finding.Text)
		if finding.Field == filingObjectField || finding.Field == reportConclusionNameField {
			fieldEvidence.addEvidence(finding.Evidence...)
		} else {
			verifiedEvidence.addEvidence(finding.Evidence...)
		}
	}
	if len(fieldEvidence.Evidence) != 0 {
		for _, finding := range result.findings {
			fieldEvidence.addEvidence(finding.Evidence...)
		}
		fieldEvidence.addEvidence(verifiedEvidence.Evidence...)
		if len(remaining) != 0 {
			fieldEvidence.addEvidence(result.Evidence...)
		}
		result.Evidence = fieldEvidence.Evidence
	} else {
		result.Evidence = mergeProvenIssues(result, Result{Evidence: verifiedEvidence.Evidence}).Evidence
	}
	switch {
	case correctedFailure:
		result.Status = "fail"
	case !remainingFailure && (result.Status == "fail" || pending && result.Status == "pass"):
		result.Status = "manual"
	}
	result.Message = strings.Join(deduplicateAuditLines(append(remaining, corrected...)), "\n")
	return result
}

// deduplicateAuditLines 用途 保留同一规则内首次出现且意思相同的说明。
// 参数 lines 为同轮核验后的逐条意见。
// 返回值 去掉编号和核实措辞造成的重复后的说明。
func deduplicateAuditLines(lines []string) []string {
	seen := make(map[string]bool)
	var unique []string
	for _, line := range lines {
		key := auditIssueTextKey(line)
		if line != "" && !seen[key] {
			unique = append(unique, line)
			seen[key] = true
		}
	}
	return unique
}

// finalizeFilingResults 用途 在前序与终审结果合并后再次应用会修正缺项误读的原件规则。
// 参数 results、sources 为已合并的审核结论及本备案的可定位证据。
// 返回值 无，确认的缺陷和各自出处随核对结果保留。
func finalizeFilingResults(results []Result, sources []preparedSource) {
	index := indexPreparedSources(sources)
	for i, result := range results {
		var changes []filingAdjustment
		var findings []reviewFinding
		for _, finding := range result.findings {
			if finding.ForRule != "" {
				findings = append(findings, finding)
				continue
			}
			if finding.Source != "local_rules" {
				if verified, ok := scopedFilingFinding(result.RuleID, finding, index); ok {
					changes = append(changes, filingAdjustment{finding.Text, verified})
					finding = verified
				}
			}
			if finding.Kind != "checked" || finding.Source == subsystemRowReviewSource ||
				result.RuleID == "assets" && topologyCheckedFinding(finding) ||
				result.RuleID == "classification_date" && verifiedCrossDateFinding(finding) {
				findings = append(findings, finding)
			}
		}
		result.findings = mergeReviewFindings(nil, findings)
		changes = append(changes, unstructuredFilingAdjustments(result, index, true)...)
		result = reconcileFilingResult(result, changes)
		result = guardIdentityMessage(result)
		result = guardAuditReviewScope(result)
		clearResolvedDatePending(&result)
		result.Message = strings.Join(deduplicateAuditLines(protectionMessageLines(result.Message)), "\n")
		results[i] = guardFilingCertificateStatus(guardUnusedBigData(result, index), index)
	}
	PublishRoutedAuditFacts(results)
	guardCertificateAdoptionConflicts(results, index)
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
// 参数 result 为单项结果，index 为本次可引用证据，structured 表示同项是否另有结构化发现。
// 返回值 可替换的独立意见，其他原文原样保留。
func unstructuredFilingAdjustments(result Result, index map[string]preparedSource, structured bool) []filingAdjustment {
	var changes []filingAdjustment
	for _, line := range protectionMessageLines(result.Message) {
		if outdatedAuditReviewClaim(result.RuleID, "", line, false) {
			continue
		}
		if result.RuleID == carriedDataRuleID {
			if adjustment, handled := unstructuredCarriedDataPair(result, line, index); handled {
				if adjustment.finding.Kind != "" {
					changes = append(changes, adjustment)
				}
				continue
			}
		}
		field := reviewFilingField(result.RuleID, line)
		materialField := materialChecklistField(line)
		if materialField != "" && result.Status == "fail" {
			field = materialField
		}
		alwaysVerify := materialField != "" || field == filingCoverDatesField || field == "district_code" ||
			field == filingDataCaptionField || field == "cloud_certificate_content" || result.RuleID == filingObjectField ||
			field == reportConclusionNameField || field == interconnectionConsistencyField ||
			len(filingDetailReviewFields(result.RuleID, line)) > 0
		if field == "" || structured && !alwaysVerify {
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
		if verified, ok := scopedFilingFinding(result.RuleID, finding, index); ok &&
			(len(verified.Evidence) != 0 || alwaysVerify) {
			changes = append(changes, filingAdjustment{original: line, finding: verified})
		}
	}
	return changes
}
