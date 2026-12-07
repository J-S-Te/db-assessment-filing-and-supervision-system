package filingaudit

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
)

const gradeContractVersion = "grade-obligations-v2"
const gradeContractPrompt = "\n本轮 gradeObligations 的每项都应在 gradeReceipts 中返回 id、status、message、evidence。" +
	"status 使用 checked、issue_found 或 insufficient_evidence，证据不足说明缺少的角色、对象或原文。" +
	"每项使用该项 formSources、reportSources 中实际引用的连续原文。只有两个来源角色都正确时才关闭比较。" +
	"serverChecked 为真表示本项已由服务端结清，无需在 gradeReceipts 中重复。仍输出原有 items 和 comparisons 两个数组。"

type gradeObligation struct {
	ID            string   `json:"id"`
	Label         string   `json:"label"`
	FormSources   []string `json:"formSources,omitempty"`
	ReportSources []string `json:"reportSources,omitempty"`
	ServerChecked bool     `json:"serverChecked,omitempty"`
}

type gradeObligationPlan struct {
	spec       gradeObligation
	auditScope string
	form       map[string]string
	report     map[string]string
	compare    bool
	matrix     bool
	anchors    []Evidence
	confirmed  []Evidence
}

type gradeObligationReceipt struct {
	ID, Status, Message string
	Evidence            []aiCitation
}

var gradeComparisonObligations = [3]struct{ id, label string }{
	{"compare_business_grade", "双方业务信息等级"},
	{"compare_service_grade", "双方系统服务等级"},
	{"compare_final_grade", "双方最终安全保护等级"},
}

var gradeNarrativeObligations = [2][3]struct{ id, label string }{
	{{"business_subject", "业务信息侵害客体"}, {"business_degree", "业务信息侵害程度"}, {"business_matrix", "业务信息等级矩阵"}},
	{{"service_subject", "系统服务侵害客体"}, {"service_degree", "系统服务侵害程度"}, {"service_matrix", "系统服务等级矩阵"}},
}

// planGradeObligations 用途 登记跨材料等级组的三个比较与六个报告内审核义务。
// 参数 file、forms 为当前报告及备案表候选，sources 为实际出站原文，facts 为已确认的最终等级来源。
// 返回值 包含可接受原文角色和可直接结清事项的子项计划。
func planGradeObligations(file reviewedDocument, forms []reviewedDocument, sources []preparedSource,
	facts []verifiedGradeFact,
) []gradeObligationPlan {
	report := file.doc
	p := readReportProtection(report)
	auditScope := fieldSubcheckScope(report, "")
	plan := make([]gradeObligationPlan, 0, 9)
	var paired Document
	var object string
	if len(forms) == 1 && separateMaterialSources(forms[0].doc.evidenceAt("", ""), report.evidenceAt("", "")) {
		object = dateComparisonObject(forms[0].doc, report)
		if object != "" {
			paired = forms[0].doc
		}
	}
	for index, field := range gradeComparisonObligations {
		current := gradeObligationPlan{spec: gradeObligation{ID: field.id, Label: field.label}, compare: true, auditScope: auditScope}
		if object != "" {
			formSide := gradeSourceFromFormPart(paired, index)
			reportSide := gradeComparisonReportSource(report, object, index, p)
			current.form = gradeSourceIDs(sources, []value{{formSide.grade, formSide.value}})
			current.report = gradeSourceIDs(sources, []value{{reportSide.grade, reportSide.value}})
			if len(current.form) != 0 && len(current.report) != 0 && formSide.grade == reportSide.grade &&
				gradeRoleSourcesKnown(sources, formSide, reportSide) &&
				reviewSupportsGrade(forms[0], formSide.value) && reviewSupportsGrade(file, reportSide.value) {
				current.confirmed = []Evidence{formSide.value, reportSide.value}
			}
		}
		if index == 2 && len(facts) == 1 {
			// 最终等级的新来源由更严格的原有证据契约生成。
			for _, source := range sources {
				if source.Prompt.ID == facts[0].FormSource || source.Prompt.ID == facts[0].ReportSource {
					current.confirmed = append(current.confirmed, source.Ref)
				}
			}
		}
		plan = append(plan, completeGradePlan(current, sources))
	}
	for index, fields := range gradeNarrativeObligations {
		narrative := p.parts[index]
		matrix := readMatrixSelection(report, index+1)
		for role, refs := range [][]value{
			reportGradeRoleValues(report, narrative.subjects),
			reportGradeRoleValues(report, narrative.degrees),
			reportMatrixRoleValues(report, matrix),
		} {
			field := fields[role]
			current := gradeObligationPlan{spec: gradeObligation{ID: field.id, Label: field.label},
				report: gradeSourceIDs(sources, refs), matrix: role == 2, auditScope: auditScope}
			if current.matrix && len(matrix.rows) == 1 && len(matrix.columns) == 1 && len(matrix.grades) == 1 {
				for _, ref := range refs {
					current.anchors = append(current.anchors, ref.source)
				}
			}
			plan = append(plan, completeGradePlan(current, sources))
		}
	}
	return plan
}

