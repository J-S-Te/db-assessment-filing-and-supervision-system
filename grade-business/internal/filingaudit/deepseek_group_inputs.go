package filingaudit

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"strings"
	"sync"
)

var reportSectionHeading = regexp.MustCompile(`(?m)^(?:R[0-9]{2} .*→.*|【[^\n]*】)$`)

// containsOne 用途为判断原文是否含有至少一项规则相关词。
// 参数 text、words 为归一化正文和候选词。
// 返回值 找到词时为真。
func containsOne(text string, words []string) bool {
	return slices.ContainsFunc(words, func(word string) bool { return strings.Contains(text, word) })
}

// sourceMatchesGroup 选择组内原文，保留资产组识别云角色所需的业务证据。
// 参数 source、group 为已脱敏来源及目标规则组。
// 返回值 来源可用于本组时为真。
func sourceMatchesGroup(source promptSource, group ruleGroup) bool {
	switch {
	case source.RuleID != "":
		return slices.Contains(group.rules, source.RuleID)
	case source.Matrix != nil:
		return group.id == "protection"
	case source.BusinessSection != "":
		return group.id == "business" || group.id == "assets_data" &&
			containsOne(comparable(source.Text), []string{"云平台", "云服务", "公有云", "私有云", "混合云", "租户", "机房"})
	}
	text := comparable(source.Text)
	return containsOne(text, group.keywords) || containsOne(text, []string{"系统名称", "定级对象名称", "定级对象编号"})
}

// reportPromptForGroup 用途为保留定级通用要求与本组适用章节，限制模型本轮审核范围。
// 参数 group 为本轮目标规则组。
// 返回值 与正式定级报告专项要求一致的组内提示。
func reportPromptForGroup(group ruleGroup) string {
	locations := reportSectionHeading.FindAllStringIndex(classificationReportReviewPrompt, -1)
	var prompt strings.Builder
	for i, location := range locations {
		name := classificationReportReviewPrompt[location[0]:location[1]]
		include := containsOne(name, group.rules) || strings.Contains(name, "专项审核") ||
			strings.Contains(name, "依据性质") || strings.Contains(name, "结果与修改意见") ||
			group.id == "protection" && strings.Contains(name, "两张矩阵")
		if !include {
			continue
		}
		end := len(classificationReportReviewPrompt)
		if i+1 < len(locations) {
			end = locations[i+1][0]
		}
		prompt.WriteString(classificationReportReviewPrompt[location[0]:end])
	}
	return prompt.String()
}

// sourcePrompts 用途为把可校验原文转换成供应商请求中的出处对象。
// 参数 sources 为同时保存原文位置和模型提示的来源。
// 返回值 不含内部附件句柄的提示来源。
func sourcePrompts(sources []preparedSource) []promptSource {
	result := make([]promptSource, 0, len(sources))
	for _, source := range sources {
		result = append(result, source.Prompt)
	}
	return result
}

// reviewDocumentGroups 用途为按固定规则范围检查单份材料，完成组写入原有检查点。
// 参数 ctx、doc、unit、scope、store、progress 为任务上下文、原件、名录、阶段指纹、存储和进度。
// 返回值 已完成的组内规则，覆盖不完整时附带错误。
func (d *DeepSeek) reviewDocumentGroups(ctx context.Context, doc Document, unit Unit, scope string,
	store ReviewCheckpoints, progress groupProgress,
) ([]Result, error) {
	return assessGroups(ctx, store, scope, nil, progress, false, func(callCtx context.Context, group ruleGroup, rules []Rule) ([]Result, error) {
		sources, truncated := prepareDocumentSources(doc, &group)
		payload := struct {
			Group     string         `json:"ruleGroup"`
			Rules     []Rule         `json:"rules"`
			Unit      Unit           `json:"unit"`
			Sources   []promptSource `json:"sources"`
			Truncated bool           `json:"textExcerptTruncated,omitempty"`
		}{group.id, rules, maskedUnit(unit), sourcePrompts(sources), truncated}
		specialty := documentSpecialtyPrompt(doc.Kind)
		if doc.Kind == report {
			specialty = reportPromptForGroup(group)
		}
		instructions := groupedSystemPrompt(auditSystemPrompt + documentReviewPrompt + specialty)
		input, err := json.Marshal(payload)
		if err != nil {
			return nil, err
		}
		wire, err := json.Marshal(completionInput{d.config.Model, d.config.DocumentReasoningEffort,
			min(12288, d.outputBudget(doc.Kind)), []aiMessage{{"system", instructions}, {"user", string(input)}},
			map[string]string{"type": "json_object"}})
		if err != nil {
			return nil, err
		}
		return d.completeScopedReview(callCtx, ReviewingMaterials, wire, sources, rules, store)
	})
}

// completeScopedReview 用途为发出指定规则的请求并校验结果，留待调用方判断缺项。
// 参数 ctx、stage、wire、sources、rules、store 为任务、请求、来源、范围及租约。
// 返回值 已解码的范围内结果或模型请求错误。
func (d *DeepSeek) completeScopedReview(ctx context.Context, stage string, wire []byte,
	sources []preparedSource, rules []Rule, store ReviewCheckpoints,
) ([]Result, error) {
	var results []Result
	err := d.runConversationRequest(ctx, stage, wire, store, func(raw []byte) (bool, error) {
		var validationErr error
		results, validationErr = validateScopedItems(raw, sources, rules)
		return hasInvalidReviewEvidence(results), validationErr
	})
	return results, err
}

