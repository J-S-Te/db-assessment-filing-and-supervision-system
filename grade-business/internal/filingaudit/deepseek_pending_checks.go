package filingaudit

import (
	"slices"
	"strings"
)

const pendingAuditPrompt = "\npendingChecks 是本次唯一的待核动作清单。每项 action 指定审核职责，" +
	"field 和 scopeKey 指定字段与原件范围，sourceIds 是可引用的线索。rules 及上述条款只用于解释清单中的动作与返回格式。" +
	"剩余规则职责只核对尚未列举的独立事项，不重复执行 localChecks 指明的已结清动作。" +
	"同一原文可用于不同的业务语义判断或跨材料勾稽。证据不足时说明缺口。仍按约定返回规则级结果，服务端负责合并已核结论。"

// ModelPendingCheck 记录一次模型请求负责的字段、检查动作、范围及原文编号。
type ModelPendingCheck struct {
	RuleID        string   `json:"ruleId"`
	CheckKey      string   `json:"checkKey,omitempty"`
	Field         string   `json:"field,omitempty"`
	ScopeKey      string   `json:"scopeKey,omitempty"`
	Title         string   `json:"title"`
	Action        string   `json:"action"`
	SourceIDs     []string `json:"sourceIds,omitempty"`
	Mode          string   `json:"mode,omitempty"`
	ReportSection string   `json:"reportSection,omitempty"`
}

const (
	pendingIndependent = "independent"
	pendingComparison  = "comparison"
	pendingSummary     = "summary"
)

// pendingAuditChecks 用途 生成本轮实际交给 AI 的审查动作，分开原格检查、业务职责和跨材料比较。
// 参数 sources、rules、phase 为本次送审原文、规则与职责，serverItems、serverComparisons 为已收口的规则级结果。
// 返回值 剩余审核动作，局部证据、报告职责和未结清比较仍有各自的审核入口。
// checkTargetsSources 用途 核对字段动作的目标位置是否落在本轮来源。
// 参数 check 为字段计划，sources 为本次送审原文。
// 返回值 目标附件与位置均命中，或计划没有目标位置时为真。
func checkTargetsSources(check AuditSubcheck, sources []preparedSource) bool {
	refs := slices.Clone(check.Evidence)
	if check.target.AttachmentID != "" || check.target.Location != "" {
		refs = append(refs, check.target)
	}
	if len(refs) == 0 {
		return true
	}
	for _, source := range sources {
		for _, ref := range refs {
			if ref.materialKey() != source.Ref.materialKey() {
				continue
			}
			if ref.Location == "" || ref.Location == source.Ref.Location ||
				strings.Contains(source.Ref.Location, ref.Location) ||
				strings.Contains(ref.Location, source.Ref.Location) {
				return true
			}
		}
	}
	return false
}

// rulesForPending 用途 只保留本轮确实有待核动作的规则。
func rulesForPending(rules []Rule, pending []ModelPendingCheck) []Rule {
	keep := make(map[string]bool, len(pending))
	for _, check := range pending {
		keep[check.RuleID] = true
	}
	return slices.DeleteFunc(slices.Clone(rules), func(rule Rule) bool { return !keep[rule.ID] })
}

// ruleRelevantToSources 用途 判断规则级待核动作是否落在本轮材料范围。
// 参数 ruleID 为规则，sources 为本次送审原文。
// 返回值 无字段计划时为真；有计划时至少一个字段目标在本轮来源中。
func (d *DeepSeek) ruleRelevantToSources(ruleID string, sources []preparedSource) bool {
	var checks []AuditSubcheck
	for _, check := range d.auditSubcheckPlan {
		if check.RuleID == ruleID {
			checks = append(checks, check)
		}
	}
	if len(checks) == 0 {
		return true
	}
	for _, check := range checks {
		if checkTargetsSources(check, sources) {
			return true
		}
	}
	return false
}

func (d *DeepSeek) pendingAuditChecks(sources []preparedSource, rules []Rule, phase string,
	serverItems, serverComparisons []string,
) []ModelPendingCheck {
	pending := make([]ModelPendingCheck, 0, len(rules))
	for _, rule := range rules {
		if !slices.Contains(serverItems, rule.ID) {
			pending = append(pending, ModelPendingCheck{
				RuleID: rule.ID, CheckKey: rule.ID, Title: rule.Title, Action: phase,
			})
		}
		if phase == pendingComparison && !slices.Contains(serverComparisons, rule.ID) {
			pending = append(pending, ModelPendingCheck{
				RuleID: rule.ID, CheckKey: rule.ID, Title: rule.Title, Action: "cross_material",
			})
		}
	}
	var reportSources []preparedSource
	if phase == pendingComparison {
		for _, source := range sources {
			if source.Prompt.Category == report {
				reportSources = append(reportSources, source)
			}
		}
	}
	for _, check := range d.auditSubcheckPlan {
		if d.board != nil && d.board.entries[phase2CheckpointInstance(check)] != checkpointNeedAI {
			continue
		}
		if !slices.ContainsFunc(rules, func(rule Rule) bool { return rule.ID == check.RuleID }) {
			continue
		}
		action := pendingCheckAction(check.Key)
		if phase == pendingIndependent && action == "cross_material" ||
			action == "cross_material" && slices.Contains(serverComparisons, check.RuleID) ||
			action != "cross_material" && slices.Contains(serverItems, check.RuleID) {
			continue
		}
		actionSources := sources
		if phase == pendingComparison && action != "cross_material" {
			actionSources = reportSources
		}
		ids, relevant := pendingCheckSources(check, actionSources)
		if !relevant || d.localCheckSettled(check) {
			continue
		}
		pending = append(pending, ModelPendingCheck{
			RuleID: check.RuleID, CheckKey: pendingCheckKey(check), Field: check.Key, ScopeKey: pendingCheckScope(check),
			Title: check.Title, Action: action, SourceIDs: ids,
		})
	}
	return pending
}

