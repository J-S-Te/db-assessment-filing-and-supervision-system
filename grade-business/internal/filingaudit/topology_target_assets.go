package filingaudit

import (
	"fmt"
	"slices"
	"strings"
)

const topologyAssetLocationField = "topology_asset_location"

type topologyVisionAsset struct {
	DeviceID      string     `json:"device_id"`
	Name          string     `json:"name"`
	DiagramName   string     `json:"diagram_name"`
	DiagramQuote  string     `json:"diagram_quote"`
	DiagramZone   string     `json:"diagram_zone"`
	ReportName    string     `json:"report_name"`
	ReportZone    string     `json:"report_zone"`
	Count         int        `json:"count"`
	ExplicitCount bool       `json:"explicit_count"`
	Report        aiCitation `json:"report"`
}

// targetTopologyAssets 用途 对视觉转录中的具体设备逐项执行名称、数量和部署区域比对。
// 参数 job、assets 为同一物理拓扑图、当前 R02 原文索引及模型转录。
// 返回值 独立的设备结论。待核的一项不影响同设备或同包的其他已核项。
func targetTopologyAssets(job targetVisionJob, assets []topologyVisionAsset) []AuditSubcheck {
	if len(assets) > 40 {
		return nil
	}
	index := indexPreparedSources(job.sources)
	var checks []AuditSubcheck
	for _, asset := range assets {
		if asset.DiagramName == "" {
			asset.DiagramName = asset.Name
		}
		if asset.DiagramQuote == "" {
			asset.DiagramQuote = asset.DiagramName
		}
		if asset.ReportName == "" {
			asset.ReportName = asset.Name
		}
		for _, check := range compareTargetTopologyAsset(job, asset, index) {
			if !slices.ContainsFunc(checks, func(old AuditSubcheck) bool {
				return old.Key == check.Key && old.ScopeKey == check.ScopeKey && old.Message == check.Message
			}) {
				checks = append(checks, check)
			}
		}
	}
	return consolidateTargetAssetReviews(job.doc, checks, job.doc.evidenceAt(job.image.Location, ""))
}

// consolidateTargetAssetReviews 用途 将同一原图中无法可靠对应正文的设备集中为一次核对。
// 参数 doc、checks、image 分别为所属报告、视觉及 OCR 待核回执、同一原图的定位。
// 返回值 合并后的同图待核及所有独立检查结果。
func consolidateTargetAssetReviews(doc Document, checks []AuditSubcheck, image Evidence) []AuditSubcheck {
	var unmatched []AuditSubcheck
	for _, check := range checks {
		if targetUnmatchedAssetReview(check, image) {
			unmatched = append(unmatched, check)
		}
	}
	if len(unmatched) < 2 {
		return checks
	}
	checks = slices.DeleteFunc(checks, func(check AuditSubcheck) bool {
		return targetUnmatchedAssetReview(check, image)
	})
	var labels []string
	finding := reviewFinding{Kind: "pending", Source: "local_rules", Field: topologyAssetIdentityField,
		Subject: "图中未匹配设备", Place: image.Location}
	for _, item := range unmatched {
		for _, label := range strings.Split(item.finding.DiagramAssetName, "、") {
			if !slices.Contains(labels, label) {
				labels = append(labels, label)
			}
		}
		finding.Evidence = appendUniqueTopologyEvidence(finding.Evidence, item.Evidence...)
	}
	finding.DiagramAssetName = strings.Join(labels, "、")
	finding.Text = topologyUnmatchedReviewText(finding.DiagramAssetName)
	return append(checks, targetAssetSubcheck(doc, "同图设备名称待核", finding))
}

// targetUnmatchedAssetReview 用途 限定可合并的同图设备名称缺口，保留数量、位置和明确缺陷。
// 参数 check、image 为候选子项和本次归并的图像出处。
// 返回值 仅有未配正文设备标签且确属同一图时为真。
func targetUnmatchedAssetReview(check AuditSubcheck, image Evidence) bool {
	return check.Key == topologyAssetIdentityField && check.Status == "insufficient_evidence" &&
		check.finding.DiagramAssetName != "" && check.finding.DescriptionAssetName == "" &&
		check.target.materialKey() == image.materialKey() && check.target.Location == image.Location &&
		(image.VisualRegionID == "" || check.target.VisualRegionID == image.VisualRegionID)
}

