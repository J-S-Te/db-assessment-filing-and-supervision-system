package filingaudit

import (
	"context"
	"encoding/json"
	"errors"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

const followupDateRuleID = "classification_date"

var fullDateInFollowupText = regexp.MustCompile(`(?:^|[^0-9])(` +
	strings.Trim(knownDate.String(), "^$") + `)(?:$|[^0-9])`)

type followupDateTarget struct {
	field       string
	left, right []Evidence
}

// isFollowupDateRule 用途 识别日期的规则范围。
// 参数 rule 为已选的正式规则。
// 返回值 规则属于定级时间时为真。
func isFollowupDateRule(rule Rule) bool {
	return rule.ID == followupDateRuleID
}

// withoutFollowupDateRule 用途 从模型待审列表移除已有日期结果的规则。
// 参数 rules 为原模型核对范围。
// 返回值 保持其余规则顺序且不修改原列表的规则副本。
func withoutFollowupDateRule(rules []Rule) []Rule {
	return slices.DeleteFunc(slices.Clone(rules), isFollowupDateRule)
}

// plannedFollowupDates 用途 为已完成单件核验的 Word 主件提前核对同口径的跨材料日期。
// 参数 file、forms 为定级报告及本次参与对照的备案表。
// 返回值 已核和待核结论及仍有双边候选的可补查口径；材料或报告结果不明确时均为空。
func plannedFollowupDates(file reviewedDocument, forms []reviewedDocument) (Result, []followupDateTarget) {
	if len(forms) != 1 || file.doc.Kind != report || forms[0].doc.Kind != form ||
		!wordFollowupDateDocument(file.doc) || !wordFollowupDateDocument(forms[0].doc) {
		return Result{}, nil
	}
	formDoc := forms[0].doc
	subject := dateComparisonObject(formDoc, file.doc)
	if subject == "" || hasAmbiguousObjectNumbers([]Document{formDoc, file.doc}) {
		return Result{}, nil
	}
	index := slices.IndexFunc(file.checks, func(check Result) bool {
		return check.RuleID == followupDateRuleID && hasModelRuleDecision(check) &&
			slices.ContainsFunc(check.Evidence, func(ref Evidence) bool {
				return reportDateEvidenceStillAvailable(file.doc, ref)
			})
	})
	if index < 0 {
		return Result{}, nil
	}
	comparison, focus := compareFollowupDateFields(formDoc, file.doc, subject)
	return joinDateFollowupResult(comparison, file.checks[index]), focus
}

// wordFollowupDateDocument 用途 限定日期提前核验使用的原件类型和范围。
// 参数 doc 为已解析的原件。
// 返回值 有可定位的 Word 原件时为真。
func wordFollowupDateDocument(doc Document) bool {
	ext := strings.ToLower(path.Ext(doc.FileName))
	return doc.AttachmentID != "" && (ext == ".doc" || ext == ".docx")
}

// reportDateEvidenceStillAvailable 用途 复查单件日期原文仍属于当前可读取的报告。
// 参数 doc、ref 为报告和前序已经核验的证据。
// 返回值 可在同一材料和位置找到对应的连续原文时为真。
func reportDateEvidenceStillAvailable(doc Document, ref Evidence) bool {
	if ref.Kind != "" || ref.Location == "" || ref.Quote == "" || ref.materialKey() != doc.materialKey() {
		return false
	}
	return slices.ContainsFunc(doc.Lines, func(line Line) bool {
		text := strings.Join(strings.Fields(maskPersonalData(line.Text)), " ")
		return line.Location == ref.Location && strings.Contains(text, ref.Quote)
	})
}

// compareFollowupDateFields 用途 独立收口可比的双边实填日期，对不足的部分保留具名待核。
// 参数 formDoc、reportDoc、subject 分别为唯一配对的主件双方及定级对象。
// 返回值 含逐口径状态的本地结论，以及仅在双方真有原文候选时可补审的来源。
func compareFollowupDateFields(formDoc, reportDoc Document, subject string) (Result, []followupDateTarget) {
	resolved := localDateResolutions(formDoc, reportDoc)
	left, right := crossMaterialDateFields(formDoc), crossMaterialDateFields(reportDoc)
	result := Result{RuleID: followupDateRuleID, Status: "pass"}
	var notes []string
	var focus []followupDateTarget
	for _, field := range comparedDateFields {
		key := crossDateFieldPrefix + field.id
		index := slices.IndexFunc(resolved, func(item crossDateResolution) bool { return item.finding.Field == key })
		if index < 0 {
			formRefs := candidateFollowupDateRefs(formDoc, field.id, left[field.id])
			reportRefs := candidateFollowupDateRefs(reportDoc, field.id, right[field.id])
			if len(formRefs) != 0 && len(reportRefs) != 0 {
				focus = append(focus, followupDateTarget{field.id, formRefs, reportRefs})
			}
			pending := pendingFollowupDate(key, field.label, subject, formRefs, reportRefs)
			if result.Status == "pass" {
				result.Status = "manual"
			}
			result.findings = append(result.findings, pending)
			result.Evidence = append(result.Evidence, pending.Evidence...)
			notes = append(notes, "【待比对】"+pending.Text)
			continue
		}
		known := resolved[index]
		note := "【已核对】" + known.statement
		if known.finding.Kind == "cross_defect" {
			note = known.statement
			result.Status, result.CrossMaterial = "fail", true
		}
		result.findings = append(result.findings, known.finding)
		result.Evidence = append(result.Evidence, known.finding.Evidence...)
		notes = append(notes, note+"。")
	}
	result.Message = strings.Join(notes, "\n")
	return result, focus
}

// pendingFollowupDate 用途 按口径说明未定位到可比原文或候选值仍有待核。
// 参数 key、label、subject 为口径和对象标识，left、right 为实际解析出的双方候选日期。
// 返回值 待人工核对的独立日期事项及已定位的部分原文。
func pendingFollowupDate(key, label, subject string, left, right []Evidence) reviewFinding {
	result := reviewFinding{Kind: "pending", Field: key, Subject: subject}
	switch {
	case len(left) == 0 && len(right) == 0:
		result.Text = "备案表和定级报告均未定位到可核验的" + label + "实填原文。"
	case len(left) == 0:
		result.Text = "备案表侧未定位到可与定级报告比对的" + label + "实填原文。"
	case len(right) == 0:
		result.Text = "定级报告侧未定位到可与备案表比对的" + label + "实填原文。"
	default:
		result.Text = "备案表或定级报告的" + label + "候选值仍需核对是否属于同一口径。"
	}
	result.Evidence = slices.Concat(left, right)
	return result
}

// candidateFollowupDateRefs 用途 找到同一日期口径下可复查的实填原文或叙述候选。
// 参数 doc、field、values 为当前主材料、日期口径和已有的结构化实填值。
// 返回值 有界的真实原文候选，不能独立作为新业务结论。
func candidateFollowupDateRefs(doc Document, field string, values []value) []Evidence {
	_, refs := valuesFor(values, strings.TrimSpace)
	if len(refs) != 0 {
		return refs[:min(2, len(refs))]
	}
	terms := slices.Clone(labels[field])
	if field == "commission_date" {
		terms = append(terms, "正式投运", "实际投运", "正式上线")
	} else {
		terms = append(terms, "实际定级", "正式定级")
	}
	for _, line := range actualProtectionLines(doc.Lines) {
		text := fieldText(line.Text)
		quote := evidenceQuote(text)
		if line.Location == "" || !containsOne(quote, terms) || !slices.ContainsFunc(
			fullDateInFollowupText.FindAllStringSubmatch(quote, -1), func(match []string) bool {
				return dateValue(match[1]) != ""
			}) {
			continue
		}
		refs = append(refs, doc.evidenceAt(line.Location, quote))
		if len(refs) == 2 {
			break
		}
	}
	return refs
}

// joinDateFollowupResult 用途 合并日期的独立事项，并让确定缺陷或待核状态优先。
// 参数 next、previous 为新核验的日期结果和已有的规则结果。
// 返回值 保留真实原文、已核字段及其他待核的日期结论。
func joinDateFollowupResult(next, previous Result) Result {
	if previous.Status == "fail" && next.Status != "fail" || previous.Status == "manual" && next.Status == "pass" {
		return mergeDateResults(previous, next)
	}
	return mergeDateResults(next, previous)
}

// mergePlannedFollowupDates 用途 将本地已核日期与模型或检查点的已有结果按当前范围归并。
// 参数 checks、date、rules 为已有结果、本地日期项、合并结果应遵循的规则顺序。
// 返回值 保留日期和其他已核规则的结果。
func mergePlannedFollowupDates(checks []Result, date Result, rules []Rule) []Result {
	if date.RuleID == "" {
		return checks
	}
	accepted := make(map[string]Result, len(checks)+1)
	putRuleResults(accepted, checks)
	if previous, known := accepted[date.RuleID]; known {
		date = joinDateFollowupResult(date, previous)
	}
	accepted[date.RuleID] = date
	return orderedRules(accepted, rules)
}

// requestFocusedDatesInGroup 用途 让同组其他规则沿用原分组，并只为仍有双边候选的日期发短包。
// 参数 ctx、file、forms、unit、observations、store 为审核任务、当前原件、名录、观察和检查点。
// 参数 group、rules、remaining、date、focus 为原组、原规则、其余规则、已核日期和待查口径。
// 返回值 保持原规则顺序的已核结果及合并后的执行错误。
func (d *DeepSeek) requestFocusedDatesInGroup(ctx context.Context, file reviewedDocument,
	forms []reviewedDocument, unit Unit, observations []preparedSource, store ReviewCheckpoints,
	group ruleGroup, rules, remaining []Rule, date Result, focus []followupDateTarget,
) ([]Result, error) {
	var other []Result
	var otherErr error
	if len(remaining) != 0 {
		other, otherErr = d.requestFollowupGroup(ctx, file, forms, unit, observations,
			ComparingMaterials, store, group, remaining)
		if otherErr != nil && !recoverableGroupError(otherErr) {
			return other, otherErr
		}
	}
	onlyDate := slices.DeleteFunc(slices.Clone(rules), func(rule Rule) bool { return !isFollowupDateRule(rule) })
	checked, err := d.requestFocusedDates(ctx, file.doc, forms[0].doc, store, group, onlyDate, date, focus)
	return mergePlannedFollowupDates(other, checked, rules), errors.Join(otherErr, err)
}

// requestFocusedDates 用途 复用原跨材料校验和额度，对仍需核对的日期口径发送实际证据。
// 参数 ctx、reportDoc、formDoc、store 为审核执行、原件双方及检查点。
// 参数 group、rules、prior、focus 为原分组、唯一日期规则、已经核验结果和仍需核对口径。
// 返回值 拥有可信证据的日期核验结果，或当前模型与租约错误。
func (d *DeepSeek) requestFocusedDates(ctx context.Context, reportDoc, formDoc Document,
	store ReviewCheckpoints, group ruleGroup, rules []Rule, prior Result, focus []followupDateTarget,
) (Result, error) {
	sources, fields := focusedFollowupDateSources(formDoc, reportDoc, focus)
	group.rules = []string{followupDateRuleID}
	scope := reviewFollowup{RuleGroup: group.id, Rules: rules, Stage: "cross_check",
		DateFields: fields, Sources: sourcePrompts(sources)}
	for _, field := range fields {
		scope.PendingChecks = append(scope.PendingChecks, ModelPendingCheck{
			RuleID: followupDateRuleID, CheckKey: followupDateRuleID + "." + crossDateFieldPrefix + field,
			Field: crossDateFieldPrefix + field, Title: "跨材料核对日期", Action: "cross_material",
		})
	}
	ctx = withExpectedCheckKeys(ctx, pendingCheckKeys(scope.PendingChecks))
	input, err := json.Marshal(scope)
	if err != nil {
		return Result{}, err
	}
	wire, err := d.followupWire(ctx, reviewedDocument{doc: reportDoc}, &group, rules, Unit{}, nil, false,
		input, ComparingMaterials)
	if err != nil {
		return Result{}, err
	}
	index := indexPreparedSources(sources)
	result := prior
	err = d.runConversationRequestWithCorrection(ctx, ComparingMaterials, wire, store, func(raw []byte) (bool, error) {
		var validateErr error
		result, validateErr = validateFocusedFollowupDates(raw, index, fields, prior)
		return false, validateErr
	}, correctiveVisualFollowupPrompt)
	if err != nil {
		return Result{}, err
	}
	return result, nil
}

// focusedFollowupDateSources 用途 为每个确有双边原件的待查口径生成独立来源。
// 参数 formDoc、reportDoc、focus 为实际材料及仍需核对的当前范围。
// 返回值 只有候选口径的脱敏材料和紧凑的日期口径标识，不携带已结清原件。
func focusedFollowupDateSources(formDoc, reportDoc Document, focus []followupDateTarget) ([]preparedSource, []string) {
	var sources []preparedSource
	var fields []string
	seen := make(map[Evidence]bool)
	for _, target := range focus {
		fields = append(fields, target.field)
		for _, side := range []struct {
			doc    Document
			refs   []Evidence
			prefix string
		}{{formDoc, target.left, "FC"}, {reportDoc, target.right, "C"}} {
			for _, ref := range side.refs {
				if seen[ref] {
					continue
				}
				seen[ref] = true
				source := filingReferenceSource(side.doc, filingSourceReference{followupDateRuleID, ref})
				source.Prompt.ID = side.prefix + strconv.Itoa(len(sources)+1)
				sources = append(sources, source)
			}
		}
	}
	maskProofSourceNumbers(sources, documentPlatformNumbers(formDoc, reportDoc))
	return sources, fields
}

// validateFocusedFollowupDates 用途 使用原有双边实填日期门禁接受本轮限定口径的结果。
// 参数 raw、index、fields、prior 为回包、本轮原文、可核对口径及先前已核结果。
// 返回值 仅把有效的双边原文核验并入已核结果，缺证留待核，格式错误交由有界纠正。
func validateFocusedFollowupDates(raw []byte, index map[string]preparedSource,
	fields []string, prior Result,
) (Result, error) {
	var reply struct{ Items, Comparisons *[]aiItem }
	if json.Unmarshal(raw, &reply) != nil || reply.Items == nil || reply.Comparisons == nil ||
		len(*reply.Items) != 1 || len(*reply.Comparisons) != 1 ||
		(*reply.Items)[0].RuleID != followupDateRuleID || (*reply.Comparisons)[0].RuleID != followupDateRuleID {
		return prior, modelInvalid
	}
	resolved, err := checkedComparison((*reply.Comparisons)[0], index)
	if err != nil {
		return prior, err
	}
	if len(resolved.findings) == 0 || slices.ContainsFunc(resolved.findings, func(finding reviewFinding) bool {
		return !verifiedCrossDateFinding(finding) ||
			!slices.Contains(fields, strings.TrimPrefix(finding.Field, crossDateFieldPrefix))
	}) {
		return prior, nil
	}
	return joinDateFollowupResult(resolved, prior), nil
}
