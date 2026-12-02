package filingaudit

import (
	"slices"
	"strings"
)

const filingCoverDatesField = "filing_cover_dates"

var filingFactFields = map[string]struct{ rule, success string }{
	"district_code":               {"system_and_unit", "备案表行政区划代码位数符合要求。"},
	"filing_affiliation":          {"system_and_unit", "备案表隶属关系恰好勾选一项。"},
	"filing_form_dates":           {"classification_date", "备案表定级时间与填表日期为同一天。"},
	filingDataCaptionField:        {"carried_data", "已按各张表六的原件顺序核对标题编号。"},
	"responsibility_contact_name": {"responsible_person", "表一 08 联系人与报告 R05 直接负责的主管人员姓名一致。"},
}

// verifyFilingFact 用途 以表单规则和原件实填值校正单字段结论。
// 参数 rule、finding、index 为正式规则、单条发现及本轮证据。
// 返回值 按原件确认的结论及是否识别当前字段。
func verifyFilingFact(rule string, finding reviewFinding, index map[string]preparedSource) (reviewFinding, bool) {
	field := reviewFilingField(rule, finding.Text)
	if field == filingCoverDatesField {
		finding.Kind, finding.Field, finding.Source = "checked", field, "local_rules"
		finding.Text = "备案表封面的备案日期和受理日期都可以留空。"
		finding.Evidence = nil
		return finding, true
	}
	if field == filingDataCaptionField {
		finding.Field = field
	}
	if rule == "system_and_unit" && (field == reportConclusionNameField || finding.Field == reportConclusionNameField) {
		return verifyReportConclusionName(finding, index)
	}
	spec := filingFactFields[finding.Field]
	if spec.rule != rule {
		return finding, false
	}
	docs := citedFilingDocuments(index, finding.Evidence)
	var verified evaluation
	if finding.Field == "responsibility_contact_name" {
		evaluateResponsibilityContact(&verified, docs)
	} else {
		evaluateFormFact(&verified, finding.Field, docs)
	}
	if !supportsFilingFact(finding.Field, verified.Evidence, finding.Evidence) {
		if finding.Kind == "defect" || finding.Kind == "cross_defect" || finding.Kind == "checked" {
			finding.Kind, finding.Text = "pending", "请核对本项实际字段与原件依据。"
			finding.Source = "local_rules"
			return finding, true
		}
		return finding, false
	}
	finding.Source, finding.Evidence = "local_rules", verified.Evidence
	switch {
	case len(verified.Failed) != 0:
		finding.Kind, finding.Text = "defect", strings.Join(verified.Failed, "。")+"。"
		if finding.Field == "responsibility_contact_name" {
			finding.Kind = "cross_defect"
		}
	case len(verified.Manual) != 0:
		finding.Kind, finding.Text = "pending", strings.Join(verified.Manual, "。")+"。"
	default:
		finding.Kind, finding.Text = "checked", spec.success
	}
	return finding, true
}

// evaluateFormFact 用途 使用同一份备案表的本地规则核对表内字段。
// 参数 verified 为本地核对结果，field 为稳定字段，docs 为已经引用的原件。
// 返回值 无，事实、失败和待核事项写入 verified。
func evaluateFormFact(verified *evaluation, field string, docs []Document) {
	fields := collect(docs)[form]
	switch field {
	case "district_code":
		districtCodeCheck(verified, fields["district_code"])
	case "filing_affiliation":
		affiliationCheck(verified, fields["relation"])
	case "filing_form_dates":
		evaluateFilingFormDates(verified, docs)
	case filingDataCaptionField:
		if len(docs) == 1 && docs[0].Kind == form {
			verified.addEvidence(checkFilingDataCaptions(docs[0], verified)...)
		}
	}
}

// citedFilingDocuments 用途 将已通过引文验证的出处关联到当前核验的原件。
// 参数 index 为本轮来源，refs 为通过逐字证据核验的实际引文。
// 返回值 原件按引用顺序去重，不跨附件或归档成员挪用。
func citedFilingDocuments(index map[string]preparedSource, refs []Evidence) []Document {
	var docs []Document
	for _, ref := range refs {
		for _, source := range index {
			if !sameFilingEvidenceDocument(ref, source.Ref) || ref.Location != source.Ref.Location ||
				len(source.OriginalText) == 0 || !strings.Contains(source.Prompt.Text, ref.Quote) {
				continue
			}
			doc := Document{Kind: source.Prompt.Category, AttachmentID: ref.AttachmentID,
				FileName: ref.FileName, ScopeID: ref.ScopeID, Lines: source.OriginalText}
			if !slices.ContainsFunc(docs, func(prior Document) bool {
				return prior.materialKey() == doc.materialKey()
			}) {
				docs = append(docs, doc)
			}
			break
		}
	}
	return docs
}

