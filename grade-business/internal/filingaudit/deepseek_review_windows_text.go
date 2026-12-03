package filingaudit

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"
)

const windowTextBudget = 22 << 10
const windowSourceBudget = 360
const minRulesForParallelWindowReview = 8

const documentWindowPrompt = `
【本轮仅限原件当前分块】
按 window 的首尾位置核对这个范围内可以独立确认的事实。未看到其他块的任何事实或字段时，不能据此认定原件缺项。
window.tableContext 是同一张表的原件首行，只用于辨认列和上下文。根据实际内容判断它是否为表头。
缺陷的实际填报值和出处仍从本块 sources 核对。不把首行语境当作当前行的填写值。
相邻分块会重复少量位置。使用相同字段和证据记录同一问题。区分本块未涉及与本块实际有关但无法证实的情况。`

type reviewWindow struct {
	Number       int                `json:"number"`
	Total        int                `json:"total"`
	First        string             `json:"first"`
	Last         string             `json:"last"`
	Table        int                `json:"table,omitempty"`
	TableContext []tableContextCell `json:"tableContext,omitempty"`
	grouped      bool
}

type tableContextCell struct {
	Column     int    `json:"column"`
	ColumnSpan int    `json:"columnSpan,omitempty"`
	Text       string `json:"text"`
}

// documentWindowCoverage 将已实际送审的来源摘要关联到同次取得有据结论的规则。
type documentWindowCoverage map[string][]string

type documentWindowCoverageKey struct{}

// withDocumentWindowCoverage 用途 将单件实际审核的原文范围带入补审规划。
// 参数 ctx、coverage 为单件审核上下文和该件独有的覆盖记录。
// 返回值 携带覆盖记录的审核上下文。
func withDocumentWindowCoverage(ctx context.Context, coverage documentWindowCoverage) context.Context {
	return context.WithValue(ctx, documentWindowCoverageKey{}, coverage)
}

// recordDocumentWindowCoverage 用途 记录本次实际送审且取得原文证据的规则范围。
// 参数 ctx、sources、checks 为当前单件、实际输入来源和通过核验的结果。
// 返回值 无。
func recordDocumentWindowCoverage(ctx context.Context, sources []preparedSource, checks []Result) {
	coverage, _ := ctx.Value(documentWindowCoverageKey{}).(documentWindowCoverage)
	coverage.record(sources, checks)
}

// record 用途 登记有实质依据的结论，待核或无有效出处的规则继续留给后续分段。
// 参数 sources、checks 为该次实际送审的出处和校验后的结论。
// 返回值 无。
func (coverage documentWindowCoverage) record(sources []preparedSource, checks []Result) {
	if coverage == nil {
		return
	}
	var checked []string
	for _, check := range checks {
		if (check.Status == "pass" || check.Status == "fail" || check.Status == "not_applicable") &&
			slices.ContainsFunc(check.Evidence, func(ref Evidence) bool {
				return ref.Kind == "" && strings.TrimSpace(ref.Quote) != ""
			}) {
			checked = append(checked, check.RuleID)
		}
	}
	if len(checked) == 0 {
		return
	}
	if len(sources) == 0 {
		return
	}
	locations := make(map[string]int)
	for _, line := range sources[0].OriginalText {
		locations[line.Location]++
	}
	for _, source := range sources {
		key := source.windowCoverageKey()
		if key == "" || locations[source.Ref.Location] != 1 {
			continue
		}
		var added []string
		for _, id := range checked {
			if (source.Prompt.RuleID == "" || source.Prompt.RuleID == id) && !slices.Contains(coverage[key], id) {
				added = append(added, id)
			}
		}
		if len(added) != 0 {
			coverage[key] = slices.Concat(coverage[key], added)
		}
	}
}

// windowCoverageKey 用途 按真实材料、位置、文本及结构识别同一可引用片段。
// 参数 无，source 为实际发送的原文依据。
// 返回值 可持久化的摘要，图片或无法定位的来源返回空。
func (source preparedSource) windowCoverageKey() string {
	if source.Ref.Kind != "" || source.Ref.Location == "" {
		return ""
	}
	key, _ := fingerprint(source.Ref.AttachmentID, source.Ref.FileName, source.Ref.ScopeID,
		source.Ref.Location, source.Prompt.Text, source.Prompt.Structure, source.Prompt.Matrix, source.Prompt.RuleID)
	return key
}

