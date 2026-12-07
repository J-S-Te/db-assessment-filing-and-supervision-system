package filingaudit

import (
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
)

const windowGradeReceiptPrompt = "\n若有 gradeObligations，另输出 gradeReceipts 数组。" +
	"每个明确列出的矩阵子项恰好返回一个 id、status、message、evidence。" +
	"status 使用 checked、issue_found 或 insufficient_evidence。前两种必须分别核对并引用 reportSources 中" +
	"标记的行标题、列标题和交叉格原文，证据不全时明确缺哪个位置。保留原 items 数组及其他独立问题。"

type windowGradeObligation struct {
	gradeObligationPlan
	anchors []Evidence
}

// planWindowGradeObligations 用途 为同窗可同时读取的唯一矩阵行、列和实标交叉格登记独立子项。
// 参数 file、sources、truncated 为完整原件、实际窗口来源和裁剪状态。
// 返回值 证据角色及归属确定的子项，无法闭合的矩阵沿用现有审核路径。
func planWindowGradeObligations(file Document, sources []preparedSource, truncated bool) []windowGradeObligation {
	if truncated || file.Kind != report || file.UnreadableReason != "" ||
		!strings.EqualFold(filepath.Ext(file.FileName), ".docx") || readReportProtection(file).multipleObjects {
		return nil
	}
	var obligations []windowGradeObligation
	for part, fields := range gradeNarrativeObligations {
		matrix := readMatrixSelection(file, part+1)
		if matrix.ambiguous || len(matrix.rows) != 1 || len(matrix.columns) != 1 || len(matrix.grades) != 1 {
			continue
		}
		refs := reportMatrixRoleValues(file, matrix)
		item := completeGradePlan(gradeObligationPlan{
			spec: gradeObligation{ID: fields[2].id, Label: fields[2].label}, report: gradeSourceIDs(sources, refs),
		}, sources)
		var anchors []Evidence
		for _, ref := range refs {
			if slices.ContainsFunc(sources, comparisonSourceContains(ref.source)) {
				anchors = append(anchors, ref.source)
			}
		}
		if len(anchors) == 3 && anchors[0].Location != anchors[1].Location &&
			anchors[0].Location != anchors[2].Location && anchors[1].Location != anchors[2].Location {
			obligations = append(obligations, windowGradeObligation{item, anchors})
		}
	}
	return obligations
}

// windowGradeSpecs 用途 按本轮实际父规则范围选择明确登记的独立矩阵子项。
// 参数 grades、rules 为同窗已登记的矩阵子项及本轮实际规则组。
// 返回值 本轮必须分别回执的子项列表。
func windowGradeSpecs(grades []windowGradeObligation, rules []Rule) []gradeObligation {
	if !slices.ContainsFunc(rules, func(rule Rule) bool { return rule.ID == "protection_level" }) {
		return nil
	}
	var specs []gradeObligation
	for _, grade := range grades {
		specs = append(specs, grade.spec)
	}
	return specs
}

// addWindowGradeObligations 用途 在既有窗口输入上声明明确可取证的子项，不更换正文、表头或规则组。
// 参数 wire、grades、rules 为原有模型载荷、同窗矩阵子项和本轮父规则。
// 返回值 原请求或增加子项契约后的请求及编码错误。
func addWindowGradeObligations(wire []byte, grades []windowGradeObligation, rules []Rule) ([]byte, error) {
	specs := windowGradeSpecs(grades, rules)
	if len(specs) == 0 {
		return wire, nil
	}
	var request completionInput
	if err := json.Unmarshal(wire, &request); err != nil {
		return nil, err
	}
	if len(request.Messages) != 2 {
		return nil, modelInvalid
	}
	prompt, ok := request.Messages[0].Content.(string)
	data, err := json.Marshal(request.Messages[1].Content)
	if err != nil {
		return nil, err
	}
	var parts []aiContent
	if !ok || json.Unmarshal(data, &parts) != nil || len(parts) != 1 {
		return nil, modelInvalid
	}
	var payload map[string]json.RawMessage
	if err := json.Unmarshal([]byte(parts[0].Text), &payload); err != nil {
		return nil, err
	}
	payload["gradeObligations"], err = json.Marshal(specs)
	if err != nil {
		return nil, err
	}
	data, err = json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	parts[0].Text = string(data)
	request.Messages[0].Content, request.Messages[1].Content = prompt+windowGradeReceiptPrompt, parts
	return json.Marshal(request)
}

