package filingaudit

import (
	"slices"
	"strings"
)

// localTopologyTextReceipts 用途 在同一报告内逐图核对本机 OCR 读取的具体标签。
// 参数 spec、job、sources 为审核检查点、对象计划及未裁剪的原件出处。
// 返回值 附图像位置和正文引文的独立回执。有具体标签未核实时保留图文待核。
func localTopologyTextReceipts(spec checkpointRegistration, job semanticJob, sources []preparedSource) []semanticReceipt {
	var receipts []semanticReceipt
	for _, picture := range sources {
		if !isTopologyOCRHint(picture.Ref) || picture.Prompt.Metadata.ObjectID != job.owner {
			continue
		}
		labels, refs, unmatched := matchedTopologyText(job, picture, sources)
		if len(labels) == 0 && len(unmatched) == 0 {
			continue
		}
		result := Result{RuleID: spec.RuleID, Status: "pass", CheckKeys: []string{spec.CheckpointID},
			Message:  "已核对拓扑图与报告正文共同出现的名称：" + strings.Join(labels, "、"),
			Evidence: refs, structuredOnly: true}
		if len(unmatched) != 0 {
			result.Status = "manual"
			result.Message = "请查看拓扑原图，核对正文尚未匹配的设备或分区名称：" + strings.Join(unmatched, "、")
		}
		receipts = append(receipts, semanticReceipt{spec: spec, result: result})
	}
	return receipts
}

// semanticTopologyTextReceipt 用途 复用已发出的旧格式拓扑检查点，记录其中实际核对过的名称。
// 参数 spec、job、item、index 为旧检查点、同对象章节包、模型回执和送审出处。
// 返回值 保留旧回执可验证的原图和正文，实际生产改由本机逐图登记完整状态。
func semanticTopologyTextReceipt(spec checkpointRegistration, job semanticJob, item semanticModelItem,
	index map[string]preparedSource,
) semanticReceipt {
	var preferred []preparedSource
	for _, ref := range item.Evidence {
		if source, _, ok := semanticJobCitation(job, spec.RuleID, ref.citation(), index); ok {
			preferred = append(preferred, source)
		}
	}
	result := Result{RuleID: spec.RuleID, Status: "manual", CheckKeys: []string{spec.CheckpointID},
		Message: "请查看拓扑原图，核对设备或分区名称。"}
	for _, picture := range job.sources {
		if !isTopologyOCRHint(picture.Ref) || picture.Prompt.Metadata.ObjectID != job.owner {
			continue
		}
		labels, refs, _ := matchedTopologyText(job, picture, slices.Concat(preferred, job.sources))
		result.Evidence = append(result.Evidence, picture.Ref)
		if len(labels) != 0 {
			result.Status = "pass"
			result.Message = "已核对拓扑图与报告正文共同出现的名称：" + strings.Join(labels, "、")
			result.Evidence = refs
			break
		}
	}
	return semanticReceipt{spec: spec, result: result, absent: len(result.Evidence) == 0}
}

// matchedTopologyText 用途 在同一报告的 R02 正文中核对具体设备和分区名称。
// 参数 job、picture、sources 为同对象计划、一个本机转写出处和候选正文。
// 返回值 已核标签、带实际片段的双边作证以及未匹配标签。
func matchedTopologyText(job semanticJob, picture preparedSource, sources []preparedSource) ([]string, []Evidence, []string) {
	labels := strings.Split(strings.TrimPrefix(picture.Prompt.Text, topologyOCRLabelPrefix), " · ")
	var matched, unmatched []string
	refs := []Evidence{picture.Ref}
	for _, label := range labels {
		if label == "" || slices.Contains([]string{"服务器", "分区", "机房", "网络拓扑图", "网段", "区域"}, label) {
			continue
		}
		var found bool
		for _, source := range sources {
			meta := source.Prompt.Metadata
			if meta == nil || meta.ObjectID != job.owner || meta.DocType != report || meta.SectionCode != "R02" ||
				source.Ref.materialKey() != picture.Ref.materialKey() || source.Ref.Kind != "" ||
				!topologyAssetNarrative(source.Prompt.Text) {
				continue
			}
			quote, located := topologyLabelQuote(source.Prompt.Text, label)
			if !located {
				continue
			}
			ref := source.Ref
			ref.Quote = quote
			if !slices.Contains(refs, ref) {
				refs = append(refs, ref)
			}
			matched = append(matched, label)
			found = true
			break
		}
		if !found {
			unmatched = append(unmatched, label)
		}
	}
	return matched, refs, unmatched
}

// topologyLabelKey 用途 忽略标签比对中的排版、大小写差异并保留设备型号。
// 参数 text 为待核标签或相应报告字面原文。
// 返回值 局部设备对照用的归一形式。
func topologyLabelKey(text string) string {
	return strings.ToLower(normalizedEvidenceText(text))
}

