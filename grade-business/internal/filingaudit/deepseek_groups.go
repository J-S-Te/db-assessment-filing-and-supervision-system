package filingaudit

import (
	"context"
	"encoding/json"
	"errors"
	"path"
	"slices"
	"strings"
	"unicode/utf8"
)

type ruleGroup struct {
	id, label          string
	rules              []string
	keywords           []string
	comparisonFollowup bool
}

var auditRuleGroups = []ruleGroup{
	{id: "identity", label: "对象与责任", rules: []string{"object_number", "system_and_unit", "classification_date", "responsible_person", "responsible_entity"},
		keywords: []string{"定级对象", "单位", "编号", "数量", "机构", "主管", "人员", "姓名", "职务", "部门", "责任", "区划", "隶属关系", "运维", "日期", "时间", "信用代码", "行政"}},
	{id: "business", label: "业务描述", rules: []string{"business_description"},
		keywords: []string{"业务描述", "承载业务", "系统服务描述", "子系统名称", "业务功能", "服务范围", "服务对象", "业务独立", "支撑对象", "承载对象"}},
	{id: "protection", label: "安全保护等级", rules: []string{"protection_level"},
		keywords: []string{"等级", "侵害", "一般损害", "严重损害", "损害程度", "重要数据", "核心数据", "表三"}},
	{id: "assets_data", label: "资产与数据", rules: []string{"assets", "carried_data"},
		keywords: []string{"资产", "设备", "拓扑", "部署", "网络", "技术", "边界", "互联", "数据", "存储", "交换", "云计算",
			"云平台", "云服务", "公有云", "私有云", "混合云", "租户", "机房", "托管", "备份", "范围"}},
	{id: "filing_materials", label: "用章与备案证明", rules: []string{"seals", "filing_certificate"},
		keywords: []string{"签章", "盖章", "公章", "签字", "用章", "证明", "云平台", "云计算", "云服务商", "云服务客户", "大数据", "备案编号", "授权"}},
}

const reviewEvidenceQuotePrompt = `每条 evidence 都同时返回 sourceId 和 quote。来源是短句时，quote 填完整原文。长段落只引用足以支持结论的最短连续原文。`

const groupedReviewPrompt = `
本请求只核对 rules 列出的规则。每条规则必须且只能返回一项。资料不足时返回 manual，说明待核的材料、字段或关系，仍须保留该项。严禁输出其他规则。
每项给出具体结论和关键理由。
evidence 最多 4 条。` + reviewEvidenceQuotePrompt + `跨材料一致或矛盾的 comparisons 始终附双方原文短句。避免重复引用同一原文。
已知不同出处时分别保留。资料不足时指出待补的原文或字段。以完整 JSON 结束。`

const longReviewTextBytes = 16 << 10

type groupProgress func(label string, done, total int) error

type groupedAssessment func(context.Context, ruleGroup, []Rule) ([]Result, error)

// isLongReviewText 用途 识别正文较长、需要控制单次审核范围的材料。
// 参数 doc 为已经解析的原件。
// 返回值 原文大小达到阈值时为真。
func isLongReviewText(doc Document) bool {
	size := 0
	for _, line := range doc.Lines {
		size += len(line.Text)
		if size >= longReviewTextBytes {
			return true
		}
	}
	return false
}

// groupInitialReview 用途 避免长主材料和旧版 Word 备案表直接发起整份审核。
// 参数 doc 为已经解析的原件。
// 返回值 单件首轮应按规则分组时为真。
func groupInitialReview(doc Document) bool {
	if doc.Kind == form && len(doc.Lines) != 0 && strings.EqualFold(path.Ext(doc.FileName), ".doc") {
		return true
	}
	return (doc.Kind == form || doc.Kind == report) && isLongReviewText(doc)
}

// groupedRouteKey 用途为标识某份材料或某个阶段已经进入分组路径。
// 参数 scope 为已绑定输入和阶段的指纹。
// 返回值 可独立存入检查点的键。
func groupedRouteKey(scope string) (string, error) {
	return fingerprint(checkpointProtocol, "grouped-route", scope)
}

