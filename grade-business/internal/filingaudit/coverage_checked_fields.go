package filingaudit

import (
	"slices"
	"strings"
)

type checkedFieldScope struct {
	rule, check, occurrence string
	material                materialKey
}

// removeSettledFieldPlaceholders 用途 清除已在同一原件范围取证通过的过时待核占位。
// 参数 coverage 为当批字段回执及缺口。
// 返回值 无。保留真实矛盾、技术失败及没有充分同范围证据的缺口。
func removeSettledFieldPlaceholders(coverage *Coverage) {
	settled := make(map[checkedFieldScope]bool)
	for _, check := range coverage.Subchecks {
		if check.partial || publicationPriority(check.Status) == 0 || check.Key == "" || check.ScopeKey == "" {
			continue
		}
		proven := false
		for _, ref := range check.Evidence {
			if ref.AttachmentID != "" && hasPhysicalReviewLocation(ref) && strings.TrimSpace(ref.Quote) != "" {
				settled[checkedFieldScope{check.RuleID, check.Key, check.ScopeKey, ref.materialKey()}] = true
				proven = true
			}
		}
		hasApplicabilityProof := check.Status == "not_applicable" && hasPhysicalReviewLocation(check.target)
		if (proven || hasApplicabilityProof) && check.target.AttachmentID != "" {
			settled[checkedFieldScope{check.RuleID, check.Key, check.ScopeKey, check.target.materialKey()}] = true
		}
	}
	if len(settled) == 0 {
		return
	}
	coverage.Gaps = slices.DeleteFunc(coverage.Gaps, func(gap CoverageGap) bool {
		key := materialKey{gap.AttachmentID, gap.FileName, gap.ScopeID}
		return (gap.Kind == GapKindFieldUnverified || gap.Kind == GapKindModelIncomplete) &&
			isFieldReceiptPlaceholder(gap.SubcheckKey, gap.Reason) &&
			settled[checkedFieldScope{gap.SubcheckRuleID, gap.SubcheckKey, gap.SubcheckScopeKey, key}]
	})
	coverage.Subchecks = slices.DeleteFunc(coverage.Subchecks, func(check AuditSubcheck) bool {
		return settledFieldPlaceholder(check, settled)
	})
}

// settledFieldPlaceholder 用途 核实待核子项涉及的材料都已经由同检查点结清。
// 参数 check、settled 为待核子项和可信回执的范围索引。
// 返回值 待核只是旧占位且各材料范围都得到覆盖时为真。
// semanticSettlements 用途 建立已核对检查点和实际取证材料的索引。
// 参数 coverage 为含本地及语义回执的批次记录。
// 返回值 已验收同材料的检查点，用于核销未取证占位。
// 同一附件中的归档成员及拆分对象各有独立范围。
func semanticSettlements(coverage *Coverage) map[semanticPassKey]map[materialKey]bool {
	passed := make(map[semanticPassKey]map[materialKey]bool)
	for _, check := range coverage.Subchecks {
		if check.partial || check.Key == "" ||
			(check.Status != "checked" && !(check.RuleID == "responsible_person" &&
				check.Key == reportSupervisorCheckpoint && check.Status == "issue_found" &&
				personnelPairEvidence(check.Evidence))) {
			continue
		}
		proven := false
		for _, ref := range check.Evidence {
			if ref.AttachmentID != "" && hasPhysicalReviewLocation(ref) && strings.TrimSpace(ref.Quote) != "" {
				key := semanticPassKey{check.RuleID, settledSemanticCheckKey(check.Key)}
				if passed[key] == nil {
					passed[key] = make(map[materialKey]bool)
				}
				passed[key][ref.materialKey()] = true
				proven = true
			}
		}
		if proven {
			key := semanticPassKey{check.RuleID, settledSemanticCheckKey(check.Key)}
			if passed[key] == nil {
				passed[key] = make(map[materialKey]bool)
			}
			if check.target.AttachmentID != "" {
				passed[key][check.target.materialKey()] = true
			}
		}
	}
	return passed
}

