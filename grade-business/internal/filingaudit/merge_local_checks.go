package filingaudit

import (
	"slices"
	"strings"
	"time"
)

// ModelFallbackScope 用途 找出模型尚未完成的规则，并区分是否已有可用原件证据。
// 参数 reviewed 为已经经过模型证据校验流程的逐项结果。
// 返回值 按目录排列的缺项，以及是否至少有一项保留了模型校验通过的原件证据。
func ModelFallbackScope(reviewed []Result) ([]Rule, bool) {
	var missing []Rule
	var hasEvidence bool
	for _, rule := range catalog {
		index := slices.IndexFunc(reviewed, func(check Result) bool { return check.RuleID == rule.ID })
		if index < 0 {
			missing = append(missing, rule)
			continue
		}
		check := reviewed[index]
		if !hasModelRuleDecision(check) {
			missing = append(missing, rule)
		}
		hasEvidence = hasEvidence ||
			!slices.Contains(protectionMessageLines(check.Message), invalidEvidenceMessage) && hasAuditProof(check)
	}
	return missing, hasEvidence
}

// hasModelRuleDecision 用途 区分有效的逐项核验或待核意见和执行中断占位。
// 参数 check 为模型已通过后端验证的结果，或待补审的占位结果。
// 返回值 规则已经给出带证据的明确结论或有效的待核说明时为真。
func hasModelRuleDecision(check Result) bool {
	if check.Status == "manual" {
		return strings.TrimSpace(check.Message) != "" &&
			!slices.ContainsFunc(protectionMessageLines(check.Message), IsIncompleteRuleMessage)
	}
	return (check.Status == "pass" || check.Status == "fail" || check.Status == "not_applicable") &&
		hasAuditProof(check)
}

// EvaluateLocalFallback 用途 仅执行缺项对应的本地正文规则并保留既有模型结论。
// 参数 reviewed 为已验证的模型结果，missing 为待补规则，docs、unit、asOf 为原件、名录及核对日期。
// 返回值 按目录排序的合并结果，有原件证据的模型判定优先。
func EvaluateLocalFallback(reviewed []Result, missing []Rule, docs []Document, unit Unit, asOf time.Time) []Result {
	if len(missing) == 0 {
		return reviewed
	}
	return MergeLocalChecks(reviewed, evaluateSelectedRules(docs, unit, asOf, missing))
}

// MergeLocalChecks 用途 按规则补入本地结果并保留已核验的模型结论。
// 参数 reviewed、local 分别为已通过证据验证的模型结果及缺项的本地核对结果。
// 返回值 按正式规则目录排列的结果，原图观察及原有待核范围一并保留。
func MergeLocalChecks(reviewed, local []Result) []Result {
	if len(reviewed) == 0 {
		return local
	}
	byRule := make(map[string]Result, len(reviewed))
	for _, check := range reviewed {
		byRule[check.RuleID] = check
	}
	for _, check := range local {
		model := byRule[check.RuleID]
		if hasModelRuleDecision(model) {
			continue
		}
		if model.TopologyStatus != "" {
			// 本地正文不能完成图文核对，保留模型留下的观察位置及待核状态。
			check.TopologyStatus = model.TopologyStatus
			preserveMergedTopology(&check, model)
			if check.Status != "fail" && check.TopologyStatus != topologyObserved {
				check.Status = "manual"
			}
		} else if model.Status == "manual" && slices.Contains(protectionMessageLines(model.Message), incompleteSummaryMessage) {
			check = preserveIncompleteModelEvidence(check, model)
		}
		byRule[check.RuleID] = check
	}
	return orderedRules(byRule, catalog)
}

// preserveIncompleteModelEvidence 用途 保留终审未完成时单件阶段留下的原件和待核发现。
// 参数 local、model 为本地补审结果及模型终审缺项的部分证据。
// 返回值 仍按各自证据判定的结果，单件待核事项不随本地判定升级。
func preserveIncompleteModelEvidence(local, model Result) Result {
	if local.Status != "manual" && !hasAuditProof(local) {
		return model
	}
	findings := slices.Clone(model.findings)
	for i := range findings {
		if findings[i].Kind == "defect" || findings[i].Kind == "cross_defect" {
			findings[i].Kind = "pending"
		}
	}
	var unassigned []Evidence
	for _, ref := range model.Evidence {
		if !slices.ContainsFunc(findings, func(finding reviewFinding) bool { return slices.Contains(finding.Evidence, ref) }) {
			unassigned = append(unassigned, ref)
		}
	}
	if len(unassigned) > 0 {
		findings = append(findings, reviewFinding{Kind: "pending", Text: incompleteSummaryMessage, Evidence: unassigned})
	}
	// 各事项独立挂载引文，前序查阅依据不会归到本地确认的缺陷下。
	local.findings = mergeReviewFindings(local.findings, findings)
	return local
}