// useGroupedReview 用途 让适合分组的材料直接分组，续跑时沿用已保存的分组路径。
// 参数 ctx、store、scope、planned 为上下文、检查点、阶段指纹和本次预先确定的分组条件。
// 返回值 是否启用分组，及检查点读取错误。
func useGroupedReview(ctx context.Context, store ReviewCheckpoints, scope string, planned bool) (bool, error) {
	if planned || store == nil {
		return planned, nil
	}
	key, err := groupedRouteKey(scope)
	if err != nil {
		return false, err
	}
	_, hit, err := store.Load(ctx, key)
	return hit, err
}

// assessGroups 用途为执行固定规则组并按正式目录合并，只补跑尚无有效结果的规则。
// 参数 ctx、store、scope、stage 为上下文、检查点、阶段指纹和当前阶段。
// 参数 rules、progress、assess 为目标规则、可选进度及分组审核器。
// 返回值 按目录排序的有效规则结果，预算终止后仍保留其余组的检查点结果。
func assessGroups(ctx context.Context, store ReviewCheckpoints, scope, stage string, rules []Rule,
	progress groupProgress, assess groupedAssessment,
) ([]Result, error) {
	if store != nil {
		key, err := groupedRouteKey(scope)
		if err != nil {
			return nil, err
		}
		if err := store.Save(ctx, key, BatchResult{}); err != nil {
			return nil, err
		}
	}
	out := make(map[string]Result, len(catalog))
	var deferred error
	groups := selectedAuditRuleGroups(rules)
	for len(groups) > 0 {
		if err := ctx.Err(); err != nil {
			deferred = err
			break
		}
		group := groups[0]
		groups = groups[1:]
		var items []Result
		var err error
		if stage == ComparingMaterials && progress == nil && group.id == "protection" &&
			len(groups) > 0 && groups[0].id == "assets_data" {
			items, err = assessParallelComparisonPair(ctx, store, scope, [2]ruleGroup{group, groups[0]}, assess)
			groups = groups[1:]
		} else {
			items, err = assessOneGroup(ctx, store, scope, group, len(out), progress, assess)
		}
		putRuleResults(out, items)
		if err != nil && !errors.Is(err, ErrModelBatchBudget) && !recoverableGroupError(err) {
			deferred = err
			break
		}
		deferred = errors.Join(deferred, err)
	}
	return orderedRules(out, catalog), deferred
}

// selectedAuditRuleGroups 用途 为本阶段生成按正式目录排序的待核分组。
// 参数 rules 为待核规则，传 nil 时选取全部规则。
// 返回值 只包含本阶段待核规则的组，沿用对应的取证设置。
func selectedAuditRuleGroups(rules []Rule) []ruleGroup {
	groups := make([]ruleGroup, 0, len(auditRuleGroups))
	for _, group := range auditRuleGroups {
		if rules != nil {
			group.rules = slices.DeleteFunc(slices.Clone(group.rules), func(id string) bool {
				return !slices.ContainsFunc(rules, func(rule Rule) bool { return rule.ID == id })
			})
		}
		if len(group.rules) > 0 {
			groups = append(groups, group)
		}
	}
	return groups
}

// recoverableGroupError 用途为判断当前错误是否允许继续核对独立分组。
// 参数 err 为本组执行错误。
// 返回值 可以继续其他组时为真。
func recoverableGroupError(err error) bool {
	return errors.Is(err, modelOutputLimit) || errors.Is(err, modelInvalid) ||
		errors.Is(err, modelIncomplete) || errors.Is(err, modelTimeout)
}

// assessOneGroup 用途为复用本组的已核验项，并将 JSON 缺项限定到下一次请求。
// 参数 ctx、store、scope、group、done、progress、assess 为任务状态、组配置、先前组完成数和审核器。
// 返回值 本组已核验结果及仍缺项或请求失败的错误。
func assessOneGroup(ctx context.Context, store ReviewCheckpoints, scope string, group ruleGroup, done int,
	progress groupProgress, assess groupedAssessment,
) ([]Result, error) {
	return assessRuleGroup(ctx, store, scope, group, nil, done, progress, assess)
}

