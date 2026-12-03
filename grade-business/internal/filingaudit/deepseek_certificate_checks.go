package filingaudit

import (
	"slices"
	"strings"
)

// scopedFilingFinding 用途 分派可以由实际备案字段校正的发现。
// 参数 rule、finding、index 为规则、单条发现及本轮证据。
// 返回值 校正后的发现及是否已经核对。
func scopedFilingFinding(rule string, finding reviewFinding, index map[string]preparedSource) (reviewFinding, bool) {
	if rule == "business_description" &&
		(finding.Field == interconnectionConsistencyField || claimsInterconnectionConflict(finding.Text) ||
			finding.Field == filingInterconnectionField && containsOne(finding.Text, []string{"报告", "R03-05", "拓扑"})) {
		finding.Field = interconnectionConsistencyField
		if finding.Kind == "defect" || finding.Kind == "cross_defect" {
			// 全批原件与已批准的图像由发布阶段配对，模型摘录仅保留为待核依据。
			finding.Kind, finding.Source, finding.Text = "pending", "local_rules", interconnectionReviewPending
		}
		return finding, true
	}
	if verified, ok := verifyFilingDetailFact(rule, finding, index); ok {
		return verified, true
	}
	switch rule {
	case "filing_certificate":
		return verifyFilingCertificateFact(finding, index)
	case filingObjectField:
		return verifyFilingObjectFact(finding, index)
	default:
		return verifyFilingFact(rule, finding, index)
	}
}

// verifyFilingCertificateFact 用途 分别核对采用标记、附图事实和可读证明内容。
// 参数 finding 为模型发现，index 为此次审核的可用证据。
// 返回值 已按原件限定的结论及是否找到原件依据。
func verifyFilingCertificateFact(finding reviewFinding, index map[string]preparedSource) (reviewFinding, bool) {
	if technology, matched := strings.CutSuffix(finding.Field, "_certificate_number_comparison"); matched &&
		(technology == "cloud" || technology == "bigdata") {
		return compareCertificateNumbers(finding, index, technology), true
	}
	if finding, ok := verifyCloudCertificateImage(finding, index); ok {
		return finding, true
	}
	technology, field, ok := strings.Cut(finding.Field, "_")
	if !ok || technology != "cloud" && technology != "bigdata" {
		return finding, false
	}
	switch field {
	case "adoption":
		refs, choice := filingTechnologyChoice(index, technology, finding.Evidence)
		if choice != "" {
			return checkedCertificateFact(finding, refs), true
		}
	case "certificate_presence", "certificate_content":
		refs := filingCertificateImages(index, technology, finding.Evidence)
		if len(refs) == 0 {
			return finding, false
		}
		if field == "certificate_presence" {
			return checkedCertificateFact(finding, refs), true
		}
		if !hasReadableCertificate(index, technology, finding.Evidence) {
			finding.Kind = "pending"
			finding.Source, finding.Evidence = "local_rules", refs
			finding.Text = "备案表表四大数据平台备案证明已附图，图中关键信息需人工复核。"
			return finding, true
		}
	}
	return finding, false
}

// checkedCertificateFact 用途 将已经核实的表四事实写回发现。
// 参数 finding 为模型发现，refs 为能够支持该字段的原件。
// 返回值 有原件定位的已核对事实。
func checkedCertificateFact(finding reviewFinding, refs []Evidence) reviewFinding {
	finding.Kind, finding.Source = "checked", "local_rules"
	finding.Text, finding.Evidence = refs[0].Quote, refs
	return finding
}

// uniqueCertificateDocument 用途 为一条证明结论锁定实际核查的备案表。
// 参数 index 为本轮来源，refs 为该条发现的已验引文。
// 返回值 唯一备案表身份，以及是否可以完成归属。
func uniqueCertificateDocument(index map[string]preparedSource, refs []Evidence) (Evidence, bool) {
	var forms, cited []Evidence
	for _, item := range index {
		if item.Prompt.Category != form || slices.ContainsFunc(forms, func(ref Evidence) bool {
			return sameFilingEvidenceDocument(ref, item.Ref)
		}) {
			continue
		}
		forms = append(forms, item.Ref)
		if slices.ContainsFunc(refs, func(ref Evidence) bool { return sameFilingEvidenceDocument(ref, item.Ref) }) {
			cited = append(cited, item.Ref)
		}
	}
	if len(cited) == 1 {
		return cited[0], true
	}
	if len(cited) == 0 && len(forms) == 1 {
		return forms[0], true
	}
	return Evidence{}, false
}

