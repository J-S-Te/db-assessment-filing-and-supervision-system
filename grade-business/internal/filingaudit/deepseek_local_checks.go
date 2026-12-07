package filingaudit

import (
	"slices"
	"strconv"
	"strings"
)

const localAuditScopeVersion = "local-filing-field-scope-v4"
const localCrossAuditScopeVersion = "local-cross-material-scope-v4"

const serverComparisonPrompt = "\n若有 serverComparisons，所列规则的跨材料比较由服务端完成。" +
	"comparisons 只返回 rules 中其余规则，全部由服务端完成时返回空数组。" +
	"items 仍须独立审核并返回 rules 中每一项，保留报告职责等尚需核验的事项。"

const localAuditScopePrompt = "\nlocalChecks 是服务端已核验的字段及本轮原件来源编号。" +
	"对应规则只审核剩余事项。跳过 sourceIds 所指位置的具体 field，" +
	"filingFieldOnly 为真时，仅跳过该备案表原格的填写、选项和格式等确定性校验，继续做跨材料比对和语义检查。" +
	"crossMaterial 为真时，跳过这两侧原件之间的具体字段比较。" +
	"同规则其他字段、其他原件位置、单件职责和未标记的比较仍按要求审核。" +
	"不要重复输出这些字段的发现；已有结论由服务端汇总。"

type localAuditPromptCheck struct {
	RuleID          string   `json:"ruleId"`
	Field           string   `json:"field"`
	Status          string   `json:"status"`
	SourceIDs       []string `json:"sourceIds"`
	CrossMaterial   bool     `json:"crossMaterial,omitempty"`
	FilingFieldOnly bool     `json:"filingFieldOnly,omitempty"`
}

// localFilingAuditPlan 用途 选择已由原件证明且可在模型请求前结清的确定性字段。
// 参数 docs、unit 为本轮材料和绑定名录。
// 返回值 仅含可由原件独立判定的核验结果，保留原件位置及独立待核字段。
func localFilingAuditPlan(docs []Document, unit Unit) []AuditSubcheck {
	return settledLocalAuditPlan(PlanAuditSubchecks(docs, unit))
}

// settledLocalAuditPlan 用途 根据同一核验计划筛选已收口的字段动作。
// 参数 plan 为调用模型前登记的全批核验计划。
// 返回值 可独立结清并用于保留原结论的动作。
func settledLocalAuditPlan(plan []AuditSubcheck) []AuditSubcheck {
	var local []AuditSubcheck
	for _, item := range plan {
		if !settledFilingAuditField(item) {
			continue
		}
		hasOpenPart := slices.ContainsFunc(plan, func(other AuditSubcheck) bool {
			return other.Status == "insufficient_evidence" && other.ScopeKey == item.ScopeKey &&
				strings.HasPrefix(other.Key, item.Key+"_")
		})
		if !hasOpenPart {
			local = append(local, item)
		}
	}
	return local
}

// settledFilingAuditField 用途 确认首批字段具有独立的本地结论和原件引文。
// 参数 check 为待评估的本地核验回执。
// 返回值 具备正确出处、可从本轮模型任务移出的字段返回真。
func settledFilingAuditField(check AuditSubcheck) bool {
	if check.partial || len(check.Evidence) == 0 {
		return false
	}
	if check.Status == "not_applicable" {
		return strings.HasPrefix(check.Key, filingTableCountPrefix)
	}
	if check.Status != "checked" && check.Status != "issue_found" {
		return false
	}
	if isLocalFilingFieldOnly(check.Key) {
		return true
	}
	switch check.Key {
	case "filing_form_dates", "district_code", "filing_affiliation", filingObjectField,
		filingCurrentCount, filingTotalCount, filingCountRelation, filingDataCaptionField:
		return true
	case personnelContactField, reportConclusionNameField, finalProtectionComparisonField, filingCurrentReportLevelField,
		crossDateFieldPrefix + "classification_date", crossDateFieldPrefix + "commission_date":
		return localCrossMaterialCheck(check)
	}
	return false
}

// isLocalFilingFieldOnly 用途 区分表内已核事实和仍需模型判断的同字段业务关系。
// 参数 field 为本地审核回执的字段标识。
// 返回值 仅完成表内核对、必须保留语义及跨材料任务时为真。
func isLocalFilingFieldOnly(field string) bool {
	if strings.HasPrefix(field, filingFormBranchPrefix) ||
		strings.HasPrefix(field, filingTableCountPrefix) {
		return true
	}
	switch field {
	case filingUnitNameSpec.key, filingUnitCreditSpec.key, filingServiceScopeField, filingServiceAudienceField, filingInterconnectionField,
		unitTypeSelection.key, unitIndustrySelection.key, filingIndustryOtherRemarkField, filingInternalFlowField, filingExternalInteractionField, filingDataDepartmentField, filingDataOfficerField:
		return true
	}
	return false
}

// localAuditPromptChecks 用途 将已核验字段限定到本轮规则和同一原件的准确出处。
// 参数 sources、rules 为本次实际发送的脱敏原件和规则范围。
// 返回值 供模型跳过的字段清单，仅包含本轮来源编号和本地状态。
func (d *DeepSeek) localAuditPromptChecks(sources []preparedSource, rules []Rule) []localAuditPromptCheck {
	var result []localAuditPromptCheck
	for _, item := range d.localAuditPlan {
		if !slices.ContainsFunc(rules, func(rule Rule) bool { return rule.ID == item.RuleID }) {
			continue
		}
		ids := localAuditSourceIDs(item.Evidence, sources)
		if len(ids) != 0 {
			result = append(result, localAuditPromptCheck{
				RuleID: item.RuleID, Field: item.Key, Status: item.Status, SourceIDs: ids,
				CrossMaterial: localCrossMaterialCheck(item), FilingFieldOnly: isLocalFilingFieldOnly(item.Key),
			})
		}
	}
	return result
}

