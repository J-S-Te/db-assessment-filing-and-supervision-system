package filingaudit

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"unicode/utf8"
)

const summaryInputLimit = 240 << 10
const summaryMessageLimit = 800

type boundedSummaryGroup struct {
	group     ruleGroup
	files     []summaryFile
	sources   []preparedSource
	confirmed map[string]Result
	unit      Unit
	scope     string
	store     ReviewCheckpoints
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

// body 用途为按当前规则组选择适用的已核实意见与来源并生成有界输入。
// 参数 rules 为本轮实际待审规则。
// 返回值 输入、可用于本轮校验的原文和编码错误。
func (review boundedSummaryGroup) body(rules []Rule) ([]byte, []preparedSource, error) {
	files, needed := selectGroupReviews(review.files, rules)
	sources := selectGroupSources(review.sources, review.group, needed)
	input, err := marshalSummaryInput(newSummaryInput(review.group.id, rules, review.unit,
		files, sources, review.confirmed))
	return input, sources, err
}

// summarizeBoundedGroup 用途为在保持证据完整的前提下拆分超限的终审组。
// 参数 ctx、review、rules 为任务、组输入及规则范围，partial 收集仍需跨组核实的结果。
// 返回值 各项完整结论和覆盖或执行错误，已完成的独立规则写入检查点。
func (d *DeepSeek) summarizeBoundedGroup(ctx context.Context, review boundedSummaryGroup,
	rules []Rule, partial map[string]Result,
) ([]Result, error) {
	if len(rules) == 1 && len(review.group.rules) > 1 {
		review.group.rules = []string{rules[0].ID}
	}
	input, sources, err := review.body(rules)
	if err != nil {
		return nil, err
	}
	if len(input) <= summaryInputLimit {
		return d.requestBoundedSummaryGroup(ctx, input, sources, rules, review.store)
	}
	if len(rules) == 1 {
		checks, err := d.summarizeMaterialParts(ctx, review, rules)
		if len(checks) != 0 {
			partial[rules[0].ID] = mergeSummaryMaterialChecks(checks)
		}
		return nil, err
	}
	return d.summarizeSeparateRules(ctx, review, rules, partial)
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
			if !recoverableGroupError(err, true) {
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
			if !recoverableGroupError(err, true) {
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
	input, sources, err := part.body(rules)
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
			return d.requestBoundedSummaryGroup(callCtx, input, sources, missing, part.store)
		})
}

// requestBoundedSummaryGroup 用途为发送一次组内终审并按当前规则和原文核验结果。
// 参数 ctx、input、sources、rules、store 为任务、已限长输入、真实原文、规则及租约存储。
// 返回值 通过本轮校验的检查项或请求错误。
func (d *DeepSeek) requestBoundedSummaryGroup(ctx context.Context, input []byte,
	sources []preparedSource, rules []Rule, store ReviewCheckpoints,
) ([]Result, error) {
	instructions := groupedSystemPrompt(auditSystemPrompt + summaryPromptForRules(rules))
	wire, err := json.Marshal(completionInput{d.config.Model, d.config.ReasoningEffort,
		min(12288, d.outputBudget(SummarizingReview)), []aiMessage{{"system", instructions}, {"user", string(input)}},
		map[string]string{"type": "json_object"}})
	if err != nil {
		return nil, err
	}
	return d.completeScopedReview(ctx, SummarizingReview, wire, sources, rules, store)
}

// summaryMaterialSources 用途为保留属于材料子批的原文和已核验的跨材料引用。
// 参数 sources、files、rules 为原始出处、子批原件和当前规则。
// 返回值 使用全批原编号的子批出处。
func summaryMaterialSources(sources []preparedSource, files []summaryFile, rules []Rule) []preparedSource {
	_, needed := selectGroupReviews(files, rules)
	return slices.DeleteFunc(slices.Clone(sources), func(source preparedSource) bool {
		return !needed[source.Prompt.ID] && !slices.ContainsFunc(files, func(file summaryFile) bool {
			return file.attachmentID == source.Ref.AttachmentID && file.Name == source.Prompt.File &&
				file.Category == source.Prompt.Category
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
