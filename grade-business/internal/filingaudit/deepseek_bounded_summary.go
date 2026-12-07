package filingaudit

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strconv"
	"unicode/utf8"
)

const summaryInputLimit = 240 << 10
const summaryMessageLimit = 800
const protectionSummaryOutputTokens = 32 << 10

type boundedSummaryGroup struct {
	group     ruleGroup
	files     []summaryFile
	sources   []preparedSource
	confirmed map[string]Result
	unit      Unit
	scope     string
	store     ReviewCheckpoints
}

type summaryOutputResumeJobKey struct{}

// WithSummaryOutputResumeJob 用途 让扩额记录只在同一持久化审核批次内续用。
// 参数 ctx、jobID 为当前领取的上下文及其跨领取保持一致的审核批次标识。
// 返回值 带审核批次标识的上下文，缺少标识时保持原调用语义。
func WithSummaryOutputResumeJob(ctx context.Context, jobID string) context.Context {
	if jobID == "" {
		return ctx
	}
	return context.WithValue(ctx, summaryOutputResumeJobKey{}, jobID)
}

// marshalSummaryInput 用途为序列化终审输入，超限时精简模型可见的单件意见。
// 参数 input 为原始模型输入，全文结论及真实出处留在审核批次。
// 返回值 常规或精简的 JSON 输入，调用方判断是否仍超出请求限额。
func marshalSummaryInput(input summaryInput) ([]byte, error) {
	wire, err := json.Marshal(input)
	if err != nil || len(wire) <= summaryInputLimit {
		return wire, err
	}
	input.Files = slices.Clone(input.Files)
	for index := range input.Files {
		file := &input.Files[index]
		file.Checks = slices.Clone(file.Checks)
		for i := range file.Checks {
			file.Checks[i].Message = summaryMessageExcerpt(file.Checks[i].Message)
		}
	}
	input.ConfirmedFindings = maps.Clone(input.ConfirmedFindings)
	for id, message := range input.ConfirmedFindings {
		input.ConfirmedFindings[id] = summaryMessageExcerpt(message)
	}
	return json.Marshal(input)
}

// summaryMessageExcerpt 用途为在字符边界截取发给模型的长意见，减少重复的上下文。
// 参数 message 为可信的单件意见或已确认问题。
// 返回值 保留原文前段和摘录标记的意见，短意见保持原样。
func summaryMessageExcerpt(message string) string {
	if len(message) <= summaryMessageLimit {
		return message
	}
	cut := summaryMessageLimit
	for !utf8.RuneStart(message[cut]) {
		cut--
	}
	return message[:cut] + "（审核意见摘录）"
}

// scopedInput 用途 按当前待审规则选择已核实意见和原文，并保留双方必要证据。
// 参数 rules 为本轮实际待审规则。
// 返回值 组内终审输入与用于本轮校验的原文。
func (review boundedSummaryGroup) scopedInput(rules []Rule) (summaryInput, []preparedSource) {
	files, needed := selectGroupReviews(review.files, rules)
	group := review.group
	group.rules = make([]string, 0, len(rules))
	for _, rule := range rules {
		group.rules = append(group.rules, rule.ID)
	}
	sources := selectGroupSources(review.sources, group, needed)
	return newSummaryInput(review.group.id, rules, review.unit, files, sources, review.confirmed), sources
}