// uncoveredWindowRules 用途 按已验证的送审记录保留分段内仍需核对的规则。
// 参数 coverage、sources、rules 为已审摘要、本分段来源和完整规则目录。
// 返回值 尚未完整覆盖的规则，保持原目录顺序。
func uncoveredWindowRules(coverage documentWindowCoverage, sources []preparedSource, rules []Rule) []Rule {
	if len(coverage) == 0 {
		return rules
	}
	known := make(map[string]bool, len(rules))
	for _, checked := range coverage {
		for _, id := range checked {
			known[id] = true
		}
	}
	for _, source := range sources {
		checked := coverage[source.windowCoverageKey()]
		for _, id := range windowSourceRules(source.Prompt, rules) {
			if !slices.Contains(checked, id) {
				delete(known, id)
			}
		}
	}
	return slices.DeleteFunc(slices.Clone(rules), func(rule Rule) bool { return known[rule.ID] })
}

// windowSourceRules 用途 复用证据和规则组的关联识别原文可能涉及的规则。
// 参数 source、rules 为分段来源与当前材料规则目录。
// 返回值 来源适用的规则 ID，归属不明时保留全量核对。
func windowSourceRules(source promptSource, rules []Rule) []string {
	switch {
	case source.RuleID != "":
		return []string{source.RuleID}
	case source.Matrix != nil:
		return []string{"protection_level"}
	case source.BusinessSection != "" && (source.Structure == nil || source.Structure.Table == 0):
		text := comparable(source.Text)
		var matching []string
		for _, rule := range rules {
			if businessWindowRuleMatches(text, rule.ID) {
				matching = append(matching, rule.ID)
			}
		}
		return matching
	}
	// 普通段落和表格单元格的关键词无法排除其他业务含义。
	matching := make([]string, 0, len(rules))
	for _, rule := range rules {
		matching = append(matching, rule.ID)
	}
	return matching
}

// businessWindowRuleMatches 用途 为业务正文保留其明确涉及的其他审核规则。
// 参数 text 为去除版式差异的原文，ruleID 为当前审核规则。
// 返回值 原文包含本规则适用线索时为真。
func businessWindowRuleMatches(text, ruleID string) bool {
	switch ruleID {
	case "business_description", "assets", "carried_data":
		// 业务正文也可能提供系统互联、实际资产和业务数据处理的原文。
		return true
	case "protection_level":
		return containsOne(text, labels["level"]) || degreePhrase.MatchString(text) ||
			containsOne(text, []string{"保护级别", "最终等级", "定级为", "等保等级", "等保级别"})
	case "responsible_person":
		if containsOne(text, []string{"安全责任人", "安全负责人"}) {
			return true
		}
	case "responsible_entity":
		if containsOne(text, []string{"建设单位", "运维单位", "安全保护义务"}) {
			return true
		}
	case "filing_certificate":
		return containsOne(text, labels["cloud"]) || containsOne(text, labels["bigdata"]) ||
			containsOne(text, []string{"备案证明", "备案凭证"})
	}
	return containsOne(text, followupRuleKeywords(ruleID, nil))
}

// reviewDocumentWindows 用途 为有界摘录裁剪过的原件补查各分块，保留前序单件审核及续审语义。
// 参数 ctx、files、unit、progress、batch、store 分别为批次、已审原件、名录、进度、覆盖和检查点。
// 返回值 必须由任务处理的超时、租约或存储错误，其他分块漏审单独记录。
func (d *DeepSeek) reviewDocumentWindows(ctx context.Context, files []reviewedDocument, unit Unit,
	progress BatchProgress, batch *BatchResult, store ReviewCheckpoints,
) error {
	for index := range files {
		file := &files[index]
		if len(file.checks) == 0 {
			continue
		}
		_, truncated := prepareAISources(file.doc)
		long := (file.doc.Kind == form || file.doc.Kind == report) && isLongReviewText(file.doc)
		if !truncated && !long {
			continue
		}
		if err := d.reviewFileWindows(ctx, file, index, unit, progress, batch, store); err != nil {
			return err
		}
	}
	return nil
}

