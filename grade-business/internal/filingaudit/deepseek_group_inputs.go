package filingaudit

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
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
// 返回值 已完成的组内规则、备案表行业核验及覆盖不完整时的错误。
func (d *DeepSeek) reviewDocumentGroups(ctx context.Context, doc Document, unit Unit, scope string,
	store ReviewCheckpoints, progress groupProgress,
) (BatchResult, error) {
	checks, err := assessGroups(ctx, store, scope, documentRules(doc.Kind), progress,
		func(callCtx context.Context, group ruleGroup, rules []Rule) ([]Result, error) {
			return d.assessDocumentGroup(callCtx, doc, unit, group, rules, scope, store)
		})
	review := BatchResult{Checks: checks}
	for i := range review.Checks {
		if industry := review.Checks[i].Industry; industry != nil {
			review.IndustryType = industry.Label
			review.Checks[i].Industry = nil
		}
	}
	return review, err
}

// assessDocumentGroup 用途 当备案表的规则组仍超时时，缩小到未完成的单条规则。
// 参数 ctx、doc、unit、group、rules、scope、store 为任务、原件、名录、范围、规则、指纹和检查点。
// 返回值 已核验的规则结果及未完成的原因。
func (d *DeepSeek) assessDocumentGroup(ctx context.Context, doc Document, unit Unit,
	group ruleGroup, rules []Rule, scope string, store ReviewCheckpoints,
) ([]Result, error) {
	if doc.Kind != form || len(rules) == 1 {
		return d.requestDocumentGroup(ctx, doc, unit, group, rules, store)
	}
	splitKey, err := fingerprint(checkpointProtocol, "document-group-split", scope, group.id)
	if err != nil {
		return nil, err
	}
	var partial BatchResult
	var split bool
	if store != nil {
		partial, split, err = store.Load(ctx, splitKey)
		if err != nil {
			return nil, err
		}
	}
	if !split {
		partial.Checks, err = d.requestDocumentGroup(ctx, doc, unit, group, rules, store)
		if ctx.Err() != nil || (!errors.Is(err, modelTimeout) && !errors.Is(err, modelOutputLimit)) {
			return partial.Checks, err
		}
		if store != nil {
			if err := store.Save(ctx, splitKey, partial); err != nil {
				return partial.Checks, err
			}
		}
	}
	return d.assessDocumentRules(ctx, doc, unit, group, rules, splitKey, store, partial.Checks)
}

// assessDocumentRules 用途 单独核验仍缺少结果的规则，保留已通过校验的规则检查点。
// 参数 ctx、doc、unit、group、rules、scope、store、checks 为任务、原件、名录、组、规则、拆分指纹、存储和已有结果。
// 返回值 当前组已核验结果及可重试或阻断原因。
func (d *DeepSeek) assessDocumentRules(ctx context.Context, doc Document, unit Unit,
	group ruleGroup, rules []Rule, scope string, store ReviewCheckpoints, checks []Result,
) ([]Result, error) {
	accepted := make(map[string]Result, len(rules))
	putRuleResults(accepted, checks)
	var deferred error
	for _, rule := range rules {
		if accepted[rule.ID].RuleID != "" {
			continue
		}
		if err := ctx.Err(); err != nil {
			return orderedRules(accepted, rules), err
		}
		group.rules = []string{rule.ID}
		items, err := assessOneGroup(ctx, store, scope, group, 0, nil,
			func(callCtx context.Context, single ruleGroup, missing []Rule) ([]Result, error) {
				return d.requestDocumentGroup(callCtx, doc, unit, single, missing, store)
			})
		putRuleResults(accepted, items)
		if err != nil && !recoverableGroupError(err) {
			return orderedRules(accepted, rules), err
		}
		deferred = errors.Join(deferred, err)
	}
	return orderedRules(accepted, rules), deferred
}