// topologyUnmatchedReviewText 用途 为读取到但缺少正文匹配的标签提供可执行的复核动作。
// 参数 labels 为同图待核设备及区域的原样标签列表。
// 返回值 一条指向原图及报告 R02 的待核说明。
func topologyUnmatchedReviewText(labels string) string {
	return "请对照拓扑原图与报告 R02，核对尚未匹配的设备或分区：" + labels + "。"
}

// compareTargetTopologyAsset 用途 从图像转录与真实正文建立一对同设备原件依据。
// 参数 job、asset、index 为当前图像、读出的设备及同报告可引用正文。
// 返回值 有证据的设备子项，证据不能建立对应关系时保留原有人工复核。
func compareTargetTopologyAsset(job targetVisionJob, asset topologyVisionAsset,
	index map[string]preparedSource,
) []AuditSubcheck {
	diagramName := strings.TrimSpace(asset.DiagramName)
	if !specificTargetAssetName(diagramName) || len([]rune(asset.DiagramQuote)) > 200 ||
		!containsTopologyAssetSubject(asset.DiagramQuote, diagramName) {
		return nil
	}
	image := job.doc.evidenceAt(job.image.Location, evidenceQuote(asset.DiagramQuote))
	image.Kind, image.VisualRegionID = "image", visualRegionID(job.image)
	image.PDFAnchor = job.image.PDFAnchor
	source, ok := index[asset.Report.SourceID]
	quote, exact := semanticQuoteSpan(source.Prompt.Text, asset.Report.Quote)
	subject, sameID := targetAssetIdentity(asset, quote)
	var nameOnly bool
	if (!ok || !exact || subject == "") && asset.DeviceID == "" {
		if ref, found := targetAliasReport(job, diagramName); found {
			asset.ReportName, quote = ref.Quote, ref.Quote
			source.Ref, ok, exact = ref, true, true
			subject, nameOnly = ref.Quote, true
		}
	}
	if !ok || !exact || source.Ref.Kind != "" || source.Ref.materialKey() != job.doc.materialKey() || subject == "" {
		pending := reviewFinding{Kind: "pending", Source: "local_rules", Field: topologyAssetIdentityField,
			Subject: diagramName, DiagramAssetName: diagramName, Evidence: []Evidence{image},
			Text: "图中设备「" + diagramName + "」未能与 R02 中的同一设备可靠对应，请核对原图和正文。"}
		return []AuditSubcheck{targetAssetSubcheck(job.doc, "设备名称 · "+diagramName, pending)}
	}

	prose := source.Ref
	prose.Quote = evidenceQuote(quote)
	refs := []Evidence{image, prose}
	if len(pairedTopologyAssetEvidence(refs, subject)) != 2 &&
		targetAssetNameKey(asset.DiagramName) != targetAssetNameKey(asset.ReportName) {
		return nil
	}
	return targetAssetChecks(job.doc, asset, subject, sameID, nameOnly, refs)
}

// targetAssetIdentity 用途 确认设备在双方具有同一型号编号或可核对的同类名称。
// 参数 asset、quote 为原图读取和已经校验到 R02 的连续引文。
// 返回值 设备标识及是否有同一明确编号，缺少绑定时标识为空。
func targetAssetIdentity(asset topologyVisionAsset, quote string) (string, bool) {
	diagramName, reportName := strings.TrimSpace(asset.DiagramName), strings.TrimSpace(asset.ReportName)
	if !specificTargetAssetName(reportName) || !containsTopologyAssetSubject(quote, reportName) {
		return "", false
	}
	id := strings.TrimSpace(asset.DeviceID)
	if topologyAssetIdentifier.MatchString(strings.ToLower(id)) && len([]rune(id)) <= 40 &&
		containsTopologyAssetSubject(asset.DiagramQuote, id) && containsTopologyAssetSubject(quote, id) {
		return id, true
	}
	if targetAssetNameKey(diagramName) == targetAssetNameKey(reportName) {
		return reportName, false
	}
	return "", false
}

