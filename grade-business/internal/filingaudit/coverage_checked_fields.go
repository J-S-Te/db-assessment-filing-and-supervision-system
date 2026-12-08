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
	switch strings.TrimSpace(message) {
	case "请核对原件是否明确记载本检查项所需内容。",
		"请查验原件中本检查项的填写情况。",
		"请核对原件中本项的实填内容；目前无法确认引用位置或字段对应关系。",
		"已登记审核职责，尚未收到可验证的检查点回执":
		return true
	}
	return message != "" && message == compactReviewMessage(check, "")
}
