package filingaudit

import (
	"slices"
	"strings"
)

// scopedFilingFinding 用途 分派可以由实际备案字段校正的发现。
// 参数 rule、finding、index 为规则、单条发现及本轮证据。
// 返回值 校正后的发现及是否已经核对。
func scopedFilingFinding(rule string, finding reviewFinding, index map[string]preparedSource) (reviewFinding, bool) {
	if isMaterialChecklistDefect(finding) {
		return guardMaterialChecklistScope(finding, index), true
	}
	if verified, ok := verifySubsystemTableClaim(finding, index); ok {
		return verified, true
	}
	if verified, ok := pendingSingleSidedCrossFinding(finding, index); ok {
		return verified, true
	}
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
	case "assets":
		switch finding.Field {
		case cloudAdoptionField, bigDataAdoptionField:
			if finding.Kind == "cross_defect" || finding.Kind == "compare" || finding.Code == "R02" {
				return finding, false
			}
			return verifyFilingCertificateFact(finding, index)
		}
		return finding, false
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
		doc := Document{Kind: form, AttachmentID: identity.AttachmentID, proof: source.proof,
			FileName: identity.FileName, ScopeID: identity.ScopeID, Lines: source.OriginalText}
		choices, evidence := recordedFilingTechnology(doc, technology)
		if len(choices) == 1 && len(evidence) != 0 {
			return evidence, choices[0]
		}
	}
	return nil, ""
}