// reviewFileWindows 用途 按原件顺序处理有界分块，追加经独立校验的缺陷和待核问题。
// 参数 ctx、file、index、unit、progress、batch、store 为批次及当前原件的状态和存储。
// 返回值 导致当前批次中断的错误。
func (d *DeepSeek) reviewFileWindows(ctx context.Context, file *reviewedDocument, index int, unit Unit,
	progress BatchProgress, batch *BatchResult, store ReviewCheckpoints,
) error {
	file.doc = suppressIndustryRemarkForModel(file.doc)
	coverage := maps.Clone(file.windowCoverage)
	if coverage == nil {
		coverage = make(documentWindowCoverage)
	}
	masked := maskedLineTexts(file.doc.Lines)
	textBudget := windowTextBudget
	if file.doc.Kind == form {
		textBudget = groupedSourceTextBudget
	}
	windows := documentWindows(file.doc.Lines, masked, textBudget)
	firstTableRows := documentFirstTableRows(file.doc.Lines, masked)
	if batch.Coverage == nil {
		batch.Coverage = &Coverage{Status: "complete"}
	}
	var timeout error
	for i, lines := range windows {
		meta := reviewWindow{Number: i + 1, Total: len(windows), First: lines[0].Location, Last: lines[len(lines)-1].Location}
		if loc := lines[0].Structure; loc != nil && loc.Row > 1 && len(firstTableRows[loc.Table]) != 0 {
			meta.Table, meta.TableContext = loc.Table, firstTableRows[loc.Table]
		}
		states := batch.Materials
		state := &states[index]
		state.ActiveGroup = "原文分段 " + strconv.Itoa(meta.Number) + "/" + strconv.Itoa(meta.Total)
		if err := progress(ReviewingMaterials, states, len(states)); err != nil {
			return err
		}
		review, truncated, err := d.assessDocumentWindow(ctx, file.doc, lines, meta, unit, store, coverage)
		file.checks = mergeWindowFindings(file.checks, review.Checks)
		if err == nil {
			file.includeIndustry(review.IndustryType)
		}
		location := meta.First
		if meta.Last != meta.First {
			location += " 至 " + meta.Last
		}
		if err != nil || truncated {
			batch.Coverage.Add(file.doc, location, "该原文分段未完成模型核验")
		}
		if ctx.Err() != nil {
			if i+1 < len(windows) {
				batch.Coverage.Add(file.doc, windows[i+1][0].Location, "后续原文分段尚未送审")
			}
			return ctx.Err()
		}
		if IsReviewTimeout(err) {
			timeout = err
			continue
		}
		var failure modelFailure
		if err != nil && !errors.As(err, &failure) && !errors.Is(err, ErrNoEvidence) {
			return err
		}
	}
	previous := batch.Materials[index]
	outcome := materialOutcome(file.doc, file.checks, nil)
	outcome.CompletedRules, outcome.TotalRules = previous.CompletedRules, previous.TotalRules
	batch.Materials[index] = outcome
	return timeout
}