// observeGradeReceipts 用途 从明确要求的子项分别识别解析成功、在窗取证成功及业务待核。
// 参数 raw、rules、contextComplete 为实际应答、当前组规则及完整原文是否已发出，调用方持有台账锁。
// 返回值 无。逐项证据与已确认缺陷进入审核结果。
func (tracker *windowLedgerTracker) observeGradeReceipts(raw []byte, rules []Rule, contextComplete bool) {
	specs := windowGradeSpecs(tracker.grades, rules)
	if len(specs) == 0 {
		return
	}
	var response struct{ GradeReceipts []gradeObligationReceipt }
	if json.Unmarshal(raw, &response) != nil || len(response.GradeReceipts) > 2*len(specs) {
		return
	}
	unexpected := slices.ContainsFunc(response.GradeReceipts, func(receipt gradeObligationReceipt) bool {
		return !slices.ContainsFunc(specs, func(spec gradeObligation) bool { return spec.ID == receipt.ID })
	})
	index := make(map[string]preparedSource, len(tracker.sources))
	for _, source := range tracker.sources {
		index[source.Prompt.ID] = source
	}
	for _, grade := range tracker.grades {
		receipt, parsed := uniqueWindowGradeReceipt(response.GradeReceipts, grade.spec.ID)
		if !parsed {
			continue
		}
		entryIndex := slices.IndexFunc(tracker.coverage.Obligations, func(entry WindowReviewObligation) bool {
			return entry.SubcheckID == grade.spec.ID
		})
		if entryIndex < 0 {
			continue
		}
		entry := &tracker.coverage.Obligations[entryIndex]
		entry.Parsed = true
		finding, valid := assessGradeObligation(grade.gradeObligationPlan, receipt, index)
		if !contextComplete || unexpected || !valid || !windowGradeEvidenceComplete(grade, receipt, index, finding) {
			continue
		}
		entry.Verified, entry.Outcome = true, receipt.Status
		if finding.Kind == "pending" {
			entry.Outcome = "business_pending"
		}
		tracker.gradeFindings = mergeReviewFindings(tracker.gradeFindings, []reviewFinding{finding})
	}
}

// uniqueWindowGradeReceipt 用途 核对独立矩阵回执存在且结构合法，拒绝同一子项的重复应答。
// 参数 receipts、id 为实际回执列表及当前应审子项标识。
// 返回值 唯一可解析的回执，以及是否可进入证据验证。
func uniqueWindowGradeReceipt(receipts []gradeObligationReceipt, id string) (gradeObligationReceipt, bool) {
	var result gradeObligationReceipt
	for _, receipt := range receipts {
		if receipt.ID != id {
			continue
		}
		if result.ID != "" {
			return gradeObligationReceipt{}, false
		}
		result = receipt
	}
	valid := result.Status == "checked" || result.Status == "issue_found" || result.Status == "insufficient_evidence"
	return result, valid && strings.TrimSpace(result.Message) != ""
}

// windowGradeEvidenceComplete 用途 对确定结论要求来自本窗口的行、列与交叉格三个实标。
// 参数 grade、receipt、index、finding 为本次子项、回执、实际出处和已核引文。
// 返回值 所有引用属于本子项且确定结论共同覆盖三个物理锚点时为真。
func windowGradeEvidenceComplete(grade windowGradeObligation, receipt gradeObligationReceipt,
	index map[string]preparedSource, finding reviewFinding,
) bool {
	for _, citation := range receipt.Evidence {
		source, found := index[citation.SourceID]
		_, role := grade.report[citation.SourceID]
		if !found || !role || !modelCitationInRule("protection_level", citation, source) {
			return false
		}
	}
	if finding.Kind == "pending" {
		return true
	}
	for _, anchor := range grade.anchors {
		if !slices.ContainsFunc(finding.Evidence, func(ref Evidence) bool {
			return ref.materialKey() == anchor.materialKey() && ref.Location == anchor.Location &&
				strings.Contains(anchor.Quote, ref.Quote)
		}) {
			return false
		}
	}
	return true
}