// pendingCheckKey 用途 为规则字段生成稳定且可区分的检查点标识。
// 参数 check 为核验计划中的字段动作。
// 返回值 规则、字段及范围后缀组成的检查点。
func pendingCheckKey(check AuditSubcheck) string {
	key := check.RuleID + "." + check.Key
	if scope := pendingCheckScope(check); scope != "" {
		key += "@" + scope[:min(8, len(scope))]
	}
	return key
}

// pendingCheckAction 用途 区分需要原件核对的字段与双边对照职责。
// 参数 field 为核验计划的字段标识。
// 返回值 送审动作类型。
func pendingCheckAction(field string) string {
	switch field {
	case personnelContactField, reportConclusionNameField, finalProtectionComparisonField,
		filingCurrentReportLevelField:
		return "cross_material"
	}
	if strings.HasPrefix(field, crossDateFieldPrefix) {
		return "cross_material"
	}
	return "field"
}

// pendingCheckSources 用途 将动作限定在本次来源身份与位置，缺少定位时保留规则内待核。
// 参数 check、sources 为字段动作和本次送审原文。
// 返回值 可引用的编号，以及该动作与本轮材料是否有关。
func pendingCheckSources(check AuditSubcheck, sources []preparedSource) ([]string, bool) {
	refs := slices.Clone(check.Evidence)
	if check.target.AttachmentID != "" || check.target.Location != "" {
		refs = append(refs, check.target)
	}
	var ids []string
	relevant := len(refs) == 0
	for _, source := range sources {
		for _, ref := range refs {
			if ref.materialKey() != source.Ref.materialKey() {
				continue
			}
			relevant = true
			if ref.Location == source.Ref.Location && !slices.Contains(ids, source.Prompt.ID) {
				ids = append(ids, source.Prompt.ID)
			}
		}
	}
	return ids, relevant
}

// localCheckSettled 用途 仅按同一计划中的确定性结论剔除已核动作。
// 参数 check 为本轮候选，字段、出处及状态均由原始核验计划保存。
// 返回值 已结清且具备同一核验依据时为真。
func (d *DeepSeek) localCheckSettled(check AuditSubcheck) bool {
	return slices.ContainsFunc(d.localAuditPlan, func(settled AuditSubcheck) bool {
		return check.RuleID == settled.RuleID && check.Key == settled.Key &&
			check.ScopeKey == settled.ScopeKey && check.target == settled.target &&
			check.Status == settled.Status && slices.Equal(check.Evidence, settled.Evidence)
	})
}

// pendingCheckScope 用途 为计划回执生成可关联历史请求且不含原文的范围标识。
// 参数 check 为已分配字段、原件位置及可选显式范围的计划回执。
// 返回值 计划原有范围，或根据原件身份和位置生成的稳定标识。
func pendingCheckScope(check AuditSubcheck) string {
	if check.ScopeKey != "" {
		return check.ScopeKey
	}
	var refs []Evidence
	for _, ref := range append(slices.Clone(check.Evidence), check.target) {
		refs = append(refs, Evidence{
			AttachmentID: ref.AttachmentID, FileName: ref.FileName, ScopeID: ref.ScopeID, Location: ref.Location,
		})
	}
	scope, _ := fingerprint(check.RuleID, check.Key, refs)
	return scope
}

// scopePendingFollowup 用途 在服务端结果及来源范围均确定之后登记续审职责。
// 参数 input、sources 为本轮续审及发送给模型的原件。
// 返回值 无。
func (d *DeepSeek) scopePendingFollowup(input *reviewFollowup, sources []preparedSource) {
	phase := pendingIndependent
	if input.Stage == "cross_check" {
		phase = pendingComparison
	}
	input.PendingChecks = d.pendingAuditChecks(sources, input.Rules, phase,
		input.ServerItems, input.ServerComparisons)
}

// settledFollowupRules 用途 在每条规则的独立审核和跨材料比较均有既有回执时直接合并。
// 参数 rules、items、comparisons 为本次范围和已结清的两种结果。
// 返回值 可整组跳过模型请求的合并结果，仍有待核动作时返回空。
func settledFollowupRules(rules []Rule, items, comparisons []Result) []Result {
	if len(items) != len(rules) || len(comparisons) != len(rules) {
		return nil
	}
	merged := make([]Result, 0, len(rules))
	for _, rule := range rules {
		item := slices.IndexFunc(items, func(result Result) bool { return result.RuleID == rule.ID })
		comparison := slices.IndexFunc(comparisons, func(result Result) bool { return result.RuleID == rule.ID })
		if item < 0 || comparison < 0 {
			return nil
		}
		merged = append(merged, mergeFollowupRule(items[item], comparisons[comparison]))
	}
	return merged
}