// gradeComparisonReportSource 用途 只把同一行对应的正式报告分项等级用于跨材料比较。
// 参数 doc、object、part、facts 为报告、已配对对象名、等级下标及全文定级事实。
// 返回值 实填值和列头，多个对象或有不明确角色时为空。
func gradeComparisonReportSource(doc Document, object string, part int, facts reportProtection) finalGradeSource {
	if part == 2 {
		return gradeSourceFromReport(doc, object)
	}
	if facts.multipleObjects || reportGradeFrequency(doc, facts, part).conflict {
		return finalGradeSource{}
	}
	lines := filingCurrentReportConclusionLines(doc)
	key := filingProtectionFields[part]
	var result finalGradeSource
	for _, candidate := range reportConclusionGrades(doc, lines) {
		if candidate.key != key || !reportGradeRowMatchesObject(doc, lines, candidate.line, object) {
			continue
		}
		context := reportConclusionRoleLabel(doc, lines, candidate.line, key)
		if result.grade != "" || !gradeExplicitInOriginal(doc, candidate.source) || !gradeExplicitInOriginal(doc, context) {
			return finalGradeSource{}
		}
		result = finalGradeSource{candidate.text, candidate.source, context}
	}
	return result
}

// gradeRoleSourcesKnown 用途 要求相同的已核事实可在本次实际输入中定位值和字段角色。
// 参数 sources 为原文来源，sides 为拟由服务端结清的双方字段。
// 返回值 每侧均包含实际列头和实填值时为真。
func gradeRoleSourcesKnown(sources []preparedSource, sides ...finalGradeSource) bool {
	for _, side := range sides {
		if !slices.ContainsFunc(sources, comparisonSourceContains(side.value)) ||
			!slices.ContainsFunc(sources, comparisonSourceContains(side.context)) {
			return false
		}
	}
	return true
}

// reportGradeRoleValues 用途 按报告解析器确立的角色读取结构化段落引用。
// 参数 doc、items 为报告和经过角色识别的原文坐标。
// 返回值 对应证据。
func reportGradeRoleValues(doc Document, items []levelCriterion) []value {
	refs := make([]value, 0, len(items))
	for _, item := range items {
		refs = append(refs, value{source: reportGradeValue(doc, item).source})
	}
	return refs
}

// reportMatrixRoleValues 用途 绑定同一矩阵中实际选择的行、列和交叉格。
// 参数 doc、matrix 为原报告和读取到的真实底纹结果。
// 返回值 具有唯一矩阵归属的实际标记，歧义或没有标记时为空。
func reportMatrixRoleValues(doc Document, matrix matrixSelection) []value {
	if matrix.ambiguous {
		return nil
	}
	var refs []value
	for _, index := range slices.Concat(matrix.rows, matrix.columns, matrix.grades) {
		refs = append(refs, value{source: reportGradeValue(doc, levelCriterion{line: index}).source})
	}
	return refs
}

// gradeSourceIDs 用途 将可信实际字段定位到本次出站引用编号，并保留等级原值。
// 参数 sources、refs 为实际输入的原件引用表和可按角色验证的实际位置。
// 返回值 引用编号、归一值和可验证原文。
func gradeSourceIDs(sources []preparedSource, refs []value) map[string]string {
	result := make(map[string]string)
	for _, ref := range refs {
		if !locatedFilingCountEvidence(ref.source) {
			continue
		}
		for _, source := range sources {
			if comparisonSourceContains(ref.source)(source) && source.Prompt.ID != "" {
				result[source.Prompt.ID] = ref.text
			}
		}
	}
	return result
}