// recordedFilingTechnology 用途 从实际备案表原文读取同一技术的明确采用状态。
// 参数 doc、technology 为备案表及云计算或大数据类型。
// 返回值 实际选择及其出处，两处选择冲突时如实保留。
func recordedFilingTechnology(doc Document, technology string) ([]string, []Evidence) {
	fields, anchored := anchoredTechnologyFields(doc, technology)
	if !anchored {
		fields = collectedFields(doc)[form][technology]
	}
	return valuesFor(fields, technologyChoice)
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
			if choice == "no" {
				continue
			}
			label := certificateTechnologyLabel(technology)
			if choice == "" {
				pending = append(pending, "请核对表四"+label+"的实际选择及备案证明适用条件。")
			}
			if hasReadableCertificate(index, technology, result.Evidence) {
				continue
			}
			if len(refs) != 0 {
				pending = append(pending, certificateImageReviewMessage(technology))
				result.Evidence = mergeProvenIssues(result, Result{Evidence: refs}).Evidence
			} else if choice == "yes" {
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
	if rule == "assets" && (field == bigDataAdoptionField ||
		field == "" && strings.Contains(text, "大数据") && auditFactOwner("", text) == "assets") {
		// 表四明确选否仍需核对采用状态与 R02 是否矛盾，只有专属后续字段跳过。
		return false
	}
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
				Message: "备案表表四明确未采用云计算和大数据，备案证明不适用。",
				findings: slices.DeleteFunc(slices.Clone(result.findings), func(finding reviewFinding) bool {
					return finding.ForRule == ""
				})}
		}
	}
	result.findings = slices.DeleteFunc(slices.Clone(result.findings), func(finding reviewFinding) bool {
		return finding.ForRule == "" && isUnusedBigDataIssue(result.RuleID, finding.Field, finding.Text)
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
		return finding.ForRule == "" && (finding.Kind == "defect" || finding.Kind == "cross_defect")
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

// guardCertificateAdoptionConflicts 用途 让证明适用性复用最终已证实且与本表同对象的技术采用冲突。
// 参数 results 为已合并的逐规则结论，index 为本案已经定位的原件来源。
// 返回值 无，受影响的证明分支保留待核和实际采用原文。
func guardCertificateAdoptionConflicts(results []Result, index map[string]preparedSource) {
	cert := slices.IndexFunc(results, func(result Result) bool { return result.RuleID == "filing_certificate" })
	assets := slices.IndexFunc(results, func(result Result) bool { return result.RuleID == "assets" && result.Status == "fail" })
	if cert < 0 || assets < 0 {
		return
	}
	proof := &results[cert]
	formRef, identified := uniqueCertificateDocument(index, proof.Evidence)
	if !identified {
		return
	}
	for _, technology := range []string{"cloud", "bigdata"} {
		refs := certificateAdoptionConflict(results[assets], index, formRef, technology)
		if len(refs) == 0 {
			continue
		}
		*proof = pendingCertificateApplicability(*proof, technology, refs)
	}
}

// pendingCertificateApplicability 用途 将冲突技术的证明结论改为待核并保留独立检查。
// 参数 proof、technology、refs 为已有证明结论、技术类别及采用冲突的双方原文。
// 返回值 当前技术适用性待核，其他技术的独立问题继续保留。
func pendingCertificateApplicability(proof Result, technology string, refs []Evidence) Result {
	finding := reviewFinding{Kind: "pending", Field: technology + "_certificate_applicability",
		Source: "local_rules", Evidence: refs,
		Text: certificateTechnologyLabel(technology) + "备案证明适用性待核。请复核与本对象对应的技术采用状态。"}
	var changes []filingAdjustment
	proof.findings = slices.DeleteFunc(slices.Clone(proof.findings), func(item reviewFinding) bool {
		affected := item.ForRule == "" && strings.HasPrefix(item.Field, technology+"_certificate_")
		if affected {
			finding.Evidence = mergeProvenIssues(Result{Evidence: finding.Evidence}, Result{Evidence: item.Evidence}).Evidence
			changes = append(changes, filingAdjustment{original: item.Text})
		}
		return affected
	})
	if proof.Status == "not_applicable" {
		proof.Message = ""
		proof.Status = "manual"
	}
	for _, line := range protectionMessageLines(proof.Message) {
		if standaloneCertificateTechnology(line) == technology && strings.Contains(line, "证明") {
			changes = append(changes, filingAdjustment{original: line})
		}
	}
	for i := range changes {
		changes[i].finding = finding
	}
	changes = append(changes, filingAdjustment{finding: finding})
	proof = reconcileFilingResult(proof, changes)
	if proof.Status == "manual" {
		proof.CrossMaterial = false
	}
	proof.findings = mergeReviewFindings(proof.findings, []reviewFinding{finding})
	return proof
}

// certificateAdoptionConflict 用途 从资产结论选出当前备案表和其对应报告的已核实采用冲突。
// 参数 assets、index 为资产规则结论和本轮出处，formRef、technology 为本证明依附的备案表和技术。
// 返回值 可直接定位同对象采用冲突的证据，无已核事实时为空。
func certificateAdoptionConflict(assets Result, index map[string]preparedSource, formRef Evidence,
	technology string,
) []Evidence {
	field := cloudAdoptionField
	if technology == "bigdata" {
		field = bigDataAdoptionField
	}
	for _, finding := range assets.findings {
		if finding.ForRule != "" || finding.Field != field ||
			finding.Kind != "defect" && finding.Kind != "cross_defect" {
			continue
		}
		if confirmsCertificateAdoptionPair(finding.Evidence, index, formRef, technology) {
			return finding.Evidence
		}
	}
	lines := protectionMessageLines(assets.Message)
	for _, line := range lines {
		if protectionPendingLine(line) || skipIssueLine(line) || standaloneCertificateTechnology(line) != technology ||
			auditFactOwner("", line) != "assets" ||
			!containsOne(comparable(line), []string{"不同", "冲突", "不一致", "矛盾", "不符"}) {
			continue
		}
		refs := issueEvidence(assets.Evidence, line, len(lines) == 1)
		if confirmsCertificateAdoptionPair(refs, index, formRef, technology) {
			return refs
		}
	}
	return nil
}

// confirmsCertificateAdoptionPair 用途 核实当前表四及同一对象 R02 对同一技术给出相反的采用值。
// 参数 refs、index 为已核引文及本轮来源，formRef、technology 为证明对应的备案表与技术。
// 返回值 可定位实际采用栏且双方采用事实明确互斥时为真。
func confirmsCertificateAdoptionPair(refs []Evidence, index map[string]preparedSource,
	formRef Evidence, technology string,
) bool {
	formDoc, reportDoc := uniqueFilingReportPair(citedFilingDocuments(index, refs))
	if formDoc == nil || reportDoc == nil || formDoc.materialKey() != formRef.materialKey() ||
		!sameDateComparisonObject(*formDoc, *reportDoc) {
		return false
	}
	choices, formEvidence := recordedFilingTechnology(*formDoc, technology)
	if len(choices) != 1 || !slices.ContainsFunc(refs, func(ref Evidence) bool {
		return slices.ContainsFunc(formEvidence, func(original Evidence) bool {
			return original.materialKey() == ref.materialKey() && original.Location == ref.Location &&
				(strings.Contains(original.Quote, ref.Quote) || strings.Contains(ref.Quote, original.Quote))
		})
	}) {
		return false
	}
	reportChoice := reportCertificateAdoption(*reportDoc, refs, technology)
	return reportChoice != "" && reportChoice != choices[0]
}

// reportCertificateAdoption 用途 从实际引用的报告 R02 原文读取具体技术采用状态。
// 参数 doc、refs、technology 为报告、双边原文和对应技术。
// 返回值 同一报告中的明确采用值，无法定位、含混或有多种值时为空。
func reportCertificateAdoption(doc Document, refs []Evidence, technology string) string {
	sections := proofSectionsFor(doc)
	var choice string
	for i, line := range doc.Lines {
		if sections[i] != "02" && !strings.HasPrefix(comparable(line.Text), "r02") {
			continue
		}
		for _, ref := range refs {
			if ref.materialKey() != doc.materialKey() || ref.Location != line.Location {
				continue
			}
			actual := reportTechnologyChoice(ref.Quote, technology)
			if actual == "" {
				continue
			}
			if choice != "" && choice != actual {
				return ""
			}
			choice = actual
		}
	}
	return choice
}

// reportTechnologyChoice 用途 从报告的实际技术描述识别明确的采用或未采用。
// 参数 text、technology 为 R02 实际引文和待核技术。
// 返回值 明示 yes 或 no，描述仅涉及平台、计划或假设时为空。
func reportTechnologyChoice(text, technology string) string {
	var choice string
	label := map[string]string{
		"cloud": "云计算", "bigdata": "大数据", "mobile": "移动互联",
		"iot": "物联网", "industrial": "工业控制",
	}[technology]
	if label == "" {
		return ""
	}
	for _, part := range auditFactClauses(text) {
		plain := comparable(part)
		if containsOne(plain, []string{"计划", "拟采用", "是否采用", "如采用", "可能", "待确定", "考虑采用"}) {
			continue
		}
		actual := ""
		left, right, explicit := labeledCitation(part)
		if explicit && strings.HasPrefix(comparable(left), label) {
			actual = technologyChoice(right)
		}
		if actual == "" && containsOne(plain, []string{"未采用" + label, "不采用" + label,
			"未使用" + label, "不使用" + label, "未涉及" + label, "不涉及" + label}) {
			actual = "no"
		} else if actual == "" && containsOne(plain, []string{"采用" + label, "采用了" + label, "使用" + label, "使用了" + label}) {
			actual = "yes"
		} else if actual == "" && technology == "cloud" && containsOne(plain,
			[]string{"部署在公有云", "部署于公有云", "部署在政务云", "部署于政务云", "部署在私有云", "部署于私有云"}) {
			actual = "yes"
		}
		if choice != "" && actual != "" && choice != actual {
			return ""
		}
		if actual != "" {
			choice = actual
		}
	}
	return choice
}
