package filingaudit

import (
	"slices"
	"strings"
)

const topologyVisualWarning = "拓扑图与报告 R02 的图文表述需核对"
const topologyVisualWordingField = "topology_visual_wording"

type topologyWarningKey struct {
	material materialKey
	location string
	region   string
}

// settleTopologyVisualWarnings 用途 将同一拓扑原图的图文表述差异合并为一项人工核对。
// 参数 check、coverage 为终态资产结论及独立回执账本。
// 返回值 无，设备数量、正文缺项和不同原图仍独立核验。
func settleTopologyVisualWarnings(check *Result, coverage *Coverage) {
	if check.RuleID != "assets" {
		return
	}
	// 待核卡片按原图归并，逐设备明细仍使用归并前的实际图文证据。
	publishTopologyComparisons(check)
	for i := range check.TopologyComparisons {
		row := &check.TopologyComparisons[i]
		if row.Status == "different" && row.Field != topologyAssetCountField {
			row.Status = "pending"
		}
	}
	warnings := make(map[topologyWarningKey]reviewFinding)
	var order []topologyWarningKey
	var discarded []string
	check.findings = slices.DeleteFunc(slices.Clone(check.findings), func(item reviewFinding) bool {
		key, title := topologyWarningOccurrence(item)
		if title == "" {
			return false
		}
		warning := warnings[key]
		if warning.Field == "" {
			order = append(order, key)
			warning = reviewFinding{Kind: "pending", Source: "local_rules", Field: topologyVisualWordingField,
				CheckKey: topologyVisualWordingField, Code: "R02", Place: key.location}
		}
		if !slices.Contains(strings.Split(warning.Subject, "、"), title) {
			warning.Subject = strings.Trim(warning.Subject+"、"+title, "、")
		}
		warning.Evidence = appendUniqueTopologyEvidence(warning.Evidence, item.Evidence...)
		warnings[key] = warning
		discarded = append(discarded, auditIssueTextKey(item.Text))
		return true
	})
	if len(order) == 0 {
		return
	}
	lines := slices.DeleteFunc(strings.Split(check.Message, "\n"), func(line string) bool {
		return slices.Contains(discarded, auditIssueTextKey(line))
	})
	check.Message = strings.Join(lines, "\n")
	for _, key := range order {
		warning := warnings[key]
		warning.Text = topologyVisualWarning + "：" + warning.Subject + "。请对照同图与报告正文确认。"
		check.findings = append(check.findings, warning)
		appendTerminalReceiptLine(check, warning.Text)
	}
	clearTopologyDifferenceReceipts(coverage, warnings)
	if check.Status == "fail" && !slices.ContainsFunc(check.findings, func(item reviewFinding) bool {
		return item.Kind == "defect" || item.Kind == "cross_defect"
	}) && !slices.ContainsFunc(lines, func(line string) bool {
		return strings.HasPrefix(line, "【明确缺陷】")
	}) {
		check.Status = "manual"
	}
}

// topologyWarningOccurrence 用途 识别图像能够定位的设备名称或网络表述差异。
// 参数 item 为资产规则中已有证据的发现。
// 返回值 同一原图的归并键和待核维度，无关发现返回空维度。
func topologyWarningOccurrence(item reviewFinding) (topologyWarningKey, string) {
	if item.Kind != "defect" && item.Kind != "cross_defect" && item.Kind != "pending" && item.Kind != "compare" {
		return topologyWarningKey{}, ""
	}
	title := ""
	switch item.Field {
	case "report_topology_scope":
		if item.Kind != "pending" && item.Kind != "compare" {
			title = "网络结构及边界"
		}
	case topologyAssetIdentityField:
		title = "设备名称"
	case topologyAssetLocationField:
		title = "设备部署位置"
	default:
		if dimension, ok := strings.CutPrefix(item.Field, "topology_visual_"); ok {
			title = topologyVisionDimension(dimension)
		}
	}
	if title != "" {
		for _, ref := range item.Evidence {
			if topologyImageObservation(ref) && ref.AttachmentID != "" && ref.Location != "" {
				return topologyWarningKey{ref.materialKey(), ref.Location, ref.VisualRegionID}, title
			}
		}
	}
	return topologyWarningKey{}, ""
}

// clearTopologyDifferenceReceipts 用途 清理已汇入同图检查事项的子项重复输出。
// 参数 coverage 为实际执行的覆盖账本，warnings 为有原图出处的待核结论。
// 返回值 无。保留其他已核回执与未覆盖职责。
func clearTopologyDifferenceReceipts(coverage *Coverage, warnings map[topologyWarningKey]reviewFinding) {
	if coverage == nil {
		return
	}
	coverage.Subchecks = slices.DeleteFunc(slices.Clone(coverage.Subchecks), func(item AuditSubcheck) bool {
		if item.RuleID != "assets" {
			return false
		}
		key, title := topologyWarningOccurrence(item.finding)
		return title != "" && warnings[key].Field != ""
	})
}