// settledSemanticCheckKey 用途 统一主管人员提取与同一姓名双边比对的占位归属。
// 参数 key 为审核检查点。
// 返回值 用于关联同材料的核销键。
func settledSemanticCheckKey(key string) string {
	if key == personnelContactField {
		return reportSupervisorCheckpoint
	}
	return key
}

// removeSemanticPassedFieldPlaceholders 用途 清除已由实际原文结清的旧章节锚点占位。
// 参数 coverage 为本批覆盖账本。
// 返回值 无，故障、矛盾或其他材料的待核继续保留。
func removeSemanticPassedFieldPlaceholders(coverage *Coverage) {
	passed := semanticSettlements(coverage)
	if len(passed) == 0 {
		return
	}
	coverage.Gaps = slices.DeleteFunc(coverage.Gaps, func(gap CoverageGap) bool {
		if (gap.Kind != GapKindFieldUnverified && gap.Kind != GapKindModelIncomplete) ||
			!isFieldReceiptPlaceholder(gap.SubcheckKey, gap.Reason) {
			return false
		}
		return passed[semanticPassKey{gap.SubcheckRuleID, settledSemanticCheckKey(gap.SubcheckKey)}][materialKey{gap.AttachmentID, gap.FileName, gap.ScopeID}]
	})
	coverage.Subchecks = slices.DeleteFunc(coverage.Subchecks, func(check AuditSubcheck) bool {
		if check.Status == "checked" || check.Status == "issue_found" || check.Status == "not_applicable" ||
			!isFieldReceiptPlaceholder(check.Key, check.Message) {
			return false
		}
		materials := passed[semanticPassKey{check.RuleID, settledSemanticCheckKey(check.Key)}]
		if materials == nil {
			return false
		}
		if check.target.AttachmentID != "" && materials[check.target.materialKey()] {
			return true
		}
		return slices.ContainsFunc(check.Evidence, func(ref Evidence) bool {
			return materials[ref.materialKey()]
		})
	})
}

func settledFieldPlaceholder(check AuditSubcheck, settled map[checkedFieldScope]bool) bool {
	if check.Status != "insufficient_evidence" || !isFieldReceiptPlaceholder(check.Key, check.Message) {
		return false
	}
	if check.target.AttachmentID != "" &&
		!settled[checkedFieldScope{check.RuleID, check.Key, check.ScopeKey, check.target.materialKey()}] {
		return false
	}
	for _, ref := range check.Evidence {
		if !settled[checkedFieldScope{check.RuleID, check.Key, check.ScopeKey, ref.materialKey()}] {
			return false
		}
	}
	return len(check.Evidence) != 0 || check.target.AttachmentID != ""
}

// isFieldReceiptPlaceholder 用途 识别未获得可核实回执时生成的缺口模板。
// 参数 check、message 为子项编号及待核说明。
// 返回值 为可被同范围已核回执覆盖的系统占位时为真。
func isFieldReceiptPlaceholder(check, message string) bool {
	if check == personnelContactField || check == reportSupervisorCheckpoint {
		switch strings.TrimSpace(message) {
		case "定级报告安全责任中直接负责的主管人员姓名无法确认",
			"表一 06、08、10 联系人与报告 R05 主管人员姓名待人工核验":
			return true
		}
	}
	if check == "filing_interconnection_consistency" {
		switch strings.TrimSpace(message) {
		case "网络互联情况一致性待人工核验",
			"备案表明确勾选互联，报告中缺少可对照的当前连接依据，请核对对应链路":
			return true
		}
	}
	switch strings.TrimSpace(message) {
	case "请核对原件是否明确记载本检查项所需内容。",
		"请查验原件中本检查项的填写情况。",
		"请核对原件中本项的实填内容；目前无法确认引用位置或字段对应关系。",
		"已登记审核职责，尚未收到可验证的检查点回执":
		return true
	}
	return message != "" && message == compactReviewMessage(check, "")
}
