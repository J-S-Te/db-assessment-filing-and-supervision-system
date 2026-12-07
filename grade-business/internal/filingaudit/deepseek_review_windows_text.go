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
const windowCoverageVersion = "verified-source-v2"

const documentWindowPrompt = `
【本轮仅限原件当前分块】
按 window 的首尾位置核对这个范围内可以独立确认的事实。未看到其他块的任何事实或字段时，不能据此认定原件缺项。
window.tableContext 是同一张表的原件首行，只用于辨认列和上下文。根据实际内容判断它是否为表头。
缺陷的实际填报值和出处仍从本块 sources 核对。不把首行语境当作当前行的填写值。
相邻分块会重复少量位置。使用相同字段和证据记录同一问题。区分本块未涉及与本块实际有关但无法证实的情况。`

type reviewWindow struct {
	Number                int                        `json:"number"`
	Total                 int                        `json:"total"`
	First                 string                     `json:"first"`
	Last                  string                     `json:"last"`
	Table                 int                        `json:"table,omitempty"`
	TableContext          []tableContextCell         `json:"tableContext,omitempty"`
	MergedTableContext    []windowMergedTableContext `json:"mergedTableContext,omitempty"`
	MissingTableRelations int                        `json:"missingTableRelations,omitempty"`
	grouped               bool
}

type tableContextCell struct {
	Column     int    `json:"column"`
	ColumnSpan int    `json:"columnSpan,omitempty"`
	Text       string `json:"text"`
}

// documentWindowCoverage 将已实际送审的来源摘要关联到同次取得有据结论的规则。
type documentWindowCoverage map[string][]string

type documentWindowCoverageKey struct{}
type documentWindowSnapshotKey struct{}

// windowDocumentSnapshot 用途 使用完整原件及解析结构绑定分段结论的实际验证上下文。
// 参数 ctx、doc 为当前材料上下文和包含原文定位的原件。
// 返回值 当前原件摘要及编码错误。
func windowDocumentSnapshot(ctx context.Context, doc Document) (string, error) {
	if snapshot, _ := ctx.Value(documentWindowSnapshotKey{}).(string); snapshot != "" {
		return snapshot, nil
	}
	return fingerprint(doc)
}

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