// completeGradePlan 用途 按实际出站顺序生成模型可见的证据槽位。
// 参数 item 为当前义务及角色证据，sources 为本轮来源表。
// 返回值 可发送的义务和本地确定结论。
func completeGradePlan(item gradeObligationPlan, sources []preparedSource) gradeObligationPlan {
	for _, source := range sources {
		if _, ok := item.form[source.Prompt.ID]; ok {
			item.spec.FormSources = append(item.spec.FormSources, source.Prompt.ID)
		}
		if _, ok := item.report[source.Prompt.ID]; ok {
			item.spec.ReportSources = append(item.spec.ReportSources, source.Prompt.ID)
		}
	}
	item.confirmed = slices.Compact(item.confirmed)
	item.spec.ServerChecked = len(item.confirmed) >= 2
	return item
}

// verifiedGradeObligations 用途 独立验证全部规定回执，保留已核部分及真实未完成项。
// 参数 raw、sources、plan 为回包、出站原文和本组逐项契约。
// 返回值 逐项核验发现，遗漏、重复或错用角色时同时返回技术缺项。
func verifiedGradeObligations(raw []byte, sources []preparedSource, plan []gradeObligationPlan) ([]reviewFinding, error) {
	var reply struct {
		GradeReceipts []gradeObligationReceipt `json:"gradeReceipts"`
	}
	if json.Unmarshal(raw, &reply) != nil {
		return nil, modelIncomplete
	}
	byID := make(map[string]gradeObligationReceipt, len(reply.GradeReceipts))
	duplicate := make(map[string]bool)
	for _, receipt := range reply.GradeReceipts {
		if _, seen := byID[receipt.ID]; seen {
			duplicate[receipt.ID] = true
			continue
		}
		byID[receipt.ID] = receipt
	}
	index := indexPreparedSources(sources)
	var findings []reviewFinding
	var invalid bool
	for _, item := range plan {
		if item.spec.ServerChecked {
			findings = append(findings, reviewFinding{Kind: "checked", Field: item.spec.ID, AuditScope: item.auditScope,
				Text: item.spec.Label + "同口径一致", Source: "local_rules", Evidence: item.confirmed})
			continue
		}
		receipt, present := byID[item.spec.ID]
		delete(byID, item.spec.ID)
		finding, valid := assessGradeObligation(item, receipt, index)
		if !present || !valid || duplicate[item.spec.ID] {
			invalid = true
			continue
		}
		findings = append(findings, finding)
	}
	if invalid || len(byID) != 0 {
		return findings, modelIncomplete
	}
	return findings, nil
}

// gradeObligationWire 用途 提取本轮可发送的逐项等级契约及已结清标记。
// 参数 plan 为已按当前原文约束的内部计划。
// 返回值 可直接编码的子项请求描述。
func gradeObligationWire(plan []gradeObligationPlan) []gradeObligation {
	items := make([]gradeObligation, 0, len(plan))
	for _, item := range plan {
		items = append(items, item.spec)
	}
	return items
}

// gradeObligationResults 用途 只在逐项契约完整时交付已验证的父规则，同时留存已证实的局部缺陷。
// 参数 ctx、raw、sources、plan、results 为续审上下文、模型响应、出站原文、实际契约和父规则。
// 返回值 可结案的规则回执，或带有真实技术缺项的错误。
func gradeObligationResults(ctx context.Context, raw []byte, sources []preparedSource,
	plan []gradeObligationPlan, results []Result,
) ([]Result, error) {
	if len(plan) == 0 {
		return results, nil
	}
	findings, err := verifiedGradeObligations(raw, sources, plan)
	for i := range results {
		if results[i].RuleID == "protection_level" && results[i].Message != invalidEvidenceMessage {
			results[i] = applyGradeObligationFindings(results[i], findings)
			if err != nil {
				retainFollowupFinding(ctx, results[i])
			}
		}
	}
	if err != nil {
		return nil, err
	}
	return results, nil
}

