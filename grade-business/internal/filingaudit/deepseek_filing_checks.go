package filingaudit

import (
	"slices"
	"strings"
)

const filingCoverDatesField = "filing_cover_dates"

var filingFactFields = map[string]struct{ rule, success string }{
	"district_code":               {UnitInformationRuleID, "备案表行政区划代码位数符合要求。"},
	"filing_affiliation":          {UnitInformationRuleID, "备案表隶属关系恰好勾选一项。"},
	"filing_form_dates":           {"classification_date", "备案表定级时间与填表日期为同一天。"},
	filingDataCaptionField:        {"carried_data", "已按各张表六的原件顺序核对标题编号。"},
	"responsibility_contact_name": {"responsible_person", "定级报告 R05 直接负责的主管人员姓名与备案表表一 06、08、10 中已填的姓名之一一致。"},
}

// identityProseRule 用途 识别明确只涉及系统名称、单位信息或日期的单条审核意见。
// 参数 text 为模型的一条说明或发现。
// 返回值 只涉及一个范围时返回负责规则，混合或通用说明保留原有判定。
func identityProseRule(text string) string {
	plain := comparable(text)
	system := containsOne(plain, []string{"系统名称", "定级对象名称", "网络名称"})
	unit := containsOne(plain, []string{"统一社会信用代码", "信用代码", "单位名录", "单位名称", "单位全称",
		"行政区划代码", "隶属关系", "单位属地", "单位所在地", "单位类型", "行业类别"})
	date := containsOne(plain, []string{"定级时间", "定级日期", "填表日期", "投入运行日期", "投运日期"})
	switch {
	case system && !unit && !date:
		return SystemInformationRuleID
	case unit && !system && !date:
		return UnitInformationRuleID
	case date && !system && !unit:
		return "classification_date"
	default:
		return ""
	}
}

// guardIdentityMessage 用途 移除系统名称、单位信息与日期规则串入的独立意见。
// 参数 result 为已经校验过原文和结构化发现的模型结论。
// 返回值 仅保留本规则意见，剔除唯一缺陷后证据不足时降为待核。
func guardIdentityMessage(result Result) Result {
	if result.RuleID != SystemInformationRuleID && result.RuleID != UnitInformationRuleID && result.RuleID != "classification_date" {
		return result
	}
	message, removed, hasFailure := scopeIdentityText(result.RuleID, result.Message)
	if !removed {
		return result
	}
	result.Message = message
	if slices.ContainsFunc(result.findings, func(finding reviewFinding) bool {
		return finding.Kind == "defect" || finding.Kind == "cross_defect"
	}) {
		hasFailure = true
	}
	if result.Status == "fail" && !hasFailure {
		result.Status, result.CrossMaterial = "manual", false
	}
	if result.Message == "" {
		result.Status, result.Message = "manual", invalidEvidenceMessage
	}
	return result
}

// scopeIdentityText 用途 从可分开的模型说明中删除属于其他审核项的分句。
// 参数 rule 为当前规则，text 为模型审核说明或逐项发现。
// 返回值 清理后的说明、是否移除了内容和本规则是否仍有明确缺陷。
func scopeIdentityText(rule, text string) (string, bool, bool) {
	lines := strings.FieldsFunc(text, func(r rune) bool { return strings.ContainsRune("。；;\n", r) })
	var kept []string
	var removed, hasFailure bool
	for _, line := range lines {
		sentence, removedClause, failed := scopeIdentitySentence(rule, line)
		removed = removed || removedClause
		hasFailure = hasFailure || failed
		if sentence != "" {
			kept = append(kept, sentence+"。")
		}
	}
	if !removed {
		return text, false, hasFailure
	}
	return strings.Join(kept, "\n"), true, hasFailure
}