// summarizeBoundedGroup 用途为在保持证据完整的前提下拆分超限或缺项的终审组。
// 参数 ctx、review、rules 为任务、组输入及规则范围，partial 收集仍需跨组核实的结果。
// 返回值 各项完整结论和覆盖或执行错误，已完成的独立规则写入检查点。
func (d *DeepSeek) summarizeBoundedGroup(ctx context.Context, review boundedSummaryGroup,
	rules []Rule, partial map[string]Result,
) ([]Result, error) {
	var splitKey string
	if review.store != nil && len(review.group.rules) > 1 {
		var err error
		splitKey, err = fingerprint(checkpointProtocol, "summary-rule-split", review.scope, review.group.id)
		if err != nil {
			return nil, err
		}
		cached, split, err := review.store.Load(ctx, splitKey)
		if err != nil {
			return nil, err
		}
		if split {
			return d.summarizeSplitGroup(ctx, review, rules, partial, cached.Checks, "")
		}
	}
	scoped, sources := review.scopedInput(rules)
	sources = d.phase2SummarySources(&scoped, sources)
	scoped.LocalChecks = d.phase2PromptLocalChecks(sources, rules)
	scoped.PendingChecks = d.pendingAuditChecks(sources, rules, pendingSummary, nil, nil)
	ctx = withExpectedCheckKeys(ctx, pendingCheckKeys(scoped.PendingChecks))
	if shouldSeparateSummaryAssetsData(scoped, d.outputBudget(SummarizingReview)) {
		return d.summarizeSplitGroup(ctx, review, rules, partial, nil, splitKey)
	}
	input, err := marshalSummaryInput(scoped)
	if err != nil {
		return nil, err
	}
	var checks []Result
	if len(input) <= summaryInputLimit {
		checks, err = d.requestBoundedSummaryGroup(ctx, input, sources, rules, review.scope, review.store)
		if len(rules) == 1 || ctx.Err() != nil ||
			err != nil && !recoverableGroupError(err) && !canNarrowModelRequest(err) ||
			err == nil && reusableRuleChecks(checks, rules) {
			return checks, err
		}
	} else if len(rules) == 1 {
		checks, err := d.summarizeMaterialParts(ctx, review, rules)
		if len(checks) != 0 {
			partial[rules[0].ID] = mergeSummaryMaterialChecks(checks)
		}
		return nil, err
	}
	return d.summarizeSplitGroup(ctx, review, rules, partial, checks, splitKey)
}

// summarizeSplitGroup 用途为保存拆分路径和已核验条目，仅重试缺项规则。
// 参数 ctx、review、rules 为任务及当前规则组，partial 收集材料分批结果，
// checks 为已取得的条目，splitKey 是首次拆分应写入的键，续跑时为空。
// 返回值 合并后的完整规则结论和仍未完成的错误。
func (d *DeepSeek) summarizeSplitGroup(ctx context.Context, review boundedSummaryGroup,
	rules []Rule, partial map[string]Result, checks []Result, splitKey string,
) ([]Result, error) {
	accepted := make(map[string]Result, len(rules))
	putRuleResults(accepted, checks)
	if splitKey != "" {
		verified := orderedRules(accepted, rules)
		if err := review.store.Save(ctx, splitKey, BatchResult{Checks: verified}); err != nil {
			return verified, err
		}
	}
	missing := slices.DeleteFunc(slices.Clone(rules), func(rule Rule) bool {
		return accepted[rule.ID].RuleID != ""
	})
	results, err := d.summarizeSeparateRules(ctx, review, missing, partial)
	putRuleResults(accepted, results)
	return orderedRules(accepted, rules), err
}

// summarizeSeparateRules 用途为让规则子项仍可各自查看全批原件，并单独续跑失败规则。
// 参数 ctx、review、rules 为任务、组输入及待审规则，partial 收集仅部分原件通过核验的结论。
// 返回值 已完成的整批规则结论和剩余错误。
func (d *DeepSeek) summarizeSeparateRules(ctx context.Context, review boundedSummaryGroup,
	rules []Rule, partial map[string]Result,
) ([]Result, error) {
	var checks []Result
	var deferred error
	for _, rule := range rules {
		if err := ctx.Err(); err != nil {
			return checks, err
		}
		review.group.rules = []string{rule.ID}
		items, err := assessOneGroup(ctx, review.store, review.scope, review.group, 0, nil,
			func(callCtx context.Context, _ ruleGroup, missing []Rule) ([]Result, error) {
				return d.summarizeBoundedGroup(callCtx, review, missing, partial)
			})
		checks = append(checks, items...)
		if err != nil {
			if !errors.Is(err, ErrModelBatchBudget) && !recoverableGroupError(err) {
				return checks, err
			}
			deferred = errors.Join(deferred, err)
		}
	}
	return checks, deferred
}

