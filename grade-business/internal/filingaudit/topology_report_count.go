package filingaudit

import (
	"slices"
	"strings"
)

// publishReportTopologyCount 用途 将未点名具体设备的数量缺证绑定到已取得观察的唯一报告图源。
// 参数 check 为已核实资产结果，docs 为本次材料。
// 返回值 无。同图的汇总和逐项共用一次待核，独立设备事项继续保留。
func publishReportTopologyCount(check *Result, docs []Document) {
	index := slices.IndexFunc(docs, func(doc Document) bool { return doc.Kind == report })
	if index < 0 || slices.ContainsFunc(docs[index+1:], func(doc Document) bool { return doc.Kind == report }) {
		return
	}
	doc := docs[index]
	image := reportCountObservation(doc, check.Evidence)
	if image.Location == "" {
		return
	}
	var candidates []reviewFinding
	for _, finding := range check.findings {
		if reportWideTopologyCount(finding) && reportCountFindingScope(finding, image, doc) {
			candidates = append(candidates, finding)
		}
	}
	if len(candidates) == 0 {
		return
	}
	applyReportTopologyCount(check, doc, image, candidates)
}

// applyReportTopologyCount 用途 从唯一报告拓扑发布一个可点开原图和正文的数量待核。
// 参数 check、doc、image、candidates 为资产规则、同一报告、原图观察及可归属的旧待核。
// 返回值 无。优先复用已有图文数量明细，保留同图已核设备和独立位置事项。
func applyReportTopologyCount(check *Result, doc Document, image Evidence, candidates []reviewFinding) {
	lines := protectionMessageLines(check.Message)
	hasDetail := slices.ContainsFunc(check.findings, func(finding reviewFinding) bool {
		return !reportWideTopologyCount(finding) && isPendingTopologyCount(finding) &&
			matchesTopologySubcheck(image, finding)
	})
	for _, old := range candidates {
		lines = removeRepeatedTopologyClauses(lines, protectionMessageLines(old.Text))
	}
	check.Message = strings.Join(lines, "\n")
	if !hasDetail {
		finding := candidates[0]
		finding.Subject, finding.Place = "图中设备及集群", ""
		finding.Text = "同一报告的拓扑图与设备部署说明缺少可对照的数量。请按实际定级范围注明设备台数、集群节点数或逻辑节点的统计口径。"
		finding.Evidence = reportTopologyCountEvidence(doc, image, candidates)
		check.findings = append(check.findings, finding)
		*check = reconcileFilingResult(*check, []filingAdjustment{{finding: finding}})
	}
	check.findings = slices.DeleteFunc(check.findings, func(finding reviewFinding) bool {
		return reportWideTopologyCount(finding) && reportCountFindingScope(finding, image, doc)
	})
}

// reportWideTopologyCount 用途 区分只提供图级数量范围的待核与有独立证据的设备事项。
// 参数 finding 为资产规则事实。
// 返回值 事项属于同报告图文数量泛称且没有独立位置判断时为真。
func reportWideTopologyCount(finding reviewFinding) bool {
	if finding.Field != topologyAssetCountField || finding.ForRule != "" ||
		(finding.Kind != "pending" && finding.Kind != "compare") ||
		topologyCountHasIndependentPosition(finding.Text) {
		return false
	}
	return finding.Subject == "" || containsOne(finding.Text, []string{
		"各类设备数量", "设备图文数量缺少逐项对应", "图文设备数量缺少逐项对应",
	})
}

// reportCountFindingScope 用途 核对泛称数量事项的图证或正文能落在本报告单一图源。
// 参数 finding 为待核，image 为唯一批准范围的原图，doc 为报告原件。
// 返回值 至少有同图观察或同报告的拓扑正文，且没有不同图证时为真。
func reportCountFindingScope(finding reviewFinding, image Evidence, doc Document) bool {
	located := false
	for _, ref := range finding.Evidence {
		if topologyImageObservation(ref) {
			if typedIssueAnchor(ref) != typedIssueAnchor(image) {
				return false
			}
			located = true
		} else if ref.materialKey() == doc.materialKey() && ref.Kind == "" &&
			ref.Location != "" && topologyAssetNarrative(ref.Quote) {
			located = true
		}
	}
	return located
}

// reportCountObservation 用途 选择当前唯一物理拓扑范围的实际图像观察。
// 参数 doc 为定级报告，proof 为已验证的原始证据。
// 返回值 当前图源唯一且已有不同于 OCR 的观察时返回较完整引文。
func reportCountObservation(doc Document, proof []Evidence) Evidence {
	plan := plannedTopologyCounts(doc)
	if len(plan) != 1 || plan[0].target.Location == "" {
		return Evidence{}
	}
	target := plan[0].target
	var image Evidence
	for _, ref := range proof {
		if !topologyImageObservation(ref) || ref.materialKey() != doc.materialKey() ||
			!visualLocationIncludes(target.Location, ref.Location) ||
			target.VisualRegionID != "" && target.VisualRegionID != ref.VisualRegionID {
			continue
		}
		if image.Location != "" && typedIssueAnchor(image) != typedIssueAnchor(ref) {
			return Evidence{}
		}
		if len(ref.Quote) > len(image.Quote) {
			image = ref
		}
	}
	return image
}

// reportTopologyCountEvidence 用途 为范围待核固定原图及同报告设备说明的可点开位置。
// 参数 doc、image、candidates 为报告、实际原图观察和同一图范围的待核案语。
// 返回值 只包含这个报告的数量证据及 R02 正文，排除别的规则或材料引用。
func reportTopologyCountEvidence(doc Document, image Evidence, candidates []reviewFinding) []Evidence {
	refs := []Evidence{image}
	paragraphs := topologyAssetParagraphs(doc)
	for _, candidate := range candidates {
		for _, ref := range candidate.Evidence {
			if ref.Kind == "" && ref.materialKey() == doc.materialKey() &&
				slices.ContainsFunc(paragraphs, func(paragraph topologyAssetParagraph) bool {
					return paragraph.location == ref.Location
				}) && !slices.ContainsFunc(refs, func(old Evidence) bool {
				return typedIssueAnchor(ref) == typedIssueAnchor(old)
			}) {
				refs = append(refs, ref)
			}
		}
	}
	if len(refs) == 1 && len(paragraphs) != 0 {
		first := paragraphs[0]
		refs = append(refs, doc.evidenceAt(first.location, findingText(first.text, 360)))
	}
	return refs
}