// reconcileTopologyOCRWithVision 用途 在生产语义回执登记前重算已有当前视觉回执的同图 OCR 线索。
// 参数 jobs、sources、visuals 分别为语义任务计划、全量原文和当前任务的视觉回执。
// 返回值 仍待人工核对的标签并入同图名称问题后的视觉子项。
func reconcileTopologyOCRWithVision(jobs []semanticJob, sources []preparedSource, visuals []AuditSubcheck) []AuditSubcheck {
	for i := range jobs {
		job := &jobs[i]
		for _, doc := range job.docs {
			index := slices.IndexFunc(job.local, func(receipt semanticReceipt) bool {
				return receipt.spec.CheckpointID == topologyOCRCheck && len(receipt.result.Evidence) != 0 &&
					receipt.result.Evidence[0].materialKey() == doc.materialKey()
			})
			if index < 0 || len(doc.TargetImages) != 1 || !isReportTopology(doc, doc.TargetImages[0]) {
				continue
			}
			image := doc.TargetImages[0]
			observations := targetTopologyTextObservations(doc, image, visuals)
			if len(observations) == 0 {
				continue
			}
			spec := job.local[index].spec
			job.local = slices.DeleteFunc(job.local, func(receipt semanticReceipt) bool {
				return receipt.spec == spec && len(receipt.result.Evidence) != 0 &&
					receipt.result.Evidence[0].materialKey() == doc.materialKey() &&
					visualLocationIncludes(receipt.result.Evidence[0].Location, image.Location)
			})
			for ordinal, picture := range topologyOCRSources(doc, observations) {
				if !visualLocationIncludes(picture.Ref.Location, image.Location) {
					continue
				}
				bindSemanticSource(&picture, job.owner, "R02", len(doc.Lines)+ordinal+1)
				visuals = restoreTopologyOCRLabels(job, spec, doc, picture, sources, observations[0].Ref, visuals)
			}
		}
	}
	return visuals
}

// targetTopologyTextObservations 用途 从当前已获准的目标图片回执提取可信的原图观察。
// 参数 doc、image、visuals 为当前报告、实际送审原图和当前任务的视觉回执。
// 返回值 原图定位及可信转录。单份报告的另一张图、其他版本和 OCR 未送检标签不会纳入。
func targetTopologyTextObservations(doc Document, image Image, visuals []AuditSubcheck) []preparedSource {
	var sources []preparedSource
	for _, item := range visuals {
		if !isTargetImageReceipt(item, doc, image) && !targetUnmatchedAssetReview(item, Evidence{
			AttachmentID: doc.AttachmentID, FileName: doc.FileName, ScopeID: doc.ScopeID,
			Location: image.Location, VisualRegionID: visualRegionID(image),
		}) {
			continue
		}
		for _, ref := range item.Evidence {
			if topologyImageObservation(ref) {
				sources = append(sources, preparedSource{Prompt: promptSource{RuleID: "assets"}, Ref: ref,
					VisualStatus: topologyObserved})
			}
		}
	}
	return sources
}

// restoreTopologyOCRLabels 用途 保留同图有真实用途的 OCR 补充标签并归并其人工核对事项。
// 参数 job、spec、doc、picture、sources、image、visuals 为任务、职责、报告、线索、原文、原图及回执。
// 返回值 未匹配线索与该图视觉待核合并后的回执。
func restoreTopologyOCRLabels(job *semanticJob, spec checkpointRegistration, doc Document,
	picture preparedSource, sources []preparedSource, image Evidence, visuals []AuditSubcheck,
) []AuditSubcheck {
	matched, refs, unmatched := matchedTopologyText(*job, picture, sources)
	if len(matched) > 0 {
		job.local = append(job.local, semanticReceipt{spec: spec, result: Result{
			RuleID: spec.RuleID, Status: "pass", CheckKeys: []string{spec.CheckpointID}, Evidence: refs,
			Message: "已核对拓扑图与报告正文共同出现的名称：" + strings.Join(matched, "、"), structuredOnly: true,
		}})
	}
	if len(unmatched) == 0 {
		return visuals
	}
	labels := strings.Join(unmatched, "、")
	finding := reviewFinding{Kind: "pending", Source: "local_rules", Field: topologyAssetIdentityField,
		Subject: "图中未匹配设备", Place: image.Location, DiagramAssetName: labels,
		Text: topologyUnmatchedReviewText(labels), Evidence: []Evidence{image, picture.Ref}}
	visuals = append(visuals, targetAssetSubcheck(doc, "同图设备名称待核", finding))
	return consolidateTargetAssetReviews(doc, visuals, image)
}
