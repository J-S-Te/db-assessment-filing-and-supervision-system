package filingaudit

import (
	"slices"
	"strings"
)

// ModelRuleReceipts 用途 为缺少有效模型结果的规则保留明确、可统计的执行回执。
// 参数 reviewed 为经过原件证据校验的模型结果。
// 返回值 发布回执、缺模型结论的规则，以及是否至少有一项现成模型依据。
func ModelRuleReceipts(reviewed []Result) ([]Result, []Rule, bool) {
	byRule := make(map[string]Result, len(reviewed))
	for _, check := range reviewed {
		byRule[check.RuleID] = check
	}
	receipts := make([]Result, 0, len(catalog))
	var missing []Rule
	var hasEvidence bool
	for _, rule := range catalog {
		check := byRule[rule.ID]
		incomplete := slices.ContainsFunc(protectionMessageLines(check.Message), IsIncompleteRuleMessage)
		if incomplete || !hasModelRuleDecision(check) {
			missing = append(missing, rule)
			check.RuleID = rule.ID
			if check.Status != "fail" || !hasAuditProof(check) {
				if check.Status != "manual" || strings.TrimSpace(check.Message) == "" {
					check.Status, check.Message = "manual", incompleteReviewMessage
				}
			}
		}
		receipts = append(receipts, check)
	}
	PublishRoutedAuditFacts(receipts)
	for _, check := range receipts {
		hasEvidence = hasEvidence ||
			!slices.Contains(protectionMessageLines(check.Message), invalidEvidenceMessage) && hasAuditProof(check)
	}
	return receipts, missing, hasEvidence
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
		case isTopologyAssetComparisonField(finding.Field) && finding.Kind == "defect":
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
	return finding.Kind == "checked" && isTopologyAssetComparisonField(finding.Field) &&
		len(topologyComparisonEvidence(finding.Evidence)) != 0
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
// 返回值 需要核对具体资产名称或数量等原文事项时为真。
func specificTopologyReview(field, line string) bool {
	if topologyStatusLine(line) || staleTopologyNotice(line) || skipIssueLine(line) {
		return false
	}
	if strings.HasPrefix(field, "topology_") {
		return isTopologyAssetComparisonField(field)
	}
	return strings.Contains(line, "拓扑") &&
		containsOne(line, []string{"待核", "需核", "人工复核", "标注不清", "无法确认", "无法辨认"}) &&
		containsOne(line, []string{"数量", "台数", "资产名称", "设备名称"})
}

// appendUniqueTopologyEvidence 用途为合并图文核对出处并保留原先的显示顺序。
// 参数 existing、incoming 分别为已保留的引用与追加的引文。
// 返回值 保留原引文及已有定位标注，只追加尚未出现的精确引用。
func appendUniqueTopologyEvidence(existing []Evidence, incoming ...Evidence) []Evidence {
	for _, ref := range incoming {
		index := slices.IndexFunc(existing, func(prior Evidence) bool {
			return sameEvidenceReference(prior, ref)
		})
		if index < 0 {
			existing = append(existing, ref)
			continue
		}
		if existing[index].VerificationStatus == "" && ref.VerificationStatus != "" {
			existing = slices.Clone(existing)
			existing[index].VerificationStatus = ref.VerificationStatus
			if existing[index].WordAnchor.Paragraph == 0 {
				existing[index].WordAnchor = ref.WordAnchor
			}
		}
	}
	return existing
}

// sameEvidenceReference 用途 判断两条引文是否指向相同的原件文字或图像。
// 参数 first、second 为待合并的引用。
// 返回值 引用相同时为真；已标注引文允许本轮新证据尚未补齐 Word 锚点。
func sameEvidenceReference(first, second Evidence) bool {
	first.HighlightSnippet, second.HighlightSnippet = "", ""
	first.AnchorRole, second.AnchorRole = "", ""
	first.WordAnchor.TableIndex, first.WordAnchor.RawRow, first.WordAnchor.RawCol = 0, 0, 0
	second.WordAnchor.TableIndex, second.WordAnchor.RawRow, second.WordAnchor.RawCol = 0, 0, 0
	if first.VerificationStatus == "" && second.VerificationStatus == "" {
		return first == second
	}
	if first.WordAnchor.Paragraph == 0 || second.WordAnchor.Paragraph == 0 {
		// 单图补审会在合并完成后附锚点，继承已标注引文时保留父批次的锚点。
		first.WordAnchor, second.WordAnchor = WordEvidenceAnchor{}, WordEvidenceAnchor{}
	}
	first.VerificationStatus, second.VerificationStatus = "", ""
	return first == second
}