// summarizeMaterialParts 用途为对仍超限的单项按原件拆分并保存每批结果。
// 参数 ctx、review 为任务和单项终审范围，rules 仅包含本轮这一项。
// 返回值 已完成的批内检查，附带跨批覆盖不足或其他执行错误。
func (d *DeepSeek) summarizeMaterialParts(ctx context.Context, review boundedSummaryGroup,
	rules []Rule,
) ([]Result, error) {
	if len(review.files) < 2 {
		return nil, modelOutputLimit
	}
	middle := len(review.files) / 2
	var checks []Result
	var deferred error = modelOutputLimit
	for _, files := range [][]summaryFile{review.files[:middle], review.files[middle:]} {
		if err := ctx.Err(); err != nil {
			return checks, err
		}
		part := review
		part.files = files
		part.sources = summaryMaterialSources(review.sources, files, rules)
		items, err := d.summarizeMaterialPart(ctx, part, rules)
		checks = append(checks, items...)
		if err != nil {
			if !errors.Is(err, ErrModelBatchBudget) && !recoverableGroupError(err) {
				return checks, err
			}
			deferred = errors.Join(deferred, err)
		}
	}
	return checks, deferred
}

// summarizeMaterialPart 用途为复用完成的材料子批，子批仍超限时继续拆分。
// 参数 ctx、part、rules 为任务、子批输入、本次唯一规则。
// 返回值 子批的已核验结论与本批覆盖或执行错误。
func (d *DeepSeek) summarizeMaterialPart(ctx context.Context, part boundedSummaryGroup,
	rules []Rule,
) ([]Result, error) {
	scoped, sources := part.scopedInput(rules)
	sources = d.phase2SummarySources(&scoped, sources)
	scoped.LocalChecks = d.phase2PromptLocalChecks(sources, rules)
	scoped.PendingChecks = d.pendingAuditChecks(sources, rules, pendingSummary, nil, nil)
	ctx = withExpectedCheckKeys(ctx, pendingCheckKeys(scoped.PendingChecks))
	input, err := marshalSummaryInput(scoped)
	if err != nil {
		return nil, err
	}
	if len(input) > summaryInputLimit {
		return d.summarizeMaterialParts(ctx, part, rules)
	}
	key, err := fingerprint(checkpointProtocol, "summary-material-part", part.scope, input, sources)
	if err != nil {
		return nil, err
	}
	return assessOneGroup(ctx, part.store, key, part.group, 0, nil,
		func(callCtx context.Context, _ ruleGroup, missing []Rule) ([]Result, error) {
			return d.requestBoundedSummaryGroup(callCtx, input, sources, missing, key, part.store)
		})
}

// requestBoundedSummaryGroup 用途为执行组内终审并核验证据，等级核对可使用较充足的首发额度。
// 参数 ctx、input、sources、rules、scope、store 为任务、限长输入、真实原文、规则、来源范围及租约存储。
// 返回值 通过本轮校验的检查项或请求错误，截断前全组已核验时可完成本组。
func (d *DeepSeek) requestBoundedSummaryGroup(ctx context.Context, input []byte,
	sources []preparedSource, rules []Rule, scope string, store ReviewCheckpoints,
) ([]Result, error) {
	instructions := groupedSystemPrompt(auditSystemPrompt+summaryPromptForRules(rules)) + pendingAuditPrompt
	if len(d.phase2PromptLocalChecks(sources, rules)) != 0 {
		instructions += localAuditScopePrompt
	}
	instructions += summaryAssetContextPrompt(sources, rules) + summaryReportDataContextPrompt(sources, rules)
	instructions += d.terminalSummarySourcePrompt(sources) + d.terminalSummaryObligationsPrompt(rules) + pendingAuditPrompt
	instructions = withGroupRetryPrompt(ctx, instructions)
	instructions, budget := d.initialRuleOutput(SummarizingReview, rules, instructions)
	effort := d.reasoningForRules(SummarizingReview, rules)
	if len(rules) == 1 && rules[0].ID == "protection_level" && effort == "max" &&
		d.config.SummaryMaxTokens == 0 && budget == defaultDeepSeekConfig().MaxTokens {
		budget = max(budget, min(protectionSummaryOutputTokens, d.retryOutputBudget()))
	}
	wire, err := json.Marshal(completionInput{d.config.Model, effort,
		budget, []aiMessage{{"system", d.phase2ModelPrompt(instructions)}, {"user", string(input)}},
		map[string]string{"type": "json_object"}})
	if err != nil {
		return nil, err
	}
	complete := func(callCtx context.Context, body []byte) ([]Result, error) {
		checks, err := d.completeScopedReview(callCtx, SummarizingReview, body, sources, rules, store)
		if errors.Is(err, modelOutputLimit) && callCtx.Err() == nil && reusableRuleChecks(checks, rules) {
			return checks, nil
		}
		return checks, err
	}
	if len(rules) != 1 {
		return complete(ctx, wire)
	}
	return d.resumeSingleSummaryOutput(ctx, scope, wire, store, complete)
}