// targetAliasReport 用途 在视觉省略设备出处时，从同报告 R02 定位唯一的名称对应。
// 参数 job、label 为当前原件的视觉任务及原图所见设备名。
// 返回值 精确匹配的设备名称引文。存在不同正文位置时仍交人工对照。
func targetAliasReport(job targetVisionJob, label string) (Evidence, bool) {
	var ref Evidence
	if !specificTargetAssetName(label) {
		return ref, false
	}
	for _, source := range job.sources {
		if source.Ref.materialKey() != job.doc.materialKey() || source.Ref.Kind != "" ||
			source.Ref.Location == "" {
			continue
		}
		for _, clause := range topologyQuantityClauses(source.Prompt.Text) {
			if containsOne(clause, []string{"未部署", "不部署", "未配置", "不配置", "未设置", "不设置", "不涉及"}) {
				continue
			}
			quote, found := topologyLabelQuote(clause, label)
			if !found {
				continue
			}
			if ref.Location != "" && ref.Location != source.Ref.Location {
				return Evidence{}, false
			}
			ref, ref.Quote = source.Ref, quote
		}
	}
	return ref, ref.Location != ""
}

// specificTargetAssetName 用途 拒绝使用空名称、通用图例或过长叙述作为具体设备。
// 参数 name 为图像转录或 R02 检查项中声明的设备名称。
// 返回值 可用作设备资产的具体名称时为真。
func specificTargetAssetName(name string) bool {
	return len([]rune(name)) >= 2 && len([]rune(name)) <= 48 &&
		!slices.Contains([]string{"设备", "设备组", "网络设备", "节点", "网络", "资产", "拓扑"}, comparable(name))
}

// targetAssetChecks 用途 分别对同一设备的名称、台数及部署位置作出独立结论。
// 参数 doc、asset、subject、sameID、nameOnly、refs 为原件、转录、标识、同编号、仅核名称及出处。
// 返回值 每项独立的已核值、差异或部分范围待核。
func targetAssetChecks(doc Document, asset topologyVisionAsset, subject string, sameID, nameOnly bool,
	refs []Evidence,
) []AuditSubcheck {
	name := reviewFinding{Kind: "checked", Source: "local_rules", Field: topologyAssetIdentityField,
		Subject: subject, DiagramAssetName: asset.DiagramName, DescriptionAssetName: asset.ReportName, Evidence: refs,
		Text: "拓扑图和 R02 均记载设备「" + asset.ReportName + "」。"}
	if comparable(asset.DiagramName) != comparable(asset.ReportName) {
		name = verifyTopologyAssetName(name, topologyAssetFindingEvidence(name))
	}
	checks := []AuditSubcheck{targetAssetSubcheck(doc, "设备名称 · "+subject, name)}
	strippedServerOrdinal := comparable(asset.DiagramName) != comparable(asset.ReportName) &&
		(topologyServerOrdinal.MatchString(topologyLabelKey(asset.DiagramName)) ||
			topologyServerOrdinal.MatchString(topologyLabelKey(asset.ReportName)))
	if nameOnly || !sameID && strippedServerOrdinal {
		return checks
	}
	count := reviewFinding{Field: topologyAssetCountField, Subject: asset.ReportName, Evidence: refs}
	if asset.ExplicitCount && asset.Count > 0 {
		if explicit, ok := explicitTopologyAssetCount(asset, refs); ok {
			checks = append(checks, targetAssetSubcheck(doc, "设备数量 · "+subject, explicit))
		}
	} else if diagramOK, reportOK := targetAssetHasNumber(refs[0], asset.ReportName), targetAssetHasNumber(refs[1], asset.ReportName); diagramOK || reportOK {
		// 兼容旧版视觉回执：只有图中确有可解析数量时才进入旧口径的数量比对。
		count = verifyTopologyAssetCount(count, refs)
		checks = append(checks, targetAssetSubcheck(doc, "设备数量 · "+subject, count))
	}
	if position, ok := targetAssetLocation(asset, subject, sameID, refs); ok {
		checks = append(checks, targetAssetSubcheck(doc, "设备部署位置 · "+subject, position))
	}
	return checks
}