// assessDocumentWindow 用途 在原有全局请求并发、租约和输出重试约束下审核一块原文。
// 参数 ctx、file、lines、meta、unit、store、coverage 为任务、原件、分块范围、名录、检查点和已审原文。
// 返回值 已核验分块结论和行业、分块输入是否仍被裁剪及执行错误。
func (d *DeepSeek) assessDocumentWindow(ctx context.Context, file Document, lines []Line, meta reviewWindow,
	unit Unit, store ReviewCheckpoints, coverage documentWindowCoverage,
) (BatchResult, bool, error) {
	part := Document{AttachmentID: file.AttachmentID, FileName: file.FileName,
		Kind: file.Kind, ScopeID: file.ScopeID, Lines: lines}
	sources, truncated := prepareAISources(part)
	numbers := documentPlatformNumbers(file)
	maskProofSourceNumbers(sources, numbers)
	meta.First = maskKnownPlatformNumbers(meta.First, numbers)
	meta.Last = maskKnownPlatformNumbers(meta.Last, numbers)
	for index := range sources {
		// 只向模型发送当前分块，服务端仍用同一原件的完整正文复核实际字段。
		sources[index].OriginalText = file.Lines
	}
	if len(sources) == 0 {
		return BatchResult{}, truncated, ErrNoEvidence
	}
	fullRules := documentRules(file.Kind)
	rules := fullRules
	// 表格续块的首行只作为不可引用的语境，没有已经送审的定位证明时完整补审。
	if !truncated && len(meta.TableContext) == 0 {
		rules = uncoveredWindowRules(coverage, sources, rules)
	}
	if len(rules) == 0 {
		return BatchResult{}, false, nil
	}
	wire, err := d.requestBodyWithWindow(sources, unit, file.Kind, true, &meta, rules)
	if err != nil {
		return BatchResult{}, truncated, err
	}
	if len(wire) > 240<<10 {
		return BatchResult{}, true, nil
	}
	key, err := materialFingerprint(file.ScopeID, checkpointProtocol, "document-window",
		file.AttachmentID, file.FileName, unit, wire)
	if err != nil {
		return BatchResult{}, truncated, err
	}
	if store != nil {
		cached, hit, err := store.Load(ctx, key)
		if err != nil || hit && reusableRuleChecks(cached.Checks, rules) {
			if err == nil {
				coverage.record(sources, cached.Checks)
			}
			return cached, truncated, err
		}
	}
	store = serializeReviewCheckpoints(store)
	scope, grouped, err := d.windowGroupRoute(ctx, file, unit, meta, sources, fullRules, rules, wire, store)
	if err != nil {
		return BatchResult{}, truncated, err
	}
	var review BatchResult
	if grouped {
		groupWindow := meta
		groupWindow.grouped = true
		review, err = d.reviewWindowRuleGroups(ctx, scope, fullRules, rules, store,
			func(callCtx context.Context, pending []Rule, wideFirstRequest bool) ([]Result, error) {
				request, err := d.requestBodyWithWindow(sources, unit, file.Kind, true, &groupWindow, pending)
				if err != nil {
					return nil, err
				}
				// 适度增加首发余量不改变原文窗以及分组检查点所用的请求指纹。
				if wideFirstRequest {
					budget := windowGroupOutputBudget(file.Kind, pending)
					request, err = d.expandDefaultDocumentOutputBudget(request, file.Kind, budget)
					if err != nil {
						return nil, err
					}
				}
				return d.completeScopedReview(callCtx, ReviewingMaterials, request, sources, pending, store)
			})
	} else {
		review, err = d.requestDocumentWindow(ctx, wire, sources, rules, store)
	}
	if err == nil || grouped {
		coverage.record(sources, review.Checks)
	}
	if err == nil && store != nil && reusableRuleChecks(review.Checks, rules) {
		err = store.Save(ctx, key, review)
	}
	return review, truncated || !reusableRuleChecks(review.Checks, rules), err
}

// requestDocumentWindow 用途 按原输出额度和校验方式审核规则量较小的单个原文窗口。
// 参数 ctx、wire、sources、rules、store 为任务、窗口请求、原文依据、当前规则及检查点。
// 返回值 已核验的结论和行业，或模型执行错误。
func (d *DeepSeek) requestDocumentWindow(ctx context.Context, wire []byte, sources []preparedSource,
	rules []Rule, store ReviewCheckpoints,
) (BatchResult, error) {
	var review BatchResult
	err := d.runConversationRequest(ctx, ReviewingMaterials, wire, store, func(raw []byte) (bool, error) {
		var err error
		review.Checks, err = validateScopedItems(raw, sources, rules)
		if err == nil && len(review.Checks) == len(rules) && slices.ContainsFunc(rules, func(rule Rule) bool {
			return rule.ID == UnitInformationRuleID
		}) {
			review.IndustryType = verifiedFilingIndustry(raw, sources)
		}
		return len(review.Checks) != len(rules), err
	})
	return review, err
}

// windowGroupRoute 用途 为较宽的原文窗口选择分组，续领时保持相同分组检查点。
// 参数 ctx、file、unit、meta、sources 为任务、材料、名录、原文位置和本次证据。
// 参数 fullRules、rules、wire、store 为完整和待审规则、当前请求及检查点。
// 返回值 稳定分组范围、是否按组审核以及可能的编码或存储错误。
func (d *DeepSeek) windowGroupRoute(ctx context.Context, file Document, unit Unit, meta reviewWindow,
	sources []preparedSource, fullRules, rules []Rule, wire []byte, store ReviewCheckpoints,
) (string, bool, error) {
	planned := len(rules) >= minRulesForParallelWindowReview
	if file.Kind != form && file.Kind != report || !planned && store == nil {
		return "", false, nil
	}
	if len(rules) != len(fullRules) {
		var err error
		wire, err = d.requestBodyWithWindow(sources, unit, file.Kind, true, &meta, fullRules)
		if err != nil {
			return "", false, err
		}
	}
	scope, err := materialFingerprint(file.ScopeID, checkpointProtocol, "document-window-groups",
		file.AttachmentID, file.FileName, unit, wire)
	if err != nil {
		return "", false, err
	}
	grouped, err := useGroupedReview(ctx, store, scope, planned)
	return scope, grouped, err
}

