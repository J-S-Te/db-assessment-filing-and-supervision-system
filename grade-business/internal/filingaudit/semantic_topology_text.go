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
				!topologyAssetNarrative(source.Prompt.Text) ||
				!containsTopologyAssetSubject(topologyLabelText(source.Prompt.Text), topologyLabelText(label)) {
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

// topologyLabelQuote 用途 找到设备标签或已知同义写法在报告中的连续原句。
// 参数 text、label 分别为报告正文及 OCR 标签。
// 返回值 未经改写的原文片段和定位结果。
func topologyLabelQuote(text, label string) (string, bool) {
	if quote, ok := semanticQuoteSpanWith(text, label, topologyLabelKey); ok {
		return quote, true
	}
	alias := strings.NewReplacer("座席", "坐席", "坐席", "座席").Replace(label)
	return semanticQuoteSpanWith(text, alias, topologyLabelKey)
}

// topologyLabelText 用途 统一设备标签中常见的坐席写法并保持原有词界。
// 参数 text 为 OCR 标签或报告正文。
// 返回值 可用于设备词界校验的内容。
func topologyLabelText(text string) string {
	return strings.ReplaceAll(text, "座席", "坐席")
}

// topologyLabelKey 用途 忽略标签比对中的排版、大小写差异并保留设备型号。
// 参数 text 为待核标签或相应报告字面原文。
// 返回值 局部设备对照用的归一形式。
func topologyLabelKey(text string) string {
	return strings.ToLower(normalizedEvidenceText(text))
}