// resumeSingleSummaryOutput 用途 单项响应确实截断之后保存扩额路径，使续领跳过原输出额度。
// 参数 ctx、scope、wire、store、complete 为任务、规则来源范围、原始请求、检查点与证据校验回调。
// 返回值 已核验的单项结论或模型、取消与存储错误。
func (d *DeepSeek) resumeSingleSummaryOutput(ctx context.Context, scope string, wire []byte,
	store ReviewCheckpoints, complete func(context.Context, []byte) ([]Result, error),
) ([]Result, error) {
	ctx = withUsageAttempt(ctx, wire, 0, "", 0)
	var expanded []byte
	var key string
	if jobID, _ := ctx.Value(summaryOutputResumeJobKey{}).(string); jobID != "" && store != nil {
		var err error
		expanded, err = d.increaseOutputBudget(wire)
		if err != nil {
			return nil, err
		}
		key, err = fingerprint(checkpointProtocol, "summary-output-expanded", jobID, scope, wire, expanded)
		if err != nil {
			return nil, err
		}
		if _, hit, err := store.Load(ctx, key); err != nil {
			return nil, err
		} else if hit {
			return complete(withUsageAttempt(ctx, wire, 1, "output_checkpoint", 0), expanded)
		}
	}
	checks, err := complete(ctx, wire)
	if !errors.Is(err, modelOutputLimit) || ctx.Err() != nil {
		return checks, err
	}
	if expanded == nil {
		expanded, err = d.increaseOutputBudget(wire)
		if err != nil {
			return checks, err
		}
	}
	if key != "" {
		if err := store.Save(ctx, key, BatchResult{}); err != nil {
			return checks, err
		}
	}
	return complete(withUsageAttempt(ctx, wire, 1, "output_limit", 0), expanded)
}

// summaryMaterialSources 用途为保留属于材料子批的原文和已核验的跨材料引用。
// 参数 sources、files、rules 为原始出处、子批原件和当前规则。
// 返回值 使用全批原编号的子批出处。
func summaryMaterialSources(sources []preparedSource, files []summaryFile, rules []Rule) []preparedSource {
	_, needed := selectGroupReviews(files, rules)
	return slices.DeleteFunc(slices.Clone(sources), func(source preparedSource) bool {
		return !needed[source.Prompt.ID] && !slices.ContainsFunc(files, func(file summaryFile) bool {
			return file.attachmentID == source.Ref.AttachmentID && file.Name == source.Prompt.File &&
				file.Category == source.Prompt.Category && file.ScopeID == source.Ref.ScopeID
		})
	})
}