// reviewWindowRuleGroups 用途 将待审规则分两组并行核验，同一组的完成条目单独保存。
// 参数 ctx、scope、fullRules、rules、store 为任务、窗口指纹、完整目录、待审规则及存储。
// 参数 assess 接收任务、仍需核验的规则及当前请求是否为宽窗口整组首发。
// 返回值 按目录顺序合并的窗口结论和行业，以及未完成的执行错误。
func (d *DeepSeek) reviewWindowRuleGroups(ctx context.Context, scope string, fullRules, rules []Rule,
	store ReviewCheckpoints, assess func(context.Context, []Rule, bool) ([]Result, error),
) (BatchResult, error) {
	if store != nil {
		key, err := groupedRouteKey(scope)
		if err != nil {
			return BatchResult{}, err
		}
		if err := store.Save(ctx, key, BatchResult{}); err != nil {
			return BatchResult{}, err
		}
	}
	ctx, cancel := context.WithCancelCause(withDocumentWindowCoverage(ctx, nil))
	defer cancel(nil)
	middle := (len(fullRules) + 1) / 2
	halves := [2][]Rule{fullRules[:middle], fullRules[middle:]}
	type outcome struct {
		checks []Result
		err    error
	}
	var results [2]outcome
	var workers sync.WaitGroup
	wide := len(rules) >= minRulesForParallelWindowReview
	for index, half := range halves {
		group := ruleGroup{id: "document-window"}
		for _, rule := range half {
			group.rules = append(group.rules, rule.ID)
		}
		pending := slices.DeleteFunc(slices.Clone(rules), func(rule Rule) bool {
			return !slices.Contains(group.rules, rule.ID)
		})
		if len(pending) == 0 {
			continue
		}
		workers.Go(func() {
			checks, err := assessRuleGroup(ctx, store, scope, group, pending, 0, nil,
				func(callCtx context.Context, _ ruleGroup, missing []Rule) ([]Result, error) {
					return assess(callCtx, missing, wide && len(missing) == len(pending))
				})
			results[index] = outcome{checks, err}
			if err != nil && !recoverableGroupError(err) {
				cancel(err)
			}
		})
	}
	workers.Wait()
	review := BatchResult{Checks: slices.Concat(results[0].checks, results[1].checks)}
	for index := range review.Checks {
		if industry := review.Checks[index].Industry; industry != nil {
			review.IndustryType = industry.Label
			review.Checks[index].Industry = nil
		}
	}
	if cause := context.Cause(ctx); cause != nil {
		return review, cause
	}
	return review, errors.Join(results[0].err, results[1].err)
}

// documentFirstTableRows 用途 提取续接大表所需的原件首行和物理列序。
// 参数 original、masked 分别为原件各段及其同序脱敏文本。
// 返回值 按表编号组织的有界首行语境，不作为可引用的核验来源。
func documentFirstTableRows(original []Line, masked []string) map[int][]tableContextCell {
	const maxContextEntries = 16
	const maxContextRunes = 120
	result := make(map[int][]tableContextCell)
	for i, line := range original {
		loc := line.Structure
		if text := masked[i]; text != "" && loc != nil && loc.Table > 0 && loc.Row == 1 &&
			loc.Column > 0 && len(result[loc.Table]) < maxContextEntries {
			result[loc.Table] = append(result[loc.Table], tableContextCell{
				Column: loc.Column, ColumnSpan: loc.ColumnSpan, Text: findingText(text, maxContextRunes),
			})
		}
	}
	return result
}