// filingCertificateImages 用途 取得唯一证明栏中已经定位的内嵌图片。
// 参数 index、technology、evidence 为出处、云或大数据类别及该发现的引用。
// 返回值 同一备案表同一栏的图片存在依据，不能确定归属时为空。
func filingCertificateImages(index map[string]preparedSource, technology string, evidence []Evidence) []Evidence {
	formRef, ok := uniqueCertificateDocument(index, evidence)
	if !ok {
		return nil
	}
	var refs, cited []Evidence
	var slot string
	ambiguous := false
	for _, source := range index {
		ref := source.Ref
		if ref.Kind != certificateImageKind+technology || !sameFilingEvidenceDocument(ref, formRef) ||
			slices.Contains(refs, ref) {
			continue
		}
		refs = append(refs, ref)
		if slices.ContainsFunc(evidence, func(item Evidence) bool {
			return sameFilingEvidenceDocument(item, ref) && item.Location == ref.Location && item.Kind == ref.Kind
		}) {
			cited = append(cited, ref)
		}
		ambiguous = ambiguous || len(refs) > 1 && (slot == "" || slot != source.CertificateSlot)
		slot = source.CertificateSlot
	}
	if ambiguous {
		return cited
	}
	slices.SortFunc(refs, func(a, b Evidence) int { return strings.Compare(a.Location, b.Location) })
	return refs
}

// filingTechnologyChoice 用途 读取所核对备案表中采用栏实际勾选。
// 参数 index、technology、refs 为原件索引、技术类别和模型已核验引用。
// 返回值 带材料范围的选项原文，以及 yes、no 或不确定时的空值。
func filingTechnologyChoice(index map[string]preparedSource, technology string, refs []Evidence) ([]Evidence, string) {
	identity, ok := uniqueCertificateDocument(index, refs)
	if !ok {
		return nil, ""
	}
	for _, source := range index {
		if !sameFilingEvidenceDocument(identity, source.Ref) || len(source.OriginalText) == 0 {
			continue
		}
		doc := Document{Kind: form, AttachmentID: identity.AttachmentID,
			FileName: identity.FileName, ScopeID: identity.ScopeID, Lines: source.OriginalText}
		fields, anchored := anchoredTechnologyFields(doc, technology)
		if !anchored {
			fields = collect([]Document{doc})[form][technology]
		}
		choices, evidence := valuesFor(fields, technologyChoice)
		if len(choices) == 1 && len(evidence) != 0 {
			return evidence, choices[0]
		}
	}
	return nil, ""
}

// hasReadableCertificate 用途 区分实际证明观察、可信对应的独立证明及仅有的附图位置。
// 参数 index、technology、refs 为本轮出处、证明类别与该事项引用。
// 返回值 确实引用对应技术下可以核对内容的原件时为真。
func hasReadableCertificate(index map[string]preparedSource, technology string, refs []Evidence) bool {
	for _, source := range index {
		if !slices.ContainsFunc(refs, func(ref Evidence) bool {
			return sameFilingEvidenceDocument(ref, source.Ref) && ref.Location == source.Ref.Location &&
				(ref.Kind == "image" || ref.Kind == "") && ref.Quote != "" &&
				strings.Contains(source.Prompt.Text, ref.Quote)
		}) {
			continue
		}
		if source.Ref.Kind == "image" && source.Prompt.CertificateTechnology == technology ||
			source.Prompt.Category == "filing_certificate" && standaloneCertificateTechnology(source.Ref.FileName+" "+source.Prompt.Text) == technology {
			return true
		}
	}
	return false
}

// standaloneCertificateTechnology 用途 从原件名称或可读内容识别独立证明的技术类别。
// 参数 text 为实际来源名称和原文。
// 返回值 无歧义的技术类别，无法识别时为空。
func standaloneCertificateTechnology(text string) string {
	cloud := containsOne(text, []string{"云平台", "云计算", "云服务"})
	bigdata := strings.Contains(text, "大数据")
	if cloud && !bigdata {
		return "cloud"
	}
	if bigdata && !cloud {
		return "bigdata"
	}
	return ""
}