// selectGroupReviews 用途为选取与本次规则相关的已核验单件结论及其引用。
// 参数 reviews、rules 为终审或跨材料续审的完整单件序列及目标规则。
// 返回值 当前组单件结论与必须保留的出处 ID。
func selectGroupReviews(reviews []summaryFile, rules []Rule) ([]summaryFile, map[string]bool) {
	refs := make(map[string]bool)
	scoped := make([]summaryFile, 0, len(reviews))
	for _, review := range reviews {
		copy := summaryFile{Name: review.Name, Category: review.Category, attachmentID: review.attachmentID}
		for _, item := range review.Checks {
			if !slices.ContainsFunc(rules, func(r Rule) bool { return r.ID == item.RuleID }) {
				continue
			}
			copy.Checks = append(copy.Checks, item)
			if item.RuleID == "assets" {
				copy.TopologyStatus = review.TopologyStatus
			}
			for _, ref := range item.Evidence {
				refs[ref.SourceID] = true
			}
		}
		scoped = append(scoped, copy)
	}
	return scoped, refs
}

// selectGroupSources 用途为保留本规则组的原文、实际引用和关联对象所需的证据。
// 参数 sources、group、refs 为原始证据表、规则组选项及经核验的出处标识。
// 返回值 维持现有出处编号的受控子集。
func selectGroupSources(sources []preparedSource, group ruleGroup, refs map[string]bool) []preparedSource {
	return slices.DeleteFunc(slices.Clone(sources), func(source preparedSource) bool {
		return !refs[source.Prompt.ID] && !sourceMatchesGroup(source.Prompt, group)
	})
}

// summaryPromptForRules 用途为保留通用终审要求与所请求规则的指引。
// 参数 rules 为本轮请求的具体规则。
// 返回值 适用的终审提示词。
func summaryPromptForRules(rules []Rule) string {
	var prompt strings.Builder
	keep := true
	for _, line := range strings.Split(summaryReviewPrompt, "\n") {
		if name, _, ok := strings.Cut(line, "。"); ok && HasRule(name) {
			keep = slices.ContainsFunc(rules, func(rule Rule) bool { return rule.ID == name })
		}
		if strings.HasPrefix(line, "【结论与修改建议】") {
			keep = true
		}
		if keep {
			prompt.WriteString(line + "\n")
		}
	}
	return prompt.String()
}

// summarizeGroups 在共享模型配额内并行汇总独立规则组，只提交相关证据。
// 参数 ctx、reviews、sources、remaining、confirmed、unit、scope、store 为任务、单件结果、证据、待核规则、已确认问题、名录、阶段指纹和存储。
// 返回值 可验证的终审规则结果和覆盖错误。
func (d *DeepSeek) summarizeGroups(ctx context.Context, reviews []summaryFile, sources []preparedSource,
	remaining []Rule, confirmed map[string]Result, unit Unit, scope string, store ReviewCheckpoints,
) ([]Result, error) {
	if store != nil {
		key, err := groupedRouteKey(scope)
		if err != nil {
			return nil, err
		}
		if err := store.Save(ctx, key, BatchResult{}); err != nil {
			return nil, err
		}
		store = &summaryCheckpointLock{store: store}
	}
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	type groupOutcome struct {
		items []Result
		err   error
	}
	outcomes := make([]groupOutcome, len(auditRuleGroups))
	var workers sync.WaitGroup
	for index, group := range auditRuleGroups {
		group.rules = slices.DeleteFunc(slices.Clone(group.rules), func(id string) bool {
			return !slices.ContainsFunc(remaining, func(rule Rule) bool { return rule.ID == id })
		})
		if len(group.rules) == 0 {
			continue
		}
		workers.Go(func() {
			partial := make(map[string]Result)
			review := boundedSummaryGroup{group, reviews, sources, confirmed, unit, scope, store}
			items, err := assessOneGroup(ctx, store, scope, group, 0, nil,
				func(callCtx context.Context, _ ruleGroup, rules []Rule) ([]Result, error) {
					return d.summarizeBoundedGroup(callCtx, review, rules, partial)
				})
			putRuleResults(partial, items)
			outcomes[index] = groupOutcome{orderedRules(partial, catalog), err}
			if err != nil && !recoverableGroupError(err, true) {
				cancel(err)
			}
		})
	}
	workers.Wait()
	items := make(map[string]Result)
	var deferred error
	for _, outcome := range outcomes {
		putRuleResults(items, outcome.items)
		deferred = errors.Join(deferred, outcome.err)
	}
	if cause := context.Cause(ctx); cause != nil {
		deferred = cause
	}
	return orderedRules(items, catalog), deferred
}

// summaryCheckpointLock 保证并发终审的检查点与领取状态按顺序读写。
type summaryCheckpointLock struct {
	store ReviewCheckpoints
	lock  sync.Mutex
}