// documentWindows 用途 按实际原件顺序拆分有界段落，保留原有结构和相邻上下文。
// 参数 original、masked 为原件各段及其同序脱敏文本，textBudget 为块内文字字节上限。
// 返回值 每块都不会超出常规模型的文字和引用条数上限。
func documentWindows(original []Line, masked []string, textBudget int) [][]Line {
	const maxSourceRunes = 1000
	var lines []Line
	for i, text := range masked {
		line := original[i]
		if text == "" && line.Matrix == nil && (line.Structure == nil || len(line.Structure.Symbols) == 0) {
			continue
		}
		runes := []rune(text)
		for len(runes) > maxSourceRunes {
			line.Text = string(runes[:maxSourceRunes])
			lines = append(lines, line)
			runes = runes[maxSourceRunes:]
		}
		line.Text = string(runes)
		lines = append(lines, line)
	}
	var windows [][]Line
	for start := 0; start < len(lines); {
		end := windowEnd(lines, start, textBudget)
		windows = append(windows, lines[start:end])
		if end == len(lines) {
			break
		}
		previous, next := lines[end-1].Structure, lines[end].Structure
		if end-start > 2 && previous == nil && next == nil {
			// 相邻普通段落重叠一条，保留截断边缘的字段语境。
			end--
		}
		start = end
	}
	return windows
}

// windowEnd 用途 优先将同一章中的完整表格放入一块，超限则按完整行拆分。
// 参数 lines 为已清理的原件正文，start 为本块起始位置，textBudget 为块内文字字节上限。
// 返回值 至少消费一条正文的独占结束位置。
func windowEnd(lines []Line, start int, textBudget int) int {
	end, size := start, 0
	for end < len(lines) && end-start < windowSourceBudget {
		groupEnd, bytes := tableRun(lines, end, false)
		if groupEnd-end > windowSourceBudget || bytes > textBudget {
			groupEnd, bytes = tableRun(lines, end, true)
		}
		if groupEnd-end > windowSourceBudget || bytes > textBudget {
			groupEnd, bytes = end+1, len(lines[end].Text)
		}
		if groupEnd-start > windowSourceBudget || size+bytes > textBudget {
			break
		}
		first, next := lines[start].Structure, lines[end].Structure
		if end > start && first != nil && next != nil && first.Section != next.Section &&
			(first.Table == 0 || first.Table != next.Table) {
			break
		}
		end, size = groupEnd, size+bytes
	}
	return max(end, start+1)
}

// tableRun 用途 返回当前位置相邻的同表或同行文字范围。
// 参数 lines、start 为正文和本组起点，oneRow 表示仅取相同物理行。
// 返回值 此组的结束位置和文字字节数。
func tableRun(lines []Line, start int, oneRow bool) (int, int) {
	loc := lines[start].Structure
	end, size := start+1, len(lines[start].Text)
	for end < len(lines) && loc != nil && loc.Table > 0 &&
		end-start <= windowSourceBudget && size <= windowTextBudget {
		next := lines[end].Structure
		if next == nil || next.Table != loc.Table || oneRow && next.Row != loc.Row {
			break
		}
		size += len(lines[end].Text)
		end++
	}
	return end, size
}

// mergeWindowFindings 用途 将各块中独立证明的缺陷并入正式单件结果。
// 参数 existing、window 分别为已有完整单件结论和当前局部核验结论。
// 返回值 保持正式规则顺序，不用局部通过覆盖其他原件范围。
func mergeWindowFindings(existing, window []Result) []Result {
	merged := slices.Clone(existing)
	for _, check := range window {
		index := slices.IndexFunc(merged, func(item Result) bool { return item.RuleID == check.RuleID })
		if index < 0 {
			merged = append(merged, check)
			continue
		}
		current := &merged[index]
		current.findings = mergeReviewFindings(current.findings, check.findings)
		if check.Status == "fail" && len(check.Evidence) != 0 {
			if current.Status != "fail" {
				*current = mergeProvenIssues(check, *current)
			} else {
				*current = mergeProvenIssues(*current, check)
			}
		}
	}
	return merged
}

// preserveIndividualFindings 用途 将逐件中可复查的详情合并到现有终审规则结果。
// 参数 results、files 为已核验终审项和逐件审核上下文。
// 返回值 无，所有详情继续受最终等级比对与其他证据门禁约束。
func preserveIndividualFindings(results []Result, files []reviewedDocument) {
	for index := range results {
		check := &results[index]
		for _, file := range files {
			for _, previous := range file.checks {
				if previous.RuleID == check.RuleID {
					check.findings = mergeReviewFindings(check.findings, previous.findings)
				}
			}
		}
		clearResolvedDatePending(check)
		if check.Status == "pass" && slices.ContainsFunc(check.findings, func(finding reviewFinding) bool {
			return finding.Kind == "pending" || finding.Kind == "compare"
		}) {
			check.Status = "manual"
			check.Message = strings.TrimSpace("原件内有独立事项需继续核实。\n" + check.Message)
		}
	}
}