// scopeIdentitySentence 用途 按逗号区分明确字段及其所属的连续说明。
// 参数 rule 为当前规则，line 为单条原始审核意见。
// 返回值 保留的分句、是否移除其他规则的说明、是否留有本规则的明确缺陷。
func scopeIdentitySentence(rule, line string) (string, bool, bool) {
	line = strings.TrimSpace(line)
	var clauses []string
	var owner string
	var removed, hasFailure bool
	for _, clause := range strings.FieldsFunc(line, func(r rune) bool { return strings.ContainsRune("，,", r) }) {
		clause = strings.TrimSpace(clause)
		if category := identityProseRule(clause); category != "" {
			owner = category
		}
		if owner != "" && owner != rule {
			removed = true
			continue
		}
		if removed && len(clauses) == 0 {
			clause = trimIdentityClauseConnector(clause)
		}
		clauses = append(clauses, clause)
		if owner == rule && !protectionPendingLine(clause) && !skipIssueLine(clause) &&
			containsOne(clause, []string{"不一致", "不符合", "不通过", "不匹配", "缺陷", "未填写", "缺失", "错误", "漏选", "多选", "冲突"}) {
			hasFailure = true
		}
	}
	if !removed {
		return line, false, hasFailure
	}
	return strings.Join(clauses, "，"), true, hasFailure
}