// mergeSummaryMaterialChecks 用途为保留已核验的分批问题并说明跨批覆盖范围。
// 参数 checks 为同一规则至少一个已完成的材料子批结论。
// 返回值 含真实依据的分批结果，尚未完成跨批核对时保留待核状态。
func mergeSummaryMaterialChecks(checks []Result) Result {
	const partialMessage = "部分材料已完成汇总，跨批材料仍需核实。"
	result := Result{RuleID: checks[0].RuleID, Status: "manual"}
	for _, check := range checks {
		if check.Status == "fail" && result.Status != "fail" {
			result = mergeProvenIssues(check, result)
			continue
		}
		if check.Status != "fail" && check.Status != "manual" {
			check.Message = ""
		}
		result = mergeProvenIssues(result, check)
	}
	if result.Message == "" {
		result.Message = partialMessage
	} else {
		result.Message = partialMessage + "\n" + result.Message
	}
	return result
}

// summaryGroupScope 用途 仅按本组终审实际读取的证据和规则记录续审检查点。
// 参数 review 为该组待汇总的前序回执与原文集合。
// 返回值 保留原件身份的组指纹及编码错误，其他组的变动不会覆盖本组回执。
func (d *DeepSeek) summaryGroupScope(review boundedSummaryGroup) (string, error) {
	rules := review.group.selectedRules()
	input, sources := review.scopedInput(rules)
	sources = d.phase2SummarySources(&input, sources)
	input.LocalChecks = d.phase2PromptLocalChecks(sources, rules)
	input.PendingChecks = d.pendingAuditChecks(sources, rules, pendingSummary, nil, nil)
	refs := make([]Evidence, 0, len(sources))
	for _, source := range sources {
		refs = append(refs, source.Ref)
	}
	materials := make([]string, 0, len(input.Files))
	for _, file := range input.Files {
		materials = append(materials, auditTraceMaterial(Document{
			AttachmentID: file.attachmentID, FileName: file.Name, ScopeID: file.ScopeID,
		}))
	}
	normalizeSummaryScopeSources(&input)
	return fingerprint(checkpointProtocol, "summary-group-input-v1", d.Profile(), review.group.id,
		auditSystemPrompt, summaryPromptForRules(rules), materials, input, refs)
}

// normalizeSummaryScopeSources 用途 以组内稳定顺序消除全局来源流水号对复用的影响。
// 参数 input 为只用于计算组指纹的输入副本。
// 返回值 无。实际出站编号、原文位置和其他组输入保留不变。
func normalizeSummaryScopeSources(input *summaryInput) {
	aliases := make(map[string]string, len(input.Sources))
	for i := range input.Sources {
		source := &input.Sources[i]
		id := "local-" + strconv.Itoa(i+1)
		aliases[source.ID], source.ID = id, id
	}
	resolve := func(id string) string {
		if canonical, ok := aliases[id]; ok {
			return canonical
		}
		return id
	}
	for i := range input.Files {
		for j := range input.Files[i].Checks {
			item := &input.Files[i].Checks[j]
			item.Evidence = summaryScopeCitations(item.Evidence, resolve)
			item.Findings = slices.Clone(item.Findings)
			for k := range item.Findings {
				finding := &item.Findings[k]
				finding.Evidence = summaryScopeCitations(finding.Evidence, resolve)
			}
		}
	}
	for i := range input.PendingChecks {
		check := &input.PendingChecks[i]
		check.SourceIDs = slices.Clone(check.SourceIDs)
		for j := range check.SourceIDs {
			check.SourceIDs[j] = resolve(check.SourceIDs[j])
		}
	}
	for i := range input.LocalChecks {
		check := &input.LocalChecks[i]
		check.SourceIDs = slices.Clone(check.SourceIDs)
		for j := range check.SourceIDs {
			check.SourceIDs[j] = resolve(check.SourceIDs[j])
		}
	}
}

// summaryScopeCitations 用途 为组指纹转换引用编号并保持原文对应关系。
// 参数 citations、resolve 为原引用及当前组编号映射。
// 返回值 与模型输入隔离的引用副本。
func summaryScopeCitations(citations []aiCitation, resolve func(string) string) []aiCitation {
	citations = slices.Clone(citations)
	for i := range citations {
		citations[i].SourceID = resolve(citations[i].SourceID)
	}
	return citations
}