// assessRuleGroup 用途 在稳定的规则组检查点中补查当前仍需核验的规则。
// 参数 ctx、store、scope、group、rules 为任务、存储、来源范围、固定分组及本次待审规则。
// 参数 rules 为 nil 时核验固定分组的全部规则。
// 参数 done、progress、assess 为其他组完成数、进度回调及模型审核器。
// 返回值 当前规则的已核验项及执行错误，保留检查点中该组其他已验项。
func assessRuleGroup(ctx context.Context, store ReviewCheckpoints, scope string, group ruleGroup, rules []Rule,
	done int, progress groupProgress, assess groupedAssessment,
) ([]Result, error) {
	key, err := ruleGroupCheckpointKey(scope, group)
	if err != nil {
		return nil, err
	}
	groupRules := group.selectedRules()
	if rules == nil {
		rules = groupRules
	}
	accepted := make(map[string]Result, len(groupRules))
	if store != nil {
		cached, hit, err := store.Load(ctx, key)
		if err != nil {
			return nil, err
		}
		if hit {
			for _, check := range cached.Checks {
				if slices.Contains(group.rules, check.RuleID) {
					putRuleResults(accepted, []Result{check})
				}
			}
		}
	}
	for attempt := range 2 {
		missing := slices.DeleteFunc(slices.Clone(rules), func(r Rule) bool { return accepted[r.ID].RuleID != "" })
		if len(missing) == 0 {
			break
		}
		if progress != nil {
			if err := progress(group.label, done+len(rules)-len(missing), len(catalog)); err != nil {
				return nil, err
			}
		}
		reason := ""
		if attempt != 0 {
			reason = "missing_rules"
		} else if len(missing) != len(rules) {
			reason = "checkpoint"
		}
		items, err := assess(withUsageScope(ctx, key, reason), group, missing)
		putRuleResults(accepted, items)
		if store != nil && !errors.Is(err, context.Canceled) && !errors.Is(err, ErrReviewCheckpoint) {
			verified := orderedRules(accepted, groupRules)
			outcomes := ruleExecutions(groupRules, append(slices.Clone(items), verified...))
			coverage := &Coverage{Status: "partial", RuleExecutions: outcomes}
			if len(verified) == len(groupRules) {
				coverage.Status = "complete"
			}
			checkpoint := BatchResult{Checks: verified, Coverage: coverage}
			if err := store.Save(ctx, key, checkpoint); err != nil {
				return nil, err
			}
		}
		if err != nil {
			return orderedRules(accepted, rules), err
		}
	}
	verified := orderedRules(accepted, rules)
	if len(verified) != len(rules) {
		return verified, modelIncomplete
	}
	return verified, nil
}

// ruleGroupCheckpointKey 用途 统一生成规则组的持久化检查点标识。
// 参数 scope 为材料与阶段指纹，group 为参与本组的规则及取证范围。
// 返回值 稳定的检查点指纹或编码错误。
func ruleGroupCheckpointKey(scope string, group ruleGroup) (string, error) {
	return fingerprint(checkpointProtocol, "rule-results", scope, group.id, group.rules, group.keywords)
}

// selectedRules 用途为从正式目录获取当前组的检查说明。
// 参数 无，规则范围由 group 定义。
// 返回值 保持目录顺序的组内规则。
func (group ruleGroup) selectedRules() []Rule {
	return slices.DeleteFunc(Rules(), func(r Rule) bool { return !slices.Contains(group.rules, r.ID) })
}

// putRuleResults 用途为归并已确认为有效的规则结果。
// 参数 destination、items 为按规则索引的已验结果及本次响应。
// 返回值 无，无效证据标记不会被保存为完成项。
func putRuleResults(destination map[string]Result, items []Result) {
	for _, item := range items {
		if item.Message != invalidEvidenceMessage {
			destination[item.RuleID] = item
		}
	}
}

// putCorrectedRuleResults 用途 合并纠正响应，同时保留已经用原件证实的缺陷和证据。
// 参数 destination、items 为先前通过校验的结果及当前响应中的规则项。
// 返回值 无，后续获得的有效缺陷仍可替换无依据的待核项。
func putCorrectedRuleResults(destination map[string]Result, items []Result) {
	for _, item := range items {
		if item.Message == invalidEvidenceMessage {
			continue
		}
		previous := destination[item.RuleID]
		if hasAuditProof(previous) {
			if !hasAuditProof(item) || previous.Status == "fail" && item.Status != "fail" {
				continue
			}
			if previous.Status == "fail" && item.Status == "fail" {
				item = mergeProvenIssues(previous, item)
			}
		}
		destination[item.RuleID] = item
	}
}