// guardFilingCertificateStatus 用途 避免用已附图片或错误的技术勾选得出整项通过。
// 参数 result 为模型结论和已验原件，index 为本轮可用事实。
// 返回值 带原件事实或待核实内容的核验结果。
func guardFilingCertificateStatus(result Result, index map[string]preparedSource) Result {
	if result.RuleID != "filing_certificate" {
		return result
	}
	result = guardCertificateNumberClaims(result, index)
	switch result.Status {
	case "not_applicable":
		cloud, cloudChoice := filingTechnologyChoice(index, "cloud", result.Evidence)
		bigdata, bigdataChoice := filingTechnologyChoice(index, "bigdata", result.Evidence)
		if cloudChoice != "no" || bigdataChoice != "no" {
			result.Status = "manual"
			result.Message = "请按表四实选的云计算及大数据场景确认备案证明的适用条件。"
		}
		result.Evidence = mergeProvenIssues(result, Result{Evidence: slices.Concat(cloud, bigdata)}).Evidence
	case "pass":
		var pending []string
		for _, technology := range []string{"cloud", "bigdata"} {
			refs := filingCertificateImages(index, technology, result.Evidence)
			choices, choice := filingTechnologyChoice(index, technology, result.Evidence)
			if choice == "no" || hasReadableCertificate(index, technology, result.Evidence) {
				continue
			}
			if len(refs) != 0 {
				pending = append(pending, certificateImageReviewMessage(technology))
				result.Evidence = mergeProvenIssues(result, Result{Evidence: refs}).Evidence
			} else if choice == "yes" {
				label := certificateTechnologyLabel(technology)
				pending = append(pending, "请核对表四所选"+label+"备案证明是否提供及其原件内容。")
				result.Evidence = mergeProvenIssues(result, Result{Evidence: choices}).Evidence
			}
		}
		if len(pending) != 0 {
			result.Status = "manual"
			result.Message = certificatePendingMessage(result.Message, strings.Join(pending, "\n"))
		}
	}
	return result
}

// guardCertificateNumberClaims 用途 旧模式给出的编号一致或矛盾也必须经本机精确核验。
// 参数 result、index 为本轮结论与出处索引。
// 返回值 用可信原件结论更正号段比对，其他证明状态独立保留。
func guardCertificateNumberClaims(result Result, index map[string]preparedSource) Result {
	var changes []filingAdjustment
	for _, line := range protectionMessageLines(result.Message) {
		if !containsOne(line, []string{"平台备案编号", "平台备案号"}) ||
			!containsOne(line, []string{"一致", "不同", "相同", "不符", "矛盾", "冲突", "比对"}) {
			continue
		}
		tech := standaloneCertificateTechnology(line)
		finding := reviewFinding{Field: tech + "_certificate_number_comparison", Evidence: result.Evidence}
		finding = compareCertificateNumbers(finding, index, tech)
		if finding.Kind == "cross_defect" {
			result.CrossMaterial = true
			result.findings = mergeReviewFindings(result.findings, []reviewFinding{finding})
		}
		changes = append(changes, filingAdjustment{original: line, finding: finding})
	}
	return reconcileFilingResult(result, changes)
}

// certificatePendingMessage 用途 输出证明待复核结论，并保留同项已完成的本地编号核对。
// 参数 current、pending 为已校正的结论及需要复核的证明事项。
// 返回值 有必要说明和独立已核对事项的结论。
func certificatePendingMessage(current, pending string) string {
	var lines []string
	for _, line := range protectionMessageLines(current) {
		if strings.Contains(line, "已使用双方原件在本机核对一致") {
			lines = append(lines, line)
		}
	}
	return strings.Join(append(lines, pending), "\n")
}

// certificateTechnologyLabel 用途 提供可发布的证明所属平台类别。
// 参数 technology 为本地提取的技术标识。
// 返回值 云或大数据平台的中文名称。
func certificateTechnologyLabel(technology string) string {
	if technology == "bigdata" {
		return "大数据平台"
	}
	return "云平台"
}

// certificateImageReviewMessage 用途 说明已定位原图及人工核对内容。
// 参数 technology 为对应证明的技术类别。
// 返回值 单句待核对提示。
func certificateImageReviewMessage(technology string) string {
	if technology == "cloud" {
		return "备案表表四云平台备案证明已附图，图中关键信息需人工复核。"
	}
	return "备案表表四大数据平台备案证明已附图，图中关键信息需人工复核。"
}

// verifyCloudCertificateImage 用途 用实际附图校正关于缺图、模糊和无法比对的意见。
// 参数 finding、index 为单条意见及本轮的原件、已批准图像观察。
// 返回值 已附图的可定位结论及是否归入云证明图像核查。
func verifyCloudCertificateImage(finding reviewFinding, index map[string]preparedSource) (reviewFinding, bool) {
	if cloudImageClaim(finding.Text) == "" && finding.Field != "cloud_certificate_presence" && finding.Field != "cloud_certificate_content" {
		return finding, false
	}
	refs := filingCertificateImages(index, "cloud", finding.Evidence)
	if len(refs) == 0 {
		return finding, false
	}
	if finding.Field == "cloud_certificate_presence" {
		return checkedCertificateFact(finding, refs), true
	}
	if hasReadableCertificate(index, "cloud", finding.Evidence) {
		return finding, false
	}
	finding.Field, finding.Kind, finding.Source = "cloud_certificate_content", "pending", "local_rules"
	finding.Text, finding.Evidence = certificateImageReviewMessage("cloud"), refs
	return finding, true
}