// requestDocumentGroup 用途 发送限定规则和脱敏证据的单件审核请求。
// 参数 ctx、doc、unit、group、rules、store 为执行上下文、原件、名录、当前组、待审规则和检查点。
// 返回值 经原文校验的规则结果及请求错误。
func (d *DeepSeek) requestDocumentGroup(ctx context.Context, doc Document, unit Unit,
	group ruleGroup, rules []Rule, store ReviewCheckpoints,
) ([]Result, error) {
	group.rules = slices.DeleteFunc(slices.Clone(group.rules), func(id string) bool {
		return !slices.ContainsFunc(rules, func(rule Rule) bool { return rule.ID == id })
	})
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
		d.outputBudget(doc.Kind), []aiMessage{{"system", instructions}, {"user", string(input)}},
		map[string]string{"type": "json_object"}})
	if err != nil {
		return nil, err
	}
	return d.completeScopedReview(ctx, ReviewingMaterials, wire, sources, rules, store)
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
		if validationErr == nil && stage == ReviewingMaterials {
			for i := range results {
				if results[i].RuleID == "system_and_unit" {
					if label := verifiedFilingIndustry(raw, sources); label != "" {
						results[i].Industry = &FilingIndustry{Status: "verified", Label: label}
					}
					break
				}
			}
		}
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
	store = serializeReviewCheckpoints(store)
	if store != nil {
		key, err := groupedRouteKey(scope)
		if err != nil {
			return nil, err
		}
		if err := store.Save(ctx, key, BatchResult{}); err != nil {
			return nil, err
		}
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
			if err != nil && !recoverableGroupError(err) {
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

// serializedReviewCheckpoints 保证并发单件和终审请求串行访问检查点。
type serializedReviewCheckpoints struct {
	store ReviewCheckpoints
	lock  sync.Mutex
}

// serializeReviewCheckpoints 用途为复用串行检查点访问器，保护并发调用的读写顺序。
// 参数 store 为可选的批次检查点存储。
// 返回值 nil、原串行访问器或被包装的存储。
func serializeReviewCheckpoints(store ReviewCheckpoints) ReviewCheckpoints {
	if store == nil {
		return nil
	}
	if _, ok := store.(*serializedReviewCheckpoints); ok {
		return store
	}
	return &serializedReviewCheckpoints{store: store}
}

// Load 用途串行读取已校验的检查点，避免并发请求同时访问存储。
// 参数 ctx、key 为当前任务上下文和检查点指纹。
// 返回值 已保存结果、命中状态及读取错误。
func (guard *serializedReviewCheckpoints) Load(ctx context.Context, key string) (BatchResult, bool, error) {
	guard.lock.Lock()
	defer guard.lock.Unlock()
	result, hit, err := guard.store.Load(ctx, key)
	if err != nil {
		return BatchResult{}, false, fmt.Errorf("%w: %w", ErrReviewCheckpoint, err)
	}
	return result, hit, nil
}

// Save 用途串行保存已验证的单件、规则组或终审结论。
// 参数 ctx、key、result 为当前任务上下文、检查点指纹和已验证结论。
// 返回值 保存或租约错误。
func (guard *serializedReviewCheckpoints) Save(ctx context.Context, key string, result BatchResult) error {
	guard.lock.Lock()
	defer guard.lock.Unlock()
	if err := guard.store.Save(ctx, key, result); err != nil {
		return fmt.Errorf("%w: %w", ErrReviewCheckpoint, err)
	}
	return nil
}

// BeforeRequest 用途串行校验模型请求前的规则版本和任务领取状态。
// 参数 ctx 为当前请求所属的任务上下文。
// 返回值 任务有效时为空，否则返回输入或租约错误。
func (guard *serializedReviewCheckpoints) BeforeRequest(ctx context.Context) error {
	guard.lock.Lock()
	defer guard.lock.Unlock()
	if err := guard.store.BeforeRequest(ctx); err != nil {
		return fmt.Errorf("%w: %w", ErrReviewCheckpoint, err)
	}
	return nil
}

// continueGroups 用途为用当前规则的首轮结论及双方必要依据分组续审。
// 参数 ctx、file、forms、unit、observations、stage、scope、store 为上下文、首轮材料、备案表、名录、视觉信息、阶段、范围与检查点。
// 返回值 完整续审时合并已证实的独立结论，未覆盖全部规则时返回已保存部分与错误。
func (d *DeepSeek) continueGroups(ctx context.Context, file reviewedDocument, forms []reviewedDocument,
	unit Unit, observations []preparedSource, stage, scope string, store ReviewCheckpoints,
) ([]Result, error) {
	checks, err := assessGroups(ctx, store, scope, nil, nil, func(callCtx context.Context, group ruleGroup, rules []Rule) ([]Result, error) {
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
// 参数 file、group、rules、unit 为单件结论、规则组、待审规则和名录，
// own、truncated、last 为原件依据、正文截断标记和续审输入。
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
		d.outputBudget(file.doc.Kind), messages, map[string]string{"type": "json_object"}})
}
