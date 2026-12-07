package filingaudit

import "slices"

const gradeCoverRuleID = "protection_level"

// gradeCoveragePlan 用途 按报告原件登记本批跨材料等级核对的逐项义务。
// 参数 docs 为当前输入快照已分辨的主材料。
// 返回值 按原件和子项分别登记的执行回执，未返回时显示为执行未完成。
func gradeCoveragePlan(docs []Document) []AuditSubcheck {
	if !slices.ContainsFunc(docs, func(doc Document) bool { return doc.Kind == form }) {
		return nil
	}
	var plan []AuditSubcheck
	for _, doc := range docs {
		if doc.Kind != report {
			continue
		}
		for _, obligation := range gradeComparisonObligations {
			plan = append(plan, newGradeCoverageItem(doc, obligation.id, obligation.label))
		}
		for _, obligations := range gradeNarrativeObligations {
			for _, obligation := range obligations {
				plan = append(plan, newGradeCoverageItem(doc, obligation.id, obligation.label))
			}
		}
	}
	return plan
}

// newGradeCoverageItem 用途 记录没有收到合格回执时该义务的初始执行状态。
// 参数 doc、key、title 为报告原件、逐项标识和审核名称。
// 返回值 可定位到相应报告的执行缺项记录。
func newGradeCoverageItem(doc Document, key, title string) AuditSubcheck {
	item := AuditSubcheck{RuleID: gradeCoverRuleID, Key: key, Title: title, Status: "execution_failed",
		Message: "未取得该项通过核验的执行回执", Evidence: []Evidence{redactEvidence(doc.evidenceAt("", ""))}}
	setFieldOccurrence(&item, doc, "")
	return item
}

// gradeCoverageApply 用途 只接受同原件范围且来自已核等级协议的逐项回执。
// 参数 plan、checks 为当前登记清单及按原件取得的规则结果。
// 返回值 无。同一义务已有证据冲突时保留待核，执行缺项不会覆盖已经核验的回执。
func gradeCoverageApply(plan []AuditSubcheck, checks []Result) {
	for _, result := range checks {
		if result.RuleID != gradeCoverRuleID {
			continue
		}
		for _, finding := range result.findings {
			if finding.AuditScope == "" {
				continue
			}
			for i := range plan {
				item := &plan[i]
				if item.Key != finding.Field || item.ScopeKey != finding.AuditScope {
					continue
				}
				applyGradeCoverageFinding(item, finding)
				break
			}
		}
	}
}

// applyGradeCoverageFinding 用途 在同批补查时合并同一等级义务的有效结果。
// 参数 item、finding 为当前覆盖条目及新获得的已核子项。
// 返回值 无。两份已有依据的回执互相矛盾时保留待核及双方原文。
func applyGradeCoverageFinding(item *AuditSubcheck, finding reviewFinding) {
	status := subcheckFindingStatus(finding.Kind)
	if item.finding.Kind == "compare" {
		return
	}
	hasConclusion := item.Status == "checked" || item.Status == "issue_found"
	if hasConclusion {
		if status == "insufficient_evidence" || status == item.Status {
			return
		}
		item.Status = "insufficient_evidence"
		item.Message = "该项已核回执结论冲突，需按双方原文重新核对"
		item.Evidence = slices.Concat(item.Evidence, finding.Evidence)
		item.finding.Kind = "compare"
		return
	}
	item.Status, item.Message = status, finding.Text
	if len(finding.Evidence) != 0 {
		item.Evidence = slices.Clone(finding.Evidence)
	}
}

// collectGradeCoverage 用途 在终审改写规则摘要前收集跨材料原始逐项回执。
// 参数 plan、files 为已登记的义务及持有原件定位的跨材料结果。
// 返回值 可持久化的逐项执行状态。
func collectGradeCoverage(plan []AuditSubcheck, files []reviewedDocument) []AuditSubcheck {
	for _, file := range files {
		gradeCoverageApply(plan, file.checks)
	}
	return plan
}

// publishGradeCoverage 用途 将等级回执并入已发布字段台账，同一已定位最终等级只计一次。
// 参数 planned、grade、docs 为现有字段、等级回执及可定位到附件的当前材料。
// 返回值 保留原字段顺序及原件定位的覆盖回执。
func publishGradeCoverage(planned, grade []AuditSubcheck, docs []Document) []AuditSubcheck {
	for _, entry := range grade {
		if entry.Key == gradeComparisonObligations[2].id && gradeCoveredByLocalFinal(planned, entry) {
			continue
		}
		for _, doc := range docs {
			if doc.Kind == report && fieldSubcheckScope(doc, "") == entry.ScopeKey {
				entry.target = doc.evidenceAt("", "")
				break
			}
		}
		planned = append(planned, entry)
	}
	return planned
}

// gradeCoveredByLocalFinal 用途 判断已有最终等级字段是否核对了同一对材料的同一原格。
// 参数 planned 为业务字段结果，entry 为等级协议的最终等级回执。
// 返回值 两条结果有同样原件位置和相同确定结论时为真。
func gradeCoveredByLocalFinal(planned []AuditSubcheck, entry AuditSubcheck) bool {
	return len(entry.Evidence) >= 2 && slices.ContainsFunc(planned, func(item AuditSubcheck) bool {
		return item.Key == finalProtectionComparisonField && item.Status == entry.Status &&
			sameIssueEvidenceLocations(item.Evidence, entry.Evidence)
	})
}