// assessGradeObligation 用途 区分业务待核、证据充分的独立缺陷和已完成义务。
// 参数 plan、raw、index 为义务、模型回执和实际出站来源。
// 返回值 经角色、原文和等级关系校验后的逐项发现。
func assessGradeObligation(plan gradeObligationPlan, raw gradeObligationReceipt,
	index map[string]preparedSource,
) (reviewFinding, bool) {
	finding := reviewFinding{Field: plan.spec.ID, AuditScope: plan.auditScope, Text: evidenceQuote(raw.Message), Source: "grade_obligation"}
	if finding.Text == "" {
		return finding, false
	}
	refs, values, valid := gradeReceiptEvidence(plan, raw.Evidence, index)
	finding.Evidence = refs
	if !valid {
		return finding, false
	}
	if raw.Status == "insufficient_evidence" {
		finding.Kind = "pending"
		return finding, true
	}
	if raw.Status != "checked" && raw.Status != "issue_found" {
		return finding, false
	}
	proven := len(refs) != 0
	if plan.matrix {
		proven = len(plan.anchors) == 3 && gradeAnchorsCovered(plan.anchors, refs)
	}
	if plan.compare {
		proven = values[0] != "" && values[1] != "" &&
			((raw.Status == "checked") == (values[0] == values[1]))
	}
	finding.Kind = "checked"
	if raw.Status == "issue_found" {
		finding.Kind = "defect"
		if plan.compare {
			finding.Kind = "cross_defect"
		}
	}
	return finding, proven
}

// gradeAnchorsCovered 用途 验证当前回执引用了每个矩阵角色对应的实际原格。
// 参数 anchors、refs 为本次必须阅读的矩阵单元格和已经核验的原文引用。
// 返回值 所有角色均有实际出处时为真。
func gradeAnchorsCovered(anchors, refs []Evidence) bool {
	return !slices.ContainsFunc(anchors, func(anchor Evidence) bool {
		return anchor.Location == "" || !slices.ContainsFunc(refs, func(ref Evidence) bool {
			return ref.materialKey() == anchor.materialKey() && ref.Location == anchor.Location &&
				strings.Contains(anchor.Quote, ref.Quote)
		})
	})
}

// gradeReceiptEvidence 用途 核对每条引文的实际记录位置和该义务要求的角色。
// 参数 plan、citations、index 为计划、引用和出站证据索引。
// 返回值 经验证的原文证据、两侧归一等级，以及每条引用是否均属本义务。
func gradeReceiptEvidence(plan gradeObligationPlan, citations []aiCitation,
	index map[string]preparedSource,
) ([]Evidence, [2]string, bool) {
	var refs []Evidence
	var values [2]string
	for _, citation := range citations {
		source, known := index[citation.SourceID]
		if !known || source.Ref.Kind != "" || !modelCitationInRule("protection_level", citation, source) {
			return nil, values, false
		}
		var matched bool
		for side, ids := range []map[string]string{plan.form, plan.report} {
			grade, roleOK := ids[citation.SourceID]
			if !roleOK || (plan.compare && levelValue(citation.Quote) != grade) {
				continue
			}
			ref := source.Ref
			ref.Quote = evidenceQuote(citation.Quote)
			if !slices.Contains(refs, ref) {
				refs = append(refs, ref)
			}
			values[side], matched = grade, true
		}
		if !matched {
			return nil, values, false
		}
	}
	return refs, values, true
}

// applyGradeObligationFindings 用途 将已核的子项并入原结论，独立缺陷和业务待核同时保留。
// 参数 result、findings 为已有规则结果和经逐项校验的发现。
// 返回值 仍使用原规则状态口径的结果。
func applyGradeObligationFindings(result Result, findings []reviewFinding) Result {
	var notes []string
	for _, finding := range findings {
		switch finding.Kind {
		case "pending":
			if result.Status == "pass" {
				result.Status = "manual"
			}
			notes = append(notes, "【待核实】"+finding.Text)
		case "defect", "cross_defect":
			result.Status = "fail"
			result.CrossMaterial = result.CrossMaterial || finding.Kind == "cross_defect"
			notes = append(notes, "【明确缺陷】"+finding.Text)
		}
		for _, ref := range finding.Evidence {
			if !slices.Contains(result.Evidence, ref) {
				result.Evidence = append(result.Evidence, ref)
			}
		}
	}
	result.findings = append(result.findings, findings...)
	if len(notes) != 0 {
		result.Message = strings.Join(deduplicateAuditLines(append(protectionMessageLines(result.Message), notes...)), "\n")
	}
	return result
}