// hasAuditProof 用途 判断结论是否保留通过校验的实质原文或已观察图像。
// 参数 item 为由本轮证据表校验过的规则结论。
// 返回值 存在可引用的原件证据时为真，单纯定位标记不构成证据。
func hasAuditProof(item Result) bool {
	return slices.ContainsFunc(item.Evidence, func(ref Evidence) bool {
		return ref.Kind != "image_location" && strings.TrimSpace(ref.Quote) != ""
	})
}

// orderedRules 用途为按正式规则顺序构造已完成结果。
// 参数 items、rules 为已核验结果与期望目录。
// 返回值 已有结果的稳定序列。
func orderedRules(items map[string]Result, rules []Rule) []Result {
	result := make([]Result, 0, len(rules))
	for _, rule := range rules {
		if item, found := items[rule.ID]; found {
			result = append(result, item)
		}
	}
	return result
}

// validateScopedItems 用途为校验组内每个实际返回的规则，只接受合法、唯一且属于本轮范围的 ID。
// 参数 raw、sources、rules 为模型 JSON、可引用出处和本轮规则。
// 返回值 JSON 中唯一且可独立核对的规则结果，以及影响其余条目的结构错误。
func validateScopedItems(raw []byte, sources []preparedSource, rules []Rule) ([]Result, error) {
	var response struct{ Items *[]json.RawMessage }
	if json.Unmarshal(raw, &response) != nil || response.Items == nil || len(*response.Items) > 2*len(catalog) {
		return nil, modelInvalid
	}
	index := make(map[string]preparedSource, len(sources))
	for _, source := range sources {
		index[source.Prompt.ID] = source
	}
	expected := make(map[string]bool, len(rules))
	for _, rule := range rules {
		expected[rule.ID] = true
	}
	items := make(map[string]Result, len(rules))
	seen := make(map[string]bool, len(rules))
	var validationErr error
	for _, entry := range *response.Items {
		var item aiItem
		decodeErr := json.Unmarshal(entry, &item)
		if expected[item.RuleID] && seen[item.RuleID] {
			delete(items, item.RuleID)
			validationErr = modelInvalid
			continue
		}
		if expected[item.RuleID] {
			seen[item.RuleID] = true
		}
		if decodeErr != nil || !expected[item.RuleID] {
			validationErr = modelInvalid
			continue
		}
		fillGroupShortQuotes(item.Evidence, index)
		for i := range item.Findings {
			fillGroupShortQuotes(item.Findings[i].Evidence, index)
		}
		items[item.RuleID] = verifiedAIItem(item, index)
	}
	return orderedRules(items, rules), validationErr
}

// fillGroupShortQuotes 用途 恢复分组完整短句证据的原件引用。
// 参数 citations 为本项引用，index 为该组已发送的原文。
// 返回值 无，已知短句补入其原文。
func fillGroupShortQuotes(citations []aiCitation, index map[string]preparedSource) {
	for i, citation := range citations {
		source, found := index[citation.SourceID]
		if citation.Quote == "" && found && utf8.RuneCountInString(source.Prompt.Text) <= 240 {
			citations[i].Quote = source.Prompt.Text
		}
	}
}

// groupedSystemPrompt 用途为统一说明本次仅要求规则子集及紧凑 JSON。
// 参数 instructions 为实际阶段和规则的审核说明。
// 返回值 可用于分组请求的系统指令。
func groupedSystemPrompt(instructions string) string {
	return scopeReviewPrompt(instructions) + groupedReviewPrompt
}

// scopeReviewPrompt 用途 为有明确子集的请求移除固定的全规则计数。
// 参数 instructions 为原审核提示，保留其中的判定和证据要求。
// 返回值 按当前请求规则范围解释的提示。
func scopeReviewPrompt(instructions string) string {
	scope := strings.NewReplacer("rules 的 11 项", "rules 列出的检查项", "11 项结论", "本组结论",
		"11 项给出", "rules 所列各项给出")
	return scope.Replace(instructions)
}
