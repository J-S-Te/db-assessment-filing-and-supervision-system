package filingaudit

import (
	"slices"
	"strings"
)

const topologyTextAttentionMessage = "拓扑图内设备连线、安全域边界及设备数量需人工图文核验。"

// consolidateTopologyTextAttention 用途 将同一未批准原图的拓扑范围与数量待核归成一条业务提示。
// 参数 coverage、doc 为已归责的当前批次覆盖快照和当前物理报告。
// 返回值 无。不同原图、实体差异、图像裁切及已确认结果均保留。
func consolidateTopologyTextAttention(coverage *Coverage, doc Document) {
	if doc.Kind != report {
		return
	}
	targets := plannedTopologyCounts(doc)
	if len(targets) != 1 || targets[0].target.Location == "" || targets[0].target.VisualRegionID != "" {
		return
	}
	target := targets[0].target
	var labelAttention string
	for _, gap := range coverage.Gaps {
		if gap.SubcheckKey == topologyOCRCheck && sameTopologyGapLocation(gap, redactEvidence(target)) {
			labelAttention = gap.Reason
			break
		}
	}
	if labelAttention == "" && !slices.ContainsFunc(coverage.Subchecks, func(item AuditSubcheck) bool {
		return item.Key == topologyOCRCheck && item.Status == "checked" &&
			slices.ContainsFunc(item.Evidence, func(ref Evidence) bool {
				return ref.materialKey() == doc.materialKey() && ref.Location == target.Location && isTopologyOCRHint(ref)
			})
	}) {
		return
	}
	gaps := len(coverage.Gaps)
	coverage.Gaps = slices.DeleteFunc(coverage.Gaps, func(gap CoverageGap) bool {
		return sameTopologyTextGap(gap, doc, target.Location)
	})
	checks := len(coverage.Subchecks)
	coverage.Subchecks = slices.DeleteFunc(coverage.Subchecks, func(item AuditSubcheck) bool {
		return item.RuleID == "assets" && sameTopologyTextTask(item.Key) &&
			(item.Status == "insufficient_evidence" || item.Status == "execution_failed") &&
			item.target.materialKey() == doc.materialKey() &&
			(item.target.Location == "" || item.target.Location == target.Location)
	})
	if len(coverage.Gaps) == gaps && len(coverage.Subchecks) == checks {
		return
	}
	reason := topologyTextAttentionMessage
	if labelAttention != "" {
		reason += labelAttention
	}
	coverage.recordGap(CoverageGap{AttachmentID: doc.AttachmentID, FileName: doc.FileName, ScopeID: doc.ScopeID,
		Location: target.Location, Kind: GapKindVisualUnverified, Reason: reason, visualRule: "assets",
		SubcheckRuleID: "assets", SubcheckKey: "report_topology_scope", SubcheckScopeKey: fieldSubcheckScope(doc, target.Location)})
}

// sameTopologyTextGap 用途 判断缺口是否为同一原图的通用范围或数量职责。
// 参数 gap、doc、location 为待核缺口、所属报告及已关联的图像位置。
// 返回值 明确落在当前图像的前三项重复职责时为真。
func sameTopologyTextGap(gap CoverageGap, doc Document, location string) bool {
	if gap.AttachmentID != doc.AttachmentID || gap.ScopeID != doc.ScopeID ||
		gap.FileName != maskPersonalData(doc.FileName) || gap.visualRegion != "" || gap.VisualRecheck != "" {
		return false
	}
	if gap.Location == location && strings.HasSuffix(gap.Reason, unapprovedTopologyReason) {
		return true
	}
	if gap.SubcheckKey == topologyOCRCheck {
		return gap.Location == location
	}
	if gap.SubcheckRuleID != "assets" || !sameTopologyTextTask(gap.SubcheckKey) {
		return false
	}
	return gap.Location == location || gap.Location == "R02-07" || gap.Location == "" ||
		gap.SubcheckKey == "report_topology_scope" && gap.Reason == "请查看拓扑原图，核对设备连线与网络边界。"
}

// sameTopologyTextTask 用途 限定可归并的通用资产子项，设备级独立字段不在此范围。
// 参数 key 为覆盖或子项登记的内部字段名。
// 返回值 是当前拓扑范围或资产数量待核字段时为真。
func sameTopologyTextTask(key string) bool {
	return key == "report_topology_scope" || key == topologyAssetCountField || key == "topology_vs_text_count"
}

// representedTopologyTextIssue 用途 去掉已有同图人工核验卡承接的通用补批问题。
// 参数 issue、coverage 为原问题及已归并后的覆盖。
// 返回值 只有原图相同且属于原有通用操作提示时为真。
func representedTopologyTextIssue(issue Issue, coverage *Coverage) bool {
	if coverage == nil {
		return false
	}
	ref, action := topologyIssueRepair(issue)
	return action != "" && slices.ContainsFunc(coverage.Gaps, func(gap CoverageGap) bool {
		return strings.HasPrefix(gap.Reason, topologyTextAttentionMessage) && sameTopologyGapLocation(gap, ref)
	})
}