// restoreGradeFinding 用途 重新绑定检查点中的独立矩阵证据，缺失或脱离原窗时保留补查义务。
// 参数 entry、checks 为检查点的子项状态及其证据结果，调用方持有当前台账锁。
// 返回值 无。可核验的历史独立问题会保留到当前结果。
func (tracker *windowLedgerTracker) restoreGradeFinding(entry *WindowReviewObligation, checks []Result) {
	finding, found := tracker.findSavedGradeFinding(entry.SubcheckID, checks)
	if !found {
		entry.Verified, entry.Outcome = false, ""
		return
	}
	tracker.gradeFindings = mergeReviewFindings(tracker.gradeFindings, []reviewFinding{finding})
}

// findSavedGradeFinding 用途 从原有窗口结果定位可在当前窗口复核的独立矩阵证据。
// 参数 id、checks 为子项标识及与同一上下文摘要关联的已有结果。
// 返回值 证据角色有效的历史发现及是否命中。
func (tracker *windowLedgerTracker) findSavedGradeFinding(id string, checks []Result) (reviewFinding, bool) {
	gradeIndex := slices.IndexFunc(tracker.grades, func(grade windowGradeObligation) bool { return grade.spec.ID == id })
	if gradeIndex < 0 {
		return reviewFinding{}, false
	}
	grade := tracker.grades[gradeIndex]
	for _, check := range checks {
		if check.RuleID != "protection_level" {
			continue
		}
		for _, finding := range check.findings {
			if finding.Field == id && finding.Source == "grade_obligation" &&
				windowGradeEvidenceComplete(grade, gradeObligationReceipt{}, nil, finding) {
				return finding, true
			}
		}
	}
	return reviewFinding{}, false
}

// appendGradeFindings 用途 向原父规则附加实际独立核验的矩阵证据与问题。
// 参数 checks 为窗口已收集的主规则结果，tracker 为对应子项回执。
// 返回值 保留父规则和独立证据的规则结果。
func (tracker *windowLedgerTracker) appendGradeFindings(checks []Result) []Result {
	tracker.mu.Lock()
	defer tracker.mu.Unlock()
	if len(tracker.grades) == 0 {
		return checks
	}
	incomplete := slices.ContainsFunc(tracker.coverage.Obligations, func(entry WindowReviewObligation) bool {
		return entry.SubcheckID != "" && !entry.Verified
	})
	for index, check := range checks {
		if check.RuleID == "protection_level" {
			newFindings := slices.DeleteFunc(slices.Clone(tracker.gradeFindings), func(finding reviewFinding) bool {
				return slices.ContainsFunc(check.findings, func(old reviewFinding) bool {
					return old.Field == finding.Field && old.Kind == finding.Kind && old.Text == finding.Text
				})
			})
			if len(newFindings) != 0 || incomplete && check.Status == "pass" {
				updated := applyGradeObligationFindings(check, newFindings)
				if incomplete && updated.Status == "pass" {
					updated.Status, updated.Message = "manual", incompleteReviewMessage+"\n"+updated.Message
				}
				checks = slices.Clone(checks)
				checks[index] = updated
			}
			return checks
		}
	}
	if len(tracker.gradeFindings) == 0 {
		return checks
	}
	pending := Result{RuleID: "protection_level", Status: "manual", Message: incompleteReviewMessage}
	return append(slices.Clone(checks), applyGradeObligationFindings(pending, tracker.gradeFindings))
}