// preserveMergedTopology 用途为保留资产缺陷以外已取得的图文核对及具体待核事项。
// 参数 merged、model 为最终检查结果和已经过证据门禁的资产结论。
// 返回值 无。原图和同份报告的关联原文单独保留在最终规则的证据中。
func preserveMergedTopology(merged *Result, model Result) {
	merged.Evidence = slices.Clone(merged.Evidence)
	for _, ref := range model.Evidence {
		if ref.Kind == "image" || ref.Kind == "image_location" {
			merged.Evidence = appendUniqueTopologyEvidence(merged.Evidence, ref)
		}
	}
	lines := strings.Split(merged.Message, "\n")
	for _, finding := range model.findings {
		var label string
		switch {
		case topologyCheckedFinding(finding):
			label = "【已核对】"
			merged.Evidence = appendUniqueTopologyEvidence(merged.Evidence, topologyComparisonEvidence(finding.Evidence)...)
		case strings.HasPrefix(finding.Field, "topology_asset_") && finding.Kind == "defect":
			refs := pairedTopologyAssetEvidence(finding.Evidence, finding.Subject)
			if len(refs) == 0 {
				continue
			}
			label = "【明确缺陷】"
			merged.Status = "fail"
			merged.Evidence = appendUniqueTopologyEvidence(merged.Evidence, refs...)
		case (finding.Kind == "pending" || finding.Kind == "compare") &&
			specificTopologyReview(finding.Field, finding.Text):
			label = "【待核实】"
			merged.Evidence = appendUniqueTopologyEvidence(merged.Evidence, finding.Evidence...)
		default:
			continue
		}
		line := finding.Text
		if !strings.HasPrefix(line, label) {
			line = label + line
		}
		if !slices.Contains(lines, line) {
			lines = append(lines, line)
		}
		merged.findings = mergeReviewFindings(merged.findings, []reviewFinding{finding})
	}
	var compared []Evidence
	for _, line := range protectionMessageLines(model.Message) {
		if strings.HasPrefix(line, "【已核对】") && strings.Contains(line, "拓扑") {
			if compared == nil {
				compared = topologyComparisonEvidence(model.Evidence)
			}
			if len(compared) == 0 {
				continue
			}
			merged.Evidence = appendUniqueTopologyEvidence(merged.Evidence, compared...)
		} else {
			if !specificTopologyReview("", line) {
				continue
			}
			if !protectionPendingLine(line) {
				line = "【待核实】" + line
			}
		}
		if !slices.Contains(lines, line) {
			lines = append(lines, line)
		}
	}
	merged.Message = strings.TrimSpace(strings.Join(lines, "\n"))
}

// topologyCheckedFinding 用途为识别确有同份报告图像及正文支持的结构化拓扑核对。
// 参数 finding 为逐条核验的审核事项。
// 返回值 已核对具体拓扑关系且有双边原件引文时为真。
func topologyCheckedFinding(finding reviewFinding) bool {
	return finding.Kind == "checked" && (strings.HasPrefix(finding.Field, "topology_") ||
		strings.Contains(finding.Text, "拓扑")) && len(topologyComparisonEvidence(finding.Evidence)) != 0
}

// topologyComparisonEvidence 用途为按实际材料归属配对有用的完整图像观察与正文。
// 参数 refs 为单条已核对结果或旧版规则结果的引文。
// 返回值 来自具备图文双边依据的同份报告的引用，按原顺序保留。
func topologyComparisonEvidence(refs []Evidence) []Evidence {
	images, texts := make(map[materialKey]bool), make(map[materialKey]bool)
	for _, ref := range refs {
		if ref.AttachmentID == "" || strings.TrimSpace(ref.Quote) == "" {
			continue
		}
		switch ref.Kind {
		case "image":
			images[ref.materialKey()] = true
		case "":
			texts[ref.materialKey()] = true
		}
	}
	var paired []Evidence
	for _, ref := range refs {
		if images[ref.materialKey()] && texts[ref.materialKey()] && strings.TrimSpace(ref.Quote) != "" &&
			(ref.Kind == "" || ref.Kind == "image") {
			paired = append(paired, ref)
		}
	}
	return paired
}

// specificTopologyReview 用途为识别图像可用性之外的具体拓扑待核情况。
// 参数 field、line 为结构化审核字段及原审核说明。
// 返回值 需要核对具体数量、边界、连线等原有事项时为真。
func specificTopologyReview(field, line string) bool {
	if topologyStatusLine(line) || staleTopologyNotice(line) || skipIssueLine(line) {
		return false
	}
	if strings.HasPrefix(field, "topology_") && field != "topology_availability" {
		return true
	}
	return strings.Contains(line, "拓扑") &&
		containsOne(line, []string{"待核", "需核", "人工复核", "标注不清", "无法确认", "无法辨认"}) &&
		containsOne(line, []string{"数量", "台数", "边界", "连线", "节点", "分区", "资产位置", "定级范围"})
}

// appendUniqueTopologyEvidence 用途为合并图文核对出处并保留原先的显示顺序。
// 参数 existing、incoming 分别为已保留的引用与追加的引文。
// 返回值 保留原引文，只有未出现过的精确引用会追加。
func appendUniqueTopologyEvidence(existing []Evidence, incoming ...Evidence) []Evidence {
	for _, ref := range incoming {
		if !slices.Contains(existing, ref) {
			existing = append(existing, ref)
		}
	}
	return existing
}