// trimIdentityClauseConnector 用途 移除已删除前句后失去衔接对象的转折词。
// 参数 clause 为仍待展示的第一个分句。
// 返回值 可独立阅读的分句。
func trimIdentityClauseConnector(clause string) string {
	for _, connector := range []string{"但是", "不过", "然而", "而且", "同时", "但", "而", "且", "却"} {
		if trimmed, ok := strings.CutPrefix(clause, connector); ok {
			return strings.TrimSpace(trimmed)
		}
	}
	return clause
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
	if rule == SystemInformationRuleID && (field == reportConclusionNameField || finding.Field == reportConclusionNameField) {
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
	if !supportsFilingFact(finding.Field, verified.Evidence, finding.Evidence) &&
		!(finding.Field == "responsibility_contact_name" &&
			personnelCitedAnotherCandidate(&verified, docs, finding.Evidence)) {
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
		if finding.Field == "responsibility_contact_name" && len(verified.Notes) == 1 {
			finding.Text = verified.Notes[0]
		}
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
			doc := Document{Kind: source.Prompt.Category, AttachmentID: ref.AttachmentID, proof: source.proof,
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

// isMaterialChecklistDefect 用途 识别对表五清单填写提出的明确缺陷。
// 参数 finding 为已处理的模型发现。
// 返回值 字段或案语明确指向表五清单时为真。
func isMaterialChecklistDefect(finding reviewFinding) bool {
	return (finding.Kind == "defect" || finding.Kind == "cross_defect") &&
		(strings.HasPrefix(finding.Field, filingFormBranchPrefix+"materials_") ||
			strings.Contains(comparable(finding.Text), "表五"))
}

// guardMaterialChecklistScope 用途 让模型对表五的缺陷与本地适用性门禁一致。
// 参数 finding、index 为引用原件的缺陷及本轮可核验来源。
// 返回值 明确适用的缺陷，或证据和等级不足时独立待核的结果。
func guardMaterialChecklistScope(finding reviewFinding, index map[string]preparedSource) reviewFinding {
	for _, doc := range citedFilingDocuments(index, finding.Evidence) {
		if doc.Kind != form {
			continue
		}
		tables := filingSubcheckTables(doc, 1, 2, 3, 5)
		for _, table := range tables {
			if table.table.number != 5 ||
				!materialChecklistCited(doc, table, finding.Evidence) {
				continue
			}
			checks := planFilingMaterialsBranch(doc, table, tables)
			if checked, ok := verifyMaterialChecklistRow(finding, checks); ok {
				return checked
			}
		}
	}
	finding.Kind, finding.Source = "pending", "local_rules"
	finding.Text = "请先核对表五所对应对象的适用等级，再核验清单栏实填。"
	return finding
}

// materialChecklistField 用途 从模型案语识别表五的行号和实际核对栏。
// 参数 text 为独立一条模型结论。
// 返回值 与表内回执一致的字段键，不能唯一定位行时返回通用待核键。
func materialChecklistField(text string) string {
	plain := comparable(text)
	_, row, found := strings.Cut(plain, "表五")
	if !found {
		return ""
	}
	for _, spec := range filingBranchMaterialRows {
		if !strings.HasPrefix(row, spec.code) {
			continue
		}
		field := filingFormBranchPrefix + spec.key
		if strings.Contains(plain, "附件") {
			return field + "_attachment"
		}
		return field + "_status"
	}
	return filingFormBranchPrefix + "materials_pending"
}

// verifyMaterialChecklistRow 用途 使用同一物理表已核适用性和实际行状态纠正模型案语。
// 参数 finding、checks 为模型发现和该物理表的独立本地回执。
// 返回值 已证实的本地行结论或可明确不适用的结论，其他事项保留待核。
func verifyMaterialChecklistRow(finding reviewFinding, checks []AuditSubcheck) (reviewFinding, bool) {
	field := finding.Field
	if !strings.HasPrefix(field, filingFormBranchPrefix+"materials_") {
		field = materialChecklistField(finding.Text)
	}
	for _, check := range checks {
		if check.Key == filingFormBranchPrefix+"materials_applicability" && check.Status == "not_applicable" {
			finding.Kind, finding.Source = "checked", "local_rules"
			finding.Text, finding.Evidence = "同一对象定级低于三级，表五不适用。", check.Evidence
			return finding, true
		}
		if check.Key != field {
			continue
		}
		switch check.Status {
		case "issue_found":
			return check.finding, true
		case "checked", "not_applicable":
			finding.Kind, finding.Source = "checked", "local_rules"
			finding.Text, finding.Evidence = check.Message, check.Evidence
			return finding, true
		}
	}
	return finding, false
}

// materialChecklistCited 用途 确认模型引用确实指向当前物理表五。
// 参数 doc、table、refs 为备案表、表五及当前问题的核验引文。
// 返回值 至少一条同材料引文落在该表格实际单元格时为真。
func materialChecklistCited(doc Document, table filingSubcheckRows, refs []Evidence) bool {
	for _, row := range table.rows {
		for _, cell := range row.Cells {
			target := filingCellEvidence(doc, cell)
			if target.Location != "" && slices.ContainsFunc(refs, func(ref Evidence) bool {
				return ref.materialKey() == doc.materialKey() && ref.Location == target.Location
			}) {
				return true
			}
		}
	}
	return false
}

// supportsFilingFact 用途 确认证据覆盖被核对字段及必要的对应材料。
// 参数 field 为稳定字段，actual 和 cited 为核对得到的原文及实际模型引文。
// 返回值 有可定位的同栏引文，或姓名比对具备双方实际姓名时为真。备案表一侧可引用多个候选栏目。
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
		return len(covered) >= 2
	}
	return len(covered) == 1
}

// reviewFilingField 用途 识别旧式单条结论中明确点名的独立备案字段。
// 参数 rule、line 为审核项及该条结论。
// 返回值 对应字段标识，其他检查的结论原样保留。
func reviewFilingField(rule, line string) string {
	if rule == "business_description" && claimsInterconnectionConflict(line) {
		return interconnectionConsistencyField
	}
	if field := filingDetailReviewGroup(filingDetailReviewFields(rule, line)); field != "" {
		return field
	}
	switch rule {
	case UnitInformationRuleID:
		text := comparable(line)
		if containsOne(text, labels["district_code"]) ||
			strings.Contains(text, "表一05") && containsOne(text, []string{"四位", "六位", "位数"}) ||
			strings.Contains(text, "前导零") && containsOne(text, []string{"四位数字", "六位数字"}) {
			return "district_code"
		}
		if strings.Contains(line, "隶属关系") {
			return "filing_affiliation"
		}
	case SystemInformationRuleID:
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
		if strings.Contains(line, "姓名") &&
			(strings.Contains(line, "联系") || strings.Contains(line, "单位负责人")) &&
			(strings.Contains(line, "R05") || strings.Contains(line, "主管人员")) {
			return "responsibility_contact_name"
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