// explicitTopologyAssetCount 用途 仅在视觉模型明确读到图中数量时与 R02 明确数量比对。
// 参数 asset、refs 为视觉设备回执和图文双方出处。
// 返回值 可核对的数量结论；R02 未写数量或未给同一设备范围时不下结论。
func explicitTopologyAssetCount(asset topologyVisionAsset, refs []Evidence) (reviewFinding, bool) {
	if len(refs) < 2 || !asset.ExplicitCount || asset.Count <= 0 {
		return reviewFinding{}, false
	}
	report, ok := topologyAmountFromQuote(refs[1].Quote, asset.ReportName)
	if !ok || report.count <= 0 {
		return reviewFinding{}, false
	}
	finding := reviewFinding{Field: topologyAssetCountField, Subject: asset.ReportName, Evidence: refs}
	if report.count != asset.Count {
		finding.Kind = "defect"
		finding.Text = fmt.Sprintf("拓扑图与 R02 的设备数量不一致，图中为 %d %s，正文为 %d %s。",
			asset.Count, report.unit, report.count, report.unit)
		return finding, true
	}
	finding.Kind = "checked"
	finding.Text = fmt.Sprintf("拓扑图与 R02 均明确记载设备数量为 %d %s。", asset.Count, report.unit)
	return finding, true
}

// targetAssetHasNumber 用途 识别确有一侧原文写明设备数量的资产。
// 参数 ref、subject 为当前一侧的原件摘录与设备名称。
// 返回值 能读取带单位和对象归属的单一数量时为真。
func targetAssetHasNumber(ref Evidence, subject string) bool {
	_, ok := topologyAmountFromQuote(ref.Quote, subject)
	return ok
}

// targetAssetLocation 用途 比较同一设备在双方明确记载的部署范围。
// 参数 asset、subject、sameID、refs 为设备转录、标识、编号对应状态与图文各侧出处。
// 返回值 有证据的部署结论，设备编号不清时不把不同区域中的同名设备判成冲突。
func targetAssetLocation(asset topologyVisionAsset, subject string, sameID bool,
	refs []Evidence,
) (reviewFinding, bool) {
	if !targetAssetZoneInQuote(refs[0].Quote, asset.DiagramName, asset.DiagramZone) ||
		!targetAssetZoneInQuote(refs[1].Quote, asset.ReportName, asset.ReportZone) {
		return reviewFinding{}, false
	}
	same := comparable(asset.DiagramZone) == comparable(asset.ReportZone)
	if !same && !sameID {
		return reviewFinding{}, false
	}
	finding := reviewFinding{Kind: "checked", Source: "local_rules", Field: topologyAssetLocationField, Subject: subject, Evidence: refs}
	if same {
		finding.Text = fmt.Sprintf("设备「%s」在拓扑图和 R02 均部署于%s。", subject, asset.ReportZone)
	} else {
		finding.Kind = "defect"
		finding.Text = fmt.Sprintf("同一设备「%s」部署位置不一致，图中为%s，R02 为%s。", subject, asset.DiagramZone, asset.ReportZone)
	}
	return finding, true
}

// targetAssetZoneInQuote 用途 确认设备和部署区域位于同一连续语句。
// 参数 quote、device、zone 为具体引文、设备名称和区域实际名称。
// 返回值 可定位且未跨其他语句借用区域名时为真。
func targetAssetZoneInQuote(quote, device, zone string) bool {
	return topologyObservedZoneName.MatchString(zone) &&
		slices.ContainsFunc(topologyQuantityClauses(quote), func(clause string) bool {
			return containsTopologyAssetSubject(clause, device) && containsTopologyAssetSubject(clause, zone)
		})
}

// targetAssetSubcheck 用途 为各设备值保留稳定的物理范围和双方出处。
// 参数 doc、title、finding 为报告、业务子项标题和已核发现。
// 返回值 可在不同设备、不同字段间保持独立的终审回执。
func targetAssetSubcheck(doc Document, title string, finding reviewFinding) AuditSubcheck {
	finding.CheckKey, finding.Code = finding.Field, "R02"
	out := AuditSubcheck{RuleID: "assets", Key: finding.Field, Title: title, Message: finding.Text,
		Status: subcheckFindingStatus(finding.Kind), Evidence: finding.Evidence, finding: finding}
	setFieldOccurrence(&out, doc, finding.Evidence[0].Location+"\x00"+comparable(finding.Subject)+"\x00"+
		finding.Evidence[len(finding.Evidence)-1].Location)
	out.target = finding.Evidence[0]
	return out
}