// localCrossMaterialCheck 用途 验证本地结果包含可区分的双边原件依据。
// 参数 check 为已按规则取得的核验回执。
// 返回值 有双方独立原件依据时为真。表一 14 的级别标签与分项计数分别引用，主管人员姓名可引用多个候选栏目。
func localCrossMaterialCheck(check AuditSubcheck) bool {
	if check.Key == filingCurrentReportLevelField {
		return isProvenR14Receipt(check)
	}
	if check.Key == personnelContactField {
		return personnelPairEvidence(check.Evidence)
	}
	return len(check.Evidence) == 2 && separateMaterialSources(check.Evidence[0], check.Evidence[1])
}

// appendLocalAuditSummarySources 用途 为终审补齐能够精确标识已核验字段的原件出处。
// 参数 files 为本轮可用于终审的材料，sources 为已有脱敏原文。
// 返回值 原有来源与本地字段所需的新增引文，已有编号保持不变。
func (d *DeepSeek) appendLocalAuditSummarySources(files []reviewedDocument,
	sources []preparedSource,
) []preparedSource {
	if len(d.localAuditPlan) == 0 {
		return sources
	}
	owners := make(map[materialKey]Document, len(files))
	for _, file := range files {
		owners[file.doc.materialKey()] = file.doc
	}
	for _, item := range d.localAuditPlan {
		for _, ref := range item.Evidence {
			doc, exists := owners[ref.materialKey()]
			if !exists || len(localAuditSourceIDs([]Evidence{ref}, sources)) != 0 {
				continue
			}
			entry := filingReferenceSource(doc, filingSourceReference{item.RuleID, ref})
			entry.Prompt.ID = "S" + strconv.Itoa(len(sources)+1)
			sources = append(sources, entry)
		}
	}
	return sources
}

// localAuditSourceIDs 用途 在当前来源中为本地核验找到所有可复核的实际值及位置。
// 参数 refs 为本地核验的引用，sources 为本轮可见原件。
// 返回值 全部原文均可定位时返回来源编号，否则留空以维持模型审核范围。
func localAuditSourceIDs(refs []Evidence, sources []preparedSource) []string {
	var ids []string
	for _, ref := range refs {
		quote := evidenceQuote(maskPersonalData(ref.Quote))
		index := slices.IndexFunc(sources, func(source preparedSource) bool {
			return source.Prompt.ID != "" && source.Prompt.Kind == "" &&
				source.Ref.materialKey() == ref.materialKey() &&
				source.Ref.Location == ref.Location &&
				strings.Contains(evidenceQuote(source.Prompt.Text), quote)
		})
		if ref.Kind != "" || ref.AttachmentID == "" || ref.Location == "" || quote == "" || index < 0 {
			return nil
		}
		id := sources[index].Prompt.ID
		if !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	return ids
}

// scopeFollowupLocalChecks 用途 为跨材料请求附上确已收口的比较，报告单件仍按原规则审核。
// 参数 input、reportDoc、forms、sources 为续审范围、报告、备案表候选和本轮原文。
// 返回值 含双方原文的服务端核验及可定位的对象待核回执。
func (d *DeepSeek) scopeFollowupLocalChecks(input *reviewFollowup, reportDoc Document,
	forms []reviewedDocument, sources []preparedSource,
) []Result {
	input.LocalChecks = d.localAuditPromptChecks(sources, input.Rules)
	if input.Stage != "cross_check" {
		return nil
	}
	var results []Result
	for _, rule := range input.Rules {
		result, ok := d.localFollowupComparison(rule.ID, reportDoc, sources)
		if rule.ID == UnitInformationRuleID {
			result, ok = plannedUnitFollowupComparison(forms, reportDoc, sources)
		}
		if ok {
			input.ServerComparisons = append(input.ServerComparisons, result.RuleID)
			results = append(results, result)
		}
	}
	return results
}

// localFollowupComparison 用途 复用一个可由独立原件结清的规则比较，其他子项继续审核。
// 参数 rule、reportDoc、sources 为待核规则、原件报告及本轮出处。
// 返回值 确认仅有一项适用的双边比较时，返回服务端判定。
func (d *DeepSeek) localFollowupComparison(rule string, reportDoc Document,
	sources []preparedSource,
) (Result, bool) {
	var result Result
	for _, check := range d.localAuditPlan {
		if check.RuleID != rule || !completesRuleComparison(check.Key) || !localCrossMaterialCheck(check) ||
			!slices.ContainsFunc(check.Evidence, func(ref Evidence) bool {
				return ref.materialKey() == reportDoc.materialKey()
			}) || len(localAuditSourceIDs(check.Evidence, sources)) != len(check.Evidence) {
			continue
		}
		if result.RuleID != "" {
			return Result{}, false
		}
		result = Result{RuleID: check.RuleID, Status: "pass", Message: check.Message, Evidence: check.Evidence}
		if check.Status == "issue_found" {
			result.Status, result.CrossMaterial = "fail", true
			result.findings = []reviewFinding{check.finding}
		}
	}
	return result, result.RuleID != ""
}

// completesRuleComparison 用途 识别完整覆盖规则全部跨材料职责的字段。
// 参数 field 为已由本地原件验证的字段标识。
// 返回值 当字段结论可代替本规则的跨材料比较时为真。
func completesRuleComparison(field string) bool {
	return field == personnelContactField || field == reportConclusionNameField
}