// Load 串行读取对应终审组已经校验的结论。
// 参数 ctx 为当前任务，key 为组输入指纹。
// 返回值 已保存结果、命中状态和读取错误。
func (guard *summaryCheckpointLock) Load(ctx context.Context, key string) (BatchResult, bool, error) {
	guard.lock.Lock()
	defer guard.lock.Unlock()
	return guard.store.Load(ctx, key)
}

// Save 串行保存已完成的终审组或子项。
// 参数 ctx、key 和 result 为当前任务、组输入指纹和已验证结论。
// 返回值 保存或租约错误。
func (guard *summaryCheckpointLock) Save(ctx context.Context, key string, result BatchResult) error {
	guard.lock.Lock()
	defer guard.lock.Unlock()
	return guard.store.Save(ctx, key, result)
}

// BeforeRequest 串行校验本组付费请求前的版本和领取状态。
// 参数 ctx 为本组的任务上下文。
// 返回值 只有任务仍有效才返回空错误。
func (guard *summaryCheckpointLock) BeforeRequest(ctx context.Context) error {
	guard.lock.Lock()
	defer guard.lock.Unlock()
	return guard.store.BeforeRequest(ctx)
}

// continueGroups 用途为用当前规则的首轮结论及双方必要依据分组续审。
// 参数 ctx、file、forms、unit、observations、stage、scope、store 为上下文、首轮材料、备案表、名录、视觉信息、阶段、范围与检查点。
// 返回值 完整续审时合并已证实的独立结论，未覆盖全部规则时返回已保存部分与错误。
func (d *DeepSeek) continueGroups(ctx context.Context, file reviewedDocument, forms []reviewedDocument,
	unit Unit, observations []preparedSource, stage, scope string, store ReviewCheckpoints,
) ([]Result, error) {
	checks, err := assessGroups(ctx, store, scope, nil, nil, false, func(callCtx context.Context, group ruleGroup, rules []Rule) ([]Result, error) {
		own, truncated := prepareDocumentSources(file.doc, &group)
		observed := selectGroupSources(observations, group, nil)
		last, allSources := comparisonInput(own, observed, forms)
		last.RuleGroup, last.Rules = group.id, rules
		var needed map[string]bool
		last.FormReviews, needed = selectGroupReviews(last.FormReviews, rules)
		for _, source := range own {
			needed[source.Prompt.ID] = true
		}
		for _, fact := range last.FormFacts {
			needed[fact.SourceID] = true
		}
		sources := selectGroupSources(allSources, group, needed)
		last.Sources = sourcePrompts(sources)
		wire, err := d.groupFollowupWire(file, group, rules, unit, own, truncated, last)
		if err != nil {
			return nil, err
		}
		var results []Result
		err = d.runConversationRequest(callCtx, stage, wire, store, func(raw []byte) (bool, error) {
			var validationErr error
			results, validationErr = validateFollowupRules(raw, sources, len(forms) > 0, rules)
			return hasInvalidReviewEvidence(results), validationErr
		})
		return results, err
	})
	if err != nil {
		return checks, err
	}
	return preserveInitialChecks(file.checks, checks), nil
}

// groupFollowupWire 用途为重建只包含当前规则的 user、assistant 和续审上下文。
// 参数 file、group、rules、unit、own、truncated、last 为单件结论、范围、名录、原件和本轮输入。
// 返回值 官方多轮 JSON 格式的请求或编码错误。
func (d *DeepSeek) groupFollowupWire(file reviewedDocument, group ruleGroup, rules []Rule, unit Unit,
	own []preparedSource, truncated bool, last reviewFollowup,
) ([]byte, error) {
	initial, err := json.Marshal(struct {
		Rules     []Rule         `json:"rules"`
		Unit      Unit           `json:"unit"`
		Sources   []promptSource `json:"sources"`
		Truncated bool           `json:"textExcerptTruncated,omitempty"`
	}{rules, maskedUnit(unit), sourcePrompts(own), truncated})
	if err != nil {
		return nil, err
	}
	selected := slices.DeleteFunc(slices.Clone(file.checks), func(item Result) bool {
		return !slices.ContainsFunc(rules, func(rule Rule) bool { return rule.ID == item.RuleID })
	})
	previous, err := json.Marshal(map[string][]aiItem{"items": historyItems(selected, own)})
	if err != nil {
		return nil, err
	}
	body, err := json.Marshal(last)
	if err != nil {
		return nil, err
	}
	specialty := documentSpecialtyPrompt(file.doc.Kind)
	if file.doc.Kind == report {
		specialty = reportPromptForGroup(group)
	}
	instructions := groupedSystemPrompt(auditSystemPrompt + documentReviewPrompt + specialty + followupPrompt)
	messages := []aiMessage{{"system", instructions}, {"user", string(initial)},
		{"assistant", string(previous)}, {"user", string(body)}}
	return json.Marshal(completionInput{d.config.Model, d.config.DocumentReasoningEffort,
		min(12288, d.outputBudget(file.doc.Kind)), messages, map[string]string{"type": "json_object"}})
}