// sameFilingEvidenceDocument 用途 比较两个出处所属的具体原件。
// 参数 first、second 为审核证据的出处。
// 返回值 附件、归档成员及合订材料范围一致时为真。
func sameFilingEvidenceDocument(first, second Evidence) bool {
	return first.materialKey() == second.materialKey()
}

// supportsFilingFact 用途 确认证据覆盖被核对字段及必要的对应材料。
// 参数 field 为稳定字段，actual 和 cited 为核对得到的原文及实际模型引文。
// 返回值 有可定位的同栏引文，或姓名比对具备双方实际姓名时为真。
func supportsFilingFact(field string, actual, cited []Evidence) bool {
	var covered []Evidence
	for _, ref := range actual {
		if slices.ContainsFunc(cited, func(candidate Evidence) bool {
			return sameFilingEvidenceDocument(ref, candidate) && candidate.Quote != "" &&
				(strings.Contains(ref.Quote, candidate.Quote) || strings.Contains(candidate.Quote, ref.Quote))
		}) && !slices.ContainsFunc(covered, func(prior Evidence) bool {
			return sameFilingEvidenceDocument(prior, ref)
		}) {
			covered = append(covered, ref)
		}
	}
	if field == "responsibility_contact_name" {
		return len(covered) == 2
	}
	return len(covered) == 1
}

// reviewFilingField 用途 识别旧式单条结论中明确点名的独立备案字段。
// 参数 rule、line 为审核项及该条结论。
// 返回值 对应字段标识，其他检查的结论原样保留。
func reviewFilingField(rule, line string) string {
	if field := filingDetailReviewGroup(filingDetailReviewFields(rule, line)); field != "" {
		return field
	}
	switch rule {
	case "system_and_unit":
		text := comparable(line)
		if containsOne(text, labels["district_code"]) ||
			strings.Contains(text, "表一05") && containsOne(text, []string{"四位", "六位", "位数"}) ||
			strings.Contains(text, "前导零") && containsOne(text, []string{"四位数字", "六位数字"}) {
			return "district_code"
		}
		if strings.Contains(line, "隶属关系") {
			return "filing_affiliation"
		}
		if claimsReportConclusionName(line) {
			return reportConclusionNameField
		}
	case "classification_date":
		text := comparable(line)
		if containsOne(text, []string{"备案日期", "受理日期", "备案时间", "受理时间"}) &&
			!containsOne(text, []string{"填表日期", "定级时间", "定级日期", "投运", "投入运行"}) {
			return filingCoverDatesField
		}
		if strings.Contains(line, "定级时间") && strings.Contains(line, "填表日期") {
			return "filing_form_dates"
		}
	case "responsible_person":
		if strings.Contains(line, "姓名") && strings.Contains(line, "联系") &&
			(strings.Contains(line, "R05") || strings.Contains(line, "主管人员")) {
			return "responsibility_contact_name"
		}
	case "business_description":
		if strings.Contains(line, "服务对象") {
			if containsOne(line, []string{"报告", "R03", "R10"}) &&
				containsOne(line, []string{"不一致", "排除", "冲突"}) {
				return serviceAudienceComparisonField
			}
			if containsOne(line, []string{"勾选", "两者均包括"}) {
				return filingServiceAudienceField
			}
		}
	case "filing_certificate":
		if field := cloudImageClaim(line); field != "" {
			return field
		}
		if tech := legacyCertificateAbsenceTechnology(line); tech != "" {
			return tech + "_certificate_presence"
		}
	case filingObjectField:
		return filingObjectReviewField(line)
	case "carried_data":
		if strings.Contains(line, "表六") && containsOne(line, []string{
			"标题", "编号", "分母", "分子", "张数", "实际读到", "缺第二张", "缺少第二张",
		}) {
			return filingDataCaptionField
		}
	}
	return ""
}