// cloudImageClaim 用途 识别同一云证明图像的提供、清晰度及原件可读性问题。
// 参数 text 为模型或前序审核的逐条说明。
// 返回值 可独立核验的云证明图像字段标识。
func cloudImageClaim(text string) string {
	if standaloneCertificateTechnology(text) == "cloud" &&
		containsOne(text, []string{"备案证明", "平台备案编号"}) &&
		containsOne(text, []string{"图片", "图像", "附图", "模糊", "未提供", "缺少", "未附", "无法核清"}) {
		return "cloud_certificate_content"
	}
	return ""
}

// isUnusedBigDataIssue 用途 识别大数据采用条件覆盖的专属检查。
// 参数 rule、field、text 为审核项、字段及意见文字。
// 返回值 仅涉及大数据专属分支时为真。
func isUnusedBigDataIssue(rule, field, text string) bool {
	switch rule {
	case "filing_certificate", "assets", "carried_data":
		if strings.HasPrefix(field, "bigdata_") {
			return true
		}
		if standaloneCertificateTechnology(text) != "bigdata" {
			return false
		}
		return rule == "filing_certificate" ||
			containsOne(text, []string{"大数据应用场景", "大数据平台", "大数据系统组成", "大数据出境", "大数据技术"})
	default:
		return false
	}
}

// guardUnusedBigData 用途 在表四明确未采用大数据时跳过该技术独立检查。
// 参数 result、index 为审核结果及同轮可定位的原件。
// 返回值 保留仍适用的云端及其他审核结果。
func guardUnusedBigData(result Result, index map[string]preparedSource) Result {
	switch result.RuleID {
	case "filing_certificate", "assets", "carried_data":
	default:
		return result
	}
	bigdata, choice := filingTechnologyChoice(index, "bigdata", result.Evidence)
	if choice != "no" {
		return result
	}
	if result.RuleID == "filing_certificate" {
		cloud, cloudChoice := filingTechnologyChoice(index, "cloud", result.Evidence)
		if cloudChoice == "no" {
			return Result{RuleID: result.RuleID, Status: "not_applicable", Evidence: slices.Concat(cloud, bigdata),
				Message: "备案表表四明确未采用云计算和大数据，备案证明不适用。"}
		}
	}
	result.findings = slices.DeleteFunc(slices.Clone(result.findings), func(finding reviewFinding) bool {
		return isUnusedBigDataIssue(result.RuleID, finding.Field, finding.Text)
	})
	lines := protectionMessageLines(result.Message)
	retained := slices.DeleteFunc(slices.Clone(lines), func(line string) bool {
		return isUnusedBigDataIssue(result.RuleID, "", line)
	})
	if len(retained) == len(lines) {
		return result
	}
	if len(retained) == 0 {
		result.Status = "manual"
		result.Message = "待核对本项适用字段。"
		if result.RuleID == "filing_certificate" {
			result.Message = "待核对表四云计算备案证明的适用条件及可用原件。"
		}
		return result
	}
	result.Message = strings.Join(retained, "\n")
	if result.Status == "fail" && !slices.ContainsFunc(result.findings, func(finding reviewFinding) bool {
		return finding.Kind == "defect" || finding.Kind == "cross_defect"
	}) && !slices.ContainsFunc(retained, func(line string) bool {
		text := strings.TrimSpace(issueNumber.ReplaceAllString(line, ""))
		return !skipIssueLine(text) && !protectionPendingLine(text) &&
			!strings.HasPrefix(text, "待核实") && !strings.HasPrefix(text, "需人工")
	}) {
		result.Status = "manual"
	}
	return result
}

// legacyCertificateAbsenceTechnology 用途 识别明确指向证明提供情况的旧式缺件说明。
// 参数 text 为模型输出的一条原始审核意见。
// 返回值 可以核对的云或大数据类别，内容审核或归属不明时为空。
func legacyCertificateAbsenceTechnology(text string) string {
	if !strings.Contains(text, "备案证明") ||
		!containsOne(text, []string{"附件名称", "附件名", "未提供", "未见", "缺少", "未附"}) ||
		containsOne(text, []string{"内容", "清晰", "无法辨认", "归属不明", "真伪"}) {
		return ""
	}
	return standaloneCertificateTechnology(text)
}