// record 用途 登记有实质依据的原文位置，已发送但未获证的片段继续留给后续分段。
// 参数 sources、checks 为该次实际送审的出处和校验后的结论。
// 返回值 无。
func (coverage documentWindowCoverage) record(sources []preparedSource, checks []Result) {
	if coverage == nil {
		return
	}
	checked := make(map[materialKey]map[string][]Result)
	for _, check := range checks {
		if check.Status != "pass" && check.Status != "fail" && check.Status != "not_applicable" {
			continue
		}
		for _, ref := range check.Evidence {
			if ref.Kind != "" || strings.TrimSpace(ref.Quote) == "" {
				continue
			}
			key := ref.materialKey()
			if checked[key] == nil {
				checked[key] = make(map[string][]Result)
			}
			checked[key][ref.Location] = append(checked[key][ref.Location], check)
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
		for _, check := range checked[source.Ref.materialKey()][source.Ref.Location] {
			id := check.RuleID
			if id == "business_description" && source.subsystemCell &&
				!slices.ContainsFunc(check.findings, func(finding reviewFinding) bool {
					return finding.Source == subsystemRowReviewSource &&
						slices.ContainsFunc(finding.Evidence, func(ref Evidence) bool {
							return comparisonSourceContains(ref)(source)
						})
				}) {
				continue
			}
			if (source.Prompt.RuleID == "" || source.Prompt.RuleID == id) &&
				!slices.Contains(coverage[key], id) && !slices.Contains(added, id) &&
				slices.ContainsFunc(check.Evidence, func(ref Evidence) bool {
					return comparisonSourceContains(ref)(source)
				}) {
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
	key, _ := fingerprint(windowCoverageVersion, source.Ref.AttachmentID, source.Ref.FileName, source.Ref.ScopeID,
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

// needsDocumentWindowReview 用途 识别需要通过分段核对的可读主材料。
// 参数 doc 为当前批次已经解析的原件。
// 返回值 原文需要分段且具有可审核文字时为真。
func needsDocumentWindowReview(doc Document) bool {
	if doc.Kind != form && doc.Kind != report || filingFormIsEmptyTemplate(doc) {
		return false
	}
	sources, truncated := prepareAISources(doc)
	return len(sources) != 0 && (truncated || isLongReviewText(doc))
}

// reviewDocumentWindows 用途 为长材料补齐尚未覆盖的原文，即使首轮没有返回有效结果。
// 参数 ctx、files、docs、unit 为任务、逐件结果、同序原件及名录，progress、batch、store 用于进度和续审。
// 返回值 必须由任务处理的超时、租约或存储错误，其他分块漏审单独记录。
func (d *DeepSeek) reviewDocumentWindows(ctx context.Context, files []reviewedDocument, docs []Document, unit Unit,
	progress BatchProgress, batch *BatchResult, store ReviewCheckpoints,
) error {
	for index := range files {
		file := &files[index]
		candidate := *file
		if candidate.doc.Kind == "" {
			candidate.doc = docs[index]
		}
		if !needsDocumentWindowReview(candidate.doc) {
			continue
		}
		err := d.reviewFileWindows(ctx, &candidate, index, unit, progress, batch, store)
		if file.doc.Kind != "" || len(candidate.checks) != 0 {
			*file = candidate
		}
		if err != nil {
			if canNarrowModelRequest(err) && !IsReviewTimeout(err) {
				batch.recoverableGap = errors.Join(batch.recoverableGap, err)
				continue
			}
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
	ctx = withAuditTraceMaterial(ctx, file.doc)
	snapshot, err := windowDocumentSnapshot(ctx, file.doc)
	if err != nil {
		return err
	}
	ctx = context.WithValue(ctx, documentWindowSnapshotKey{}, snapshot)
	coverage := maps.Clone(file.windowCoverage)
	if coverage == nil {
		coverage = make(documentWindowCoverage)
	}
	masked := maskedLineTexts(file.doc.Lines)
	if d.config.TrialWindowRelationships {
		ctx = withWindowTableLinks(ctx, file.doc, masked)
	}
	textBudget := windowTextBudget
	if file.doc.Kind == form {
		textBudget = groupedSourceTextBudget
	}
	windows := documentWindows(file.doc.Lines, masked, textBudget)
	firstTableRows := documentFirstTableRows(file.doc.Lines, masked)
	if batch.Coverage == nil {
		batch.Coverage = &Coverage{Status: "complete"}
	}
	next := 0
	defer func() {
		d.recordUnsentDocumentWindows(ctx, file.doc, unit, batch, windows, next, firstTableRows, coverage)
	}()
	var incomplete error
	for i, lines := range windows {
		meta := documentWindowMetadata(lines, i, len(windows), firstTableRows)
		states := batch.Materials
		state := &states[index]
		state.ActiveGroup = "原文分段 " + strconv.Itoa(meta.Number) + "/" + strconv.Itoa(meta.Total)
		if err := progress(ReviewingMaterials, states, len(states)); err != nil {
			return err
		}
		review, truncated, err := d.assessDocumentWindow(ctx, file.doc, lines, meta, unit, store, coverage)
		batch.WindowLedger = append(batch.WindowLedger, review.WindowLedger...)
		next = i + 1
		file.checks = mergeWindowFindings(file.checks, review.Checks)
		if err == nil {
			file.includeIndustry(review.IndustryType)
		}
		location := meta.First
		if meta.Last != meta.First {
			location += " 至 " + meta.Last
		}
		missingDuty := recordWindowDutyGaps(batch.Coverage, review.WindowLedger)
		if slices.ContainsFunc(review.WindowLedger, func(window WindowReviewCoverage) bool {
			return window.MissingTableRelations != 0
		}) {
			batch.Coverage.AddKind(GapKindVisualUnverified, file.doc, location, "该原文分段的合并单元格关系无法完整核验")
		} else if !missingDuty && (err != nil || truncated) {
			batch.Coverage.AddKind(GapKindModelIncomplete, file.doc, location, "该原文分段未完成模型核验")
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if IsReviewTimeout(err) {
			incomplete = errors.Join(incomplete, err)
			continue
		}
		if canNarrowModelRequest(err) {
			incomplete = errors.Join(incomplete, err)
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
	return incomplete
}

// documentWindowMetadata 用途 按窗口原有首尾定位和续表关系建立请求元数据。
// 参数 lines、index、total、firstTableRows 为窗口原文、序号、总数及已读取表头。
// 返回值 本窗口的脱敏前定位、表头和序号。
func documentWindowMetadata(lines []Line, index, total int, firstTableRows map[int][]tableContextCell) reviewWindow {
	meta := reviewWindow{Number: index + 1, Total: total, First: lines[0].Location, Last: lines[len(lines)-1].Location}
	if loc := lines[0].Structure; loc != nil && loc.Row > 1 {
		if header := firstTableRows[loc.Table]; len(header) != 0 {
			meta.Table, meta.TableContext = loc.Table, header
		}
	}
	return meta
}

// recordUnsentDocumentWindows 用途 保留被进度、取消或存储中断的后续窗口应审范围。
// 参数 ctx、file、unit、batch 为任务、原件、名录和批次，windows、next、headers、coverage 为既有窗口划分、待发序号、表头和已审范围。
// 返回值 无。无法登记的范围仍按原位置记录技术缺口。
func (d *DeepSeek) recordUnsentDocumentWindows(ctx context.Context, file Document, unit Unit, batch *BatchResult,
	windows [][]Line, next int, headers map[int][]tableContextCell, coverage documentWindowCoverage,
) {
	if next >= len(windows) {
		return
	}
	first := len(batch.WindowLedger)
	for index := next; index < len(windows); index++ {
		lines := windows[index]
		meta := documentWindowMetadata(lines, index, len(windows), headers)
		plan, err := d.planDocumentWindow(ctx, file, lines, meta, unit, coverage)
		if err == nil {
			batch.WindowLedger = append(batch.WindowLedger, plan.tracker.receipts(nil)...)
		}
	}
	if !recordWindowDutyGaps(batch.Coverage, batch.WindowLedger[first:]) && len(batch.WindowLedger) == first {
		batch.Coverage.AddKind(GapKindModelIncomplete, file, windows[next][0].Location, "后续原文分段尚未送审")
	}
}

// assessDocumentWindow 用途 在原有全局请求并发、租约和输出重试约束下审核一块原文。
// 参数 ctx、file、lines、meta、unit、store、coverage 为任务、原件、分块范围、名录、检查点和已审原文。
// 返回值 已核验分块结论和行业、分块输入是否仍被裁剪及执行错误。
func (d *DeepSeek) assessDocumentWindow(ctx context.Context, file Document, lines []Line, meta reviewWindow,
	unit Unit, store ReviewCheckpoints, coverage documentWindowCoverage,
) (review BatchResult, incomplete bool, err error) {
	plan, err := d.planDocumentWindow(ctx, file, lines, meta, unit, coverage)
	if err != nil {
		return BatchResult{}, false, err
	}
	defer func() {
		review.WindowLedger = plan.tracker.receipts(nil)
	}()
	if len(plan.sources) == 0 {
		return BatchResult{}, true, ErrNoEvidence
	}
	if len(plan.rules) == 0 {
		return BatchResult{}, false, nil
	}
	wire, err := d.requestBodyWithWindowPlan(plan, unit, file.Kind, plan.meta, plan.rules)
	if err != nil {
		return BatchResult{}, plan.tracker.truncated, err
	}
	if len(wire) > 240<<10 {
		return BatchResult{}, true, nil
	}
	review, err = d.runPreparedDocumentWindow(ctx, file, unit, store, plan, wire)
	if coverage != nil {
		coverage.record(plan.sources, plan.tracker.verifiedRuleCoverage(review.Checks))
	}
	return review, !plan.tracker.complete() || !reusableRuleChecks(review.Checks, plan.rules), err
}

type documentWindowPlan struct {
	meta             reviewWindow
	sources          []preparedSource
	fullRules, rules []Rule
	tracker          *windowLedgerTracker
	grades           []windowGradeObligation
}

// planDocumentWindow 用途 生成一次长文分块的原文、共同阅读语境和稳定审核范围。
// 参数 ctx、file、lines、meta、unit、coverage 为任务、原件、分块范围及名录和已审记录。
// 返回值 分块实际输入、应审范围、覆盖记录器及摘要计算错误。
func (d *DeepSeek) planDocumentWindow(ctx context.Context, file Document, lines []Line, meta reviewWindow,
	unit Unit, coverage documentWindowCoverage,
) (documentWindowPlan, error) {
	part := Document{AttachmentID: file.AttachmentID, FileName: file.FileName,
		Kind: file.Kind, ScopeID: file.ScopeID, Lines: lines}
	sources, truncated := prepareAISources(part)
	numbers := documentPlatformNumbers(file)
	maskProofSourceNumbers(sources, numbers)
	meta.First = maskKnownPlatformNumbers(meta.First, numbers)
	meta.Last = maskKnownPlatformNumbers(meta.Last, numbers)
	if d.config.TrialWindowRelationships {
		links, cached := ctx.Value(windowTableLinksKey{}).(windowTableLinks)
		if !cached {
			links = documentWindowTableLinks(file, maskedLineTexts(file.Lines))
		}
		includeWindowTableRelations(&meta, lines, sources, links)
	}
	var subsystemTables map[int]subsystemTableHeader
	if file.Kind == report {
		subsystemTables, _ = subsystemTableRows(file.Lines)
	}
	for index := range sources {
		if cell := sources[index].Prompt.Structure; cell != nil {
			_, sources[index].subsystemCell = subsystemTables[cell.Table]
		}
		// 保持发送范围为当前分块，服务端仍按完整原件核实实际字段。
		sources[index].OriginalText = file.Lines
	}
	sources = d.phase2Sources(sources)
	var grades []windowGradeObligation
	if d.board == nil {
		grades = planWindowGradeObligations(file, sources, truncated)
	}
	fullRules := requestedDocumentRules(ctx, file.Kind)
	// 同窗可核的矩阵有自己的义务，不能由 R14 等其他字段的位置决定是否送审。
	if len(grades) == 0 {
		fullRules = d.filterWindowRules(fullRules, sources)
	}
	rules := fullRules
	if !d.config.ReuseExactWindowWork && !truncated && len(meta.TableContext) == 0 &&
		!meta.hasTableRelationships() && len(sources) != 0 {
		uncovered := uncoveredWindowRules(coverage, sources, rules)
		rules = slices.DeleteFunc(slices.Clone(fullRules), func(rule Rule) bool {
			if len(grades) != 0 && rule.ID == "protection_level" {
				return false
			}
			return !slices.ContainsFunc(uncovered, func(candidate Rule) bool { return rule.ID == candidate.ID })
		})
	}
	snapshot, err := windowDocumentSnapshot(ctx, file)
	if err != nil {
		return documentWindowPlan{}, err
	}
	tracker, err := newWindowLedgerTracker(snapshot, lines, sources, meta, unit, rules, grades, truncated)
	if err != nil {
		return documentWindowPlan{}, err
	}
	tracker.coverage.AttachmentID, tracker.coverage.ScopeID = file.AttachmentID, file.ScopeID
	tracker.coverage.FileName = maskKnownPlatformNumbers(maskPersonalData(file.FileName), numbers)
	tracker.coverage.First, tracker.coverage.Last = maskPersonalData(meta.First), maskPersonalData(meta.Last)
	return documentWindowPlan{meta: meta, sources: sources, fullRules: fullRules, rules: rules, tracker: tracker, grades: grades}, nil
}

// runPreparedDocumentWindow 用途 用原有检查点和同批完全重复执行复用范围一致的窗口结果。
// 参数 ctx、file、unit、store、plan、wire 为审核上下文、原件、单位、检查点、规划和基准请求。
// 返回值 当前窗口结论及错误。耗尽的义务留在既有规则组检查点。
func (d *DeepSeek) runPreparedDocumentWindow(ctx context.Context, file Document, unit Unit,
	store ReviewCheckpoints, plan documentWindowPlan, wire []byte,
) (BatchResult, error) {
	input := []any{checkpointProtocol, "document-window", file.AttachmentID, file.FileName, unit, wire}
	if d.config.ReuseExactWindowWork {
		input = append(input, windowCoverageVersion, plan.tracker.coverage.MaterialDigest)
	}
	if d.config.TrialWindowOutputBudget {
		input = append(input, windowOutputTrialProtocol)
	}
	if plan.meta.hasTableRelationships() {
		input = append(input, windowTableRelationsProtocol)
	}
	key, err := materialFingerprint(file.ScopeID, input...)
	if err != nil {
		return BatchResult{}, err
	}
	if store != nil {
		cached, hit, err := store.Load(ctx, key)
		if err != nil {
			return BatchResult{}, err
		}
		if hit && reusableRuleChecks(cached.Checks, plan.rules) {
			checks, same := plan.tracker.restore(cached, plan.rules)
			if same && plan.tracker.complete() && reusableRuleChecks(checks, plan.rules) {
				return cached, nil
			}
		}
	}
	store = serializeReviewCheckpoints(store)
	execute := func() (BatchResult, error) {
		runCtx := withUsageScope(ctx, key, "")
		review, err := d.executeDocumentWindow(runCtx, file, unit, plan, wire, store)
		review.Checks = plan.tracker.appendGradeFindings(review.Checks)
		review.WindowLedger = plan.tracker.receipts(nil)
		if err == nil && store != nil && plan.tracker.complete() && reusableRuleChecks(review.Checks, plan.rules) {
			err = store.Save(runCtx, key, review)
		}
		return review, err
	}
	if !d.config.ReuseExactWindowWork {
		return execute()
	}
	review, err := d.windowWork.run(ctx, documentWindowDuty, key, execute)
	if len(review.WindowLedger) != 0 {
		plan.tracker.restore(review, plan.rules)
	}
	review.Checks = slices.Clone(review.Checks)
	return review, err
}

// filterWindowRules 用途 只剔除窗口明确不承担的保护等级检查，避免空窗口或跨窗口误报。
// 参数 rules 为窗口候选规则，sources 为窗口来源。
// 返回值 保留其他规则；保护等级仅在目标表位不落在窗口时剔除。
func (d *DeepSeek) filterWindowRules(rules []Rule, sources []preparedSource) []Rule {
	return slices.DeleteFunc(slices.Clone(rules), func(rule Rule) bool {
		return rule.ID == "protection_level" && !d.ruleRelevantToSources(rule.ID, sources)
	})
}

// executeDocumentWindow 用途 在实际原文和共同阅读上下文不变时路由窗口请求。
// 参数 ctx、file、unit、plan、wire、store 为任务、原件、名录、范围、基准请求和检查点。
// 返回值 窗口内独立获证的结论，以及可能中断核验的错误。
func (d *DeepSeek) executeDocumentWindow(ctx context.Context, file Document, unit Unit, plan documentWindowPlan,
	wire []byte, store ReviewCheckpoints,
) (BatchResult, error) {
	meta, sources, rules := plan.meta, plan.sources, plan.rules
	scope, grouped, err := d.windowGroupRoute(ctx, file, unit, plan, wire, store)
	if err != nil {
		return BatchResult{}, err
	}
	fullRules := plan.fullRules
	var review BatchResult
	if !grouped {
		requestCtx := withWindowLedgerRequest(ctx, plan.tracker, rules, d.localAuditPromptChecks(sources, rules),
			d.pendingAuditChecks(sources, rules, pendingIndependent, nil, nil))
		review, err = d.requestDocumentWindow(requestCtx, wire, sources, rules, store)
		if len(rules) < 2 || !canNarrowModelRequest(err) || (store != nil && scope == "") {
			return review, err
		}
	}
	accepted := make(map[string]Result, len(rules))
	putRuleResults(accepted, review.Checks)
	missing := slices.DeleteFunc(slices.Clone(rules), func(rule Rule) bool {
		return accepted[rule.ID].RuleID != ""
	})
	meta.grouped = true
	followup, err := d.reviewWindowRuleGroups(ctx, scope, fullRules, missing, store, plan.tracker,
		func(callCtx context.Context, pending []Rule, wideFirstRequest bool) ([]Result, error) {
			request, err := d.requestBodyWithWindowPlan(plan, unit, file.Kind, meta, pending)
			if err != nil {
				return nil, err
			}
			if wideFirstRequest {
				request, err = d.firstWindowGroupRequest(request, file, plan, pending)
				if err != nil {
					return nil, err
				}
			}
			callCtx = withWindowLedgerRequest(callCtx, plan.tracker, pending, d.localAuditPromptChecks(sources, pending),
				d.pendingAuditChecks(sources, pending, pendingIndependent, nil, nil))
			return d.completeScopedReview(callCtx, ReviewingMaterials, request, sources, pending, store)
		})
	putRuleResults(accepted, followup.Checks)
	review.Checks = orderedRules(accepted, rules)
	if followup.IndustryType != "" {
		review.IndustryType = followup.IndustryType
	}
	return review, err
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

// requestBodyWithWindowPlan 用途 为本轮窗口规则加入完整来源和可核验的独立子项。
// 参数 plan、unit、kind、meta、rules 为窗口计划、名录、文档类别、窗口元数据和规则组。
// 返回值 实际模型载荷及编码错误。
func (d *DeepSeek) requestBodyWithWindowPlan(plan documentWindowPlan, unit Unit, kind string,
	meta reviewWindow, rules []Rule,
) ([]byte, error) {
	wire, err := d.requestBodyWithWindow(plan.sources, unit, kind, true, &meta, rules)
	if err != nil {
		return nil, err
	}
	wire, err = addWindowGradeObligations(wire, plan.grades, rules)
	if err != nil {
		return nil, err
	}
	return addWindowTableRelationshipPrompt(wire, meta)
}

// windowGroupRoute 用途 为较宽的原文窗口选择分组，续领时保持相同分组检查点。
// 参数 ctx、file、unit、plan、wire、store 为任务、材料、名录、计划、当前请求及检查点。
// 返回值 稳定分组范围、是否按组审核以及可能的编码或存储错误。
func (d *DeepSeek) windowGroupRoute(ctx context.Context, file Document, unit Unit, plan documentWindowPlan,
	wire []byte, store ReviewCheckpoints,
) (string, bool, error) {
	planned := len(plan.rules) >= minRulesForParallelWindowReview
	if file.Kind != form && file.Kind != report || !planned && store == nil {
		return "", false, nil
	}
	if len(plan.rules) != len(plan.fullRules) {
		var err error
		wire, err = d.requestBodyWithWindowPlan(plan, unit, file.Kind, plan.meta, plan.fullRules)
		if err != nil {
			return "", false, err
		}
	}
	snapshot, err := windowDocumentSnapshot(ctx, file)
	if err != nil {
		return "", false, err
	}
	input := []any{checkpointProtocol, "document-window-groups", file.AttachmentID, file.FileName, unit, wire}
	if d.config.ReuseExactWindowWork {
		input = append(input, windowCoverageVersion, snapshot)
	}
	if d.config.TrialWindowOutputBudget {
		input = append(input, windowOutputTrialProtocol)
	}
	if plan.meta.hasTableRelationships() {
		input = append(input, windowTableRelationsProtocol)
	}
	scope, err := materialFingerprint(file.ScopeID, input...)
	if err != nil {
		return "", false, err
	}
	grouped, err := useGroupedReview(ctx, store, scope, planned)
	return scope, grouped, err
}

// reviewWindowRuleGroups 用途 将待审规则分两组并行核验，同一组的完成条目单独保存。
// 参数 ctx、scope、fullRules、rules、store、tracker 为任务、窗口指纹、完整目录、待审规则、存储及窗口台账。
// 参数 assess 接收任务、仍需核验的规则及当前请求是否为宽窗口整组首发。
// 返回值 按目录顺序合并的窗口结论和行业，以及未完成的执行错误。
func (d *DeepSeek) reviewWindowRuleGroups(ctx context.Context, scope string, fullRules, rules []Rule,
	store ReviewCheckpoints, tracker *windowLedgerTracker, assess func(context.Context, []Rule, bool) ([]Result, error),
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
		groupStore := store
		if store != nil {
			tracked, err := newWindowLedgerGroupStore(store, scope, group, half, tracker)
			if err != nil {
				cancel(err)
				break
			}
			groupStore = tracked
		}
		workers.Go(func() {
			checks, err := assessRuleGroup(ctx, groupStore, scope, group, pending, 0, nil,
				func(callCtx context.Context, ruleSet ruleGroup, missing []Rule) ([]Result, error) {
					items, err := assess(callCtx, missing, wide && len(missing) == len(pending))
					if len(missing) < 2 || !canNarrowModelRequest(err) {
						return items, err
					}
					return assessSeparateRules(callCtx, ruleSet, missing, scope, groupStore, items,
						func(singleCtx context.Context, _ ruleGroup, selected []Rule) ([]Result, error) {
							return assess(singleCtx, selected, false)
						})
				})
			results[index] = outcome{checks, err}
			if err != nil && !recoverableGroupError(err) && !canNarrowModelRequest(err) {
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
		if check.RuleID == "protection_level" && check.Status == "manual" && current.Status == "pass" &&
			strings.HasPrefix(check.Message, incompleteReviewMessage) {
			*current = mergeProvenIssues(check, *current)
		}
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
			return finding.ForRule == "" && (finding.Kind == "pending" || finding.Kind == "compare")
		}) {
			check.Status = "manual"
			check.Message = strings.TrimSpace("原件内有独立事项需继续核实。\n" + check.Message)
		}
	}
}
