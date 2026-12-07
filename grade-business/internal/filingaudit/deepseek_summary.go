package filingaudit

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"path"
	"slices"
	"strings"
	"time"
)

type summaryTimingKey uint8

const (
	priorSummaryDurationKey summaryTimingKey = iota
	summaryRequestDeadlineKey
	summaryStopAfterTimeoutKey
)

// ErrSummaryBudgetExhausted 表示同一任务已用完累计终审预算，剩余项需要复核。
var ErrSummaryBudgetExhausted = errors.New("汇总终审达到累计时间上限")

var errSummaryPartiallyVerified = errors.New("终审回包包含已核验项及缺项")

// WithPriorSummaryDuration 把同一任务已消耗的终审时间带入本轮续审。
// 参数 ctx 为模型执行上下文，elapsed 为已持久化的终审耗时。
// 返回值 带有累计终审计时的上下文。
func WithPriorSummaryDuration(ctx context.Context, elapsed time.Duration) context.Context {
	return context.WithValue(ctx, priorSummaryDurationKey, max(0, elapsed))
}

// summarizeWithBudget 用途 应用部署方显式指定的终审累计时限，默认沿用批次时限。
// 参数 ctx、files、unit、store 为批次、候选原件、名录和检查点。
// 返回值 终审结果或可发布的部分结果，预算耗尽时停止自动续跑。
func (d *DeepSeek) summarizeWithBudget(ctx context.Context, files []reviewedDocument, unit Unit,
	store ReviewCheckpoints,
) ([]Result, error) {
	seconds := d.config.SummaryTimeoutSeconds
	if seconds == 0 {
		return d.summarizeReviews(ctx, files, unit, store)
	}
	spent, _ := ctx.Value(priorSummaryDurationKey).(time.Duration)
	deadline := time.Now().Add(time.Duration(seconds)*time.Second - spent)
	timed := context.WithValue(ctx, summaryRequestDeadlineKey, deadline)
	checks, err := d.summarizeReviews(timed, files, unit, store)
	if ctx.Err() == nil && !time.Now().Before(deadline) && errors.Is(err, ErrSummaryIncomplete) &&
		!errors.Is(err, ErrModelBatchBudget) {
		return checks, errors.Join(ErrSummaryIncomplete, ErrSummaryBudgetExhausted)
	}
	return checks, err
}

// saveSummaryProgress 保存已核验的结果及截断或超时后的分组续审入口。
// 参数 ctx、store、key、results、requestErr 为本次领取、检查点存储、来源范围、已核验项及请求错误。
// 返回值 持久化或租约错误，暂时的服务不可用仍沿初次请求路线重试。
func saveSummaryProgress(ctx context.Context, store ReviewCheckpoints, key string, results []Result, requestErr error) error {
	timedOut := !errors.Is(ctx.Err(), context.Canceled) && IsReviewTimeout(requestErr)
	if store == nil || len(results) == 0 && !timedOut && !errors.Is(requestErr, modelOutputLimit) {
		return nil
	}
	if timedOut && ctx.Err() != nil {
		// 保存资格仍由领取租约控制，批次超时只结束模型调用。
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
		defer cancel()
	}
	return store.Save(ctx, key, BatchResult{Checks: results})
}

// completedSummaryItems 用途为从被截断的终审 JSON 提取已闭合的规则对象，交给原有校验器。
// 参数 raw 为供应商标记输出超限的正文，可能在最后一个规则对象中途结束。
// 返回值 用于常规范围和证据校验的 JSON，没有可解析的完整项时返回空。
func completedSummaryItems(raw []byte) []byte {
	if json.Valid(raw) {
		return raw
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	want := []json.Token{json.Delim('{'), "items", json.Delim('[')}
	for _, expected := range want {
		token, err := decoder.Token()
		if err != nil || token != expected {
			return nil
		}
	}
	items := make([]json.RawMessage, 0, len(catalog))
	for decoder.More() {
		var item json.RawMessage
		if err := decoder.Decode(&item); err != nil {
			break
		}
		if len(items) == len(catalog) {
			return nil
		}
		items = append(items, item)
	}
	if len(items) == 0 {
		return nil
	}
	result, _ := json.Marshal(map[string][]json.RawMessage{"items": items})
	return result
}

// complexSummaryMaterials 识别需要较早分组的多个主材料或旧版 Word 文件。
// 参数 files 为当前终审提供的已核验材料。
// 返回值 材料组合更适合分组处理时为真。
func complexSummaryMaterials(files []summaryFile) bool {
	primary := 0
	for _, file := range files {
		if file.Category == form || file.Category == report {
			primary++
			if strings.EqualFold(path.Ext(file.Name), ".doc") || primary > 2 {
				return true
			}
		}
	}
	return false
}

// shouldSeparateSummaryAssetsData 用途 在常规输出额度内，将有大量独立原文的资产和数据待核项提前拆开。
// 参数 input 为当前实际待审规则、单件结论和送审出处，outputBudget 为首发最大输出 token 数。
// 返回值 两项均待审、各有足够原文且合计证据较密集时为真。证据数只用来调度。
func shouldSeparateSummaryAssetsData(input summaryInput, outputBudget int) bool {
	if outputBudget > defaultDeepSeekConfig().MaxTokens ||
		!slices.ContainsFunc(input.Rules, func(rule Rule) bool { return rule.ID == "assets" }) ||
		!slices.ContainsFunc(input.Rules, func(rule Rule) bool { return rule.ID == "carried_data" }) {
		return false
	}

	// 使用出处编号而非消息长度计算密度，重复引用和仅定位图像不增加该计数。
	refsByRule := map[string]map[string]bool{"assets": {}, "carried_data": {}}
	sources := make(map[string]promptSource, len(input.Sources))
	for _, source := range input.Sources {
		if source.ID == "" || source.Location == "" || strings.TrimSpace(source.Text) == "" ||
			source.Kind == "image_location" {
			continue
		}
		sources[source.ID] = source
		for rule, refs := range refsByRule {
			if source.supportsRule(rule) {
				refs[source.ID] = true
			}
		}
	}
	hasPending := false
	for _, file := range input.Files {
		for _, check := range file.Checks {
			refs := refsByRule[check.RuleID]
			if refs == nil {
				continue
			}
			if (check.Status == "manual" || check.Status == "fail") && strings.TrimSpace(check.Message) != "" &&
				!strings.Contains(check.Message, "【本件无对应内容】") {
				hasPending = true
			}
			for _, citation := range check.Evidence {
				source, known := sources[citation.SourceID]
				if known && (source.RuleID == "" || source.supportsRule(check.RuleID)) {
					refs[citation.SourceID] = true
				}
			}
		}
	}
	const minimumRuleSources = 4
	const denseEvidenceSources = 24
	assets, data := refsByRule["assets"], refsByRule["carried_data"]
	if !hasPending || len(assets) < minimumRuleSources || len(data) < minimumRuleSources {
		return false
	}
	uniqueSources := len(assets)
	for id := range data {
		if !assets[id] {
			uniqueSources++
		}
	}
	return uniqueSources >= denseEvidenceSources
}

type summaryInput struct {
	Group             string                  `json:"ruleGroup,omitempty"`
	Rules             []Rule                  `json:"rules"`
	Unit              Unit                    `json:"unit"`
	Files             []summaryFile           `json:"fileReviews"`
	Sources           []promptSource          `json:"sources"`
	ConfirmedFindings map[string]string       `json:"confirmedFindings,omitempty"`
	LocalChecks       []localAuditPromptCheck `json:"localChecks,omitempty"`
	PendingChecks     []ModelPendingCheck     `json:"pendingChecks"`
}

// validateSummaryItems 用途 在原有引文格式下验证终审结论。
// 参数 raw、sources、rules 为模型回包、本轮原文和待审正式规则。
// 返回值 已核验的规则结论或回包校验错误。
func validateSummaryItems(raw []byte, sources []preparedSource, rules []Rule) ([]Result, error) {
	return validateSummaryItemProtocol(raw, sources, rules, nil)
}

// validateTerminalSummaryItems 用途 用当前终审响应协议还原来源并执行原有结果校验。
// 参数 raw、sources、rules 为模型回包、本轮原文和待审正式规则。
// 返回值 已核验的规则结论或回包校验错误。
func (d *DeepSeek) validateTerminalSummaryItems(raw []byte, sources []preparedSource, rules []Rule) ([]Result, error) {
	if !d.config.OptimizeTerminalSummary && !d.config.RequireTerminalObligationReceipts {
		return validateSummaryItems(raw, sources, rules)
	}
	structured := make(map[string]bool, len(rules))
	items, err := validateSummaryItemProtocol(raw, sources, rules,
		func(item *aiItem, index map[string]preparedSource) error {
			structured[item.RuleID] = len(item.Findings) != 0
			return d.normalizeTerminalSummaryResponse(item, index)
		})
	if !d.config.OptimizeTerminalSummary {
		return items, err
	}
	verified := slices.DeleteFunc(items, func(item Result) bool {
		return structured[item.RuleID] && item.Message != invalidEvidenceMessage &&
			!terminalSummaryStatusMatchesFindings(item)
	})
	if len(verified) != len(items) {
		err = errors.Join(err, modelInvalid)
	}
	return verified, err
}

// terminalSummaryStatusMatchesFindings 用途 判断规则状态是否与原件复核后的独立发现一致。
// 参数 item 为已通过该规则实际证据和业务校验的终审结论。
// 返回值 已证实缺陷使用失败，已降级的发现不会仅凭概述被判失败时为真。
func terminalSummaryStatusMatchesFindings(item Result) bool {
	hasDefect := slices.ContainsFunc(item.findings, func(finding reviewFinding) bool {
		return finding.Kind == "defect" || finding.Kind == "cross_defect"
	})
	return (item.Status == "fail") == hasDefect
}

// validateSummaryItemProtocol 用途 用终审逐条核验的发现替代同一规则的模型概述。
// 参数 raw、sources、rules 为模型回包、可校验原文和本轮审核范围，normalize 为可选的引文还原。
// 返回值 可继续复用的规则结论及回包结构错误。
func validateSummaryItemProtocol(raw []byte, sources []preparedSource, rules []Rule,
	normalize func(*aiItem, map[string]preparedSource) error,
) ([]Result, error) {
	items, err := validatePendingScopedItemProtocol(raw, sources, rules, nil, normalize)
	for i := range items {
		item := &items[i]
		if item.Message == invalidEvidenceMessage || item.Status != "fail" && item.Status != "manual" {
			continue
		}
		var details []string
		var hasDefect, hasPending bool
		for _, finding := range item.findings {
			if finding.ForRule != "" {
				continue
			}
			switch finding.Kind {
			case "defect", "cross_defect":
				hasDefect = true
				details = append(details, finding.Text)
			case "pending", "compare":
				hasPending = true
				details = append(details, finding.Text)
			case "checked":
				details = append(details, "【已核对】"+strings.TrimPrefix(finding.Text, "【已核对】"))
			}
		}
		if item.Status == "fail" && hasDefect || item.Status == "manual" && hasPending {
			item.Message = strings.Join(details, "\n")
		}
	}
	return items, err
}

// redactSummaryCertificateNumbers 用途 隐藏终审引用和历史核验意见中的已知平台备案编号。
// 参数 files、reviews、sources、confirmed 为原件、终审临时意见、来源和已确认的审核结论。
// 返回值 供发送的已确认意见副本，真实原件和值仍可在本机核验。
func redactSummaryCertificateNumbers(files []reviewedDocument, reviews []summaryFile,
	sources []preparedSource, confirmed map[string]Result,
) map[string]Result {
	docs := make([]Document, 0, len(files))
	for _, file := range files {
		docs = append(docs, file.doc)
	}
	numbers := documentPlatformNumbers(docs...)
	if len(numbers) == 0 {
		return confirmed
	}
	maskProofReviewNumbers(reviews, numbers)
	maskProofSourceNumbers(sources, numbers)
	sanitized := make(map[string]Result, len(confirmed))
	for rule, check := range confirmed {
		check.Message = maskKnownPlatformNumbers(check.Message, numbers)
		sanitized[rule] = check
	}
	return sanitized
}

// maskProofReviewNumbers 用途 对准备外送的材料名和历史审核意见做已知编号脱敏。
// 参数 reviews、numbers 为本轮报告意见的副本和已确定的平台编号。
// 返回值 无，原始审核结论与持久化证据保持原样。
func maskProofReviewNumbers(reviews []summaryFile, numbers []string) {
	if len(numbers) == 0 {
		return
	}
	for i := range reviews {
		reviews[i].Name = maskKnownPlatformNumbers(reviews[i].Name, numbers)
		for j := range reviews[i].Checks {
			check := &reviews[i].Checks[j]
			check.Message = maskKnownPlatformNumbers(check.Message, numbers)
		}
	}
}

// newSummaryInput 用途为构建终审输入并告知模型后端已经保留的问题。
// 参数 group、rules、unit、reviews、sources、confirmed 为组别、目标规则、名录、前序结论、依据和已确认问题。
// 返回值 只含当前规则已知问题与脱敏依据的终审输入。
func newSummaryInput(group string, rules []Rule, unit Unit, reviews []summaryFile,
	sources []preparedSource, confirmed map[string]Result,
) summaryInput {
	findings := make(map[string]string)
	for _, rule := range rules {
		if item, ok := confirmed[rule.ID]; ok {
			findings[rule.ID] = maskPersonalData(item.Message)
		}
	}
	files := slices.Clone(reviews)
	for i := range files {
		files[i].Checks = slices.Clone(files[i].Checks)
		for j, item := range files[i].Checks {
			if item.Status == "fail" && item.Message != "" && strings.Contains(findings[item.RuleID], item.Message) {
				files[i].Checks[j].Message = ""
			}
		}
	}
	return summaryInput{Group: group, Rules: rules, Unit: maskedUnit(unit), Files: files,
		Sources: sourcePrompts(sources), ConfirmedFindings: findings}
}

// confirmedSummaryFindings 用途为提前收集可复用的矛盾和原件复算结果。
// 参数 files 为各份实际原件及已核验的单件和跨材料结果。
// 返回值 按规则编号索引的已确认问题及真实出处。
func confirmedSummaryFindings(files []reviewedDocument) map[string]Result {
	results := make([]Result, len(catalog))
	for i, rule := range catalog {
		results[i].RuleID = rule.ID
	}
	docs := make([]Document, 0, len(files))
	for _, file := range files {
		docs = append(docs, file.doc)
	}
	preserveVerifiedComparisons(results, files)
	preserveReportGradeConflicts(results, files)
	preserveFilingDateConflicts(results, files)
	preserveFilingFormFindings(results, docs)
	confirmed := make(map[string]Result)
	for _, item := range results {
		if item.Status == "fail" && len(item.Evidence) != 0 {
			confirmed[item.RuleID] = item
		}
	}
	return confirmed
}

// resolvedSummaryDates 仅在单对象主材料日期齐全时复用程序的日期核对。
// 参数 files 为本次单件及跨材料审核后的实际原件。
// 返回值 可完成整项日期检查的结论，仍有日期或对象待核时返回假。
func resolvedSummaryDates(files []reviewedDocument) (Result, bool) {
	if len(files) != 2 || files[0].doc.Kind == files[1].doc.Kind ||
		IsSupplementalMaterial(files[0].doc.Kind) || IsSupplementalMaterial(files[1].doc.Kind) {
		return Result{}, false
	}
	docs := []Document{files[0].doc, files[1].doc}
	fields := collect(docs)
	a, b := fields[form], fields[report]
	counts, _ := valuesFor(a["current_count"], objectCountValue)
	formNames, _ := valuesFor(a["system"], comparable)
	reportNames, _ := valuesFor(b["system"], comparable)
	if !slices.Equal(counts, []string{"1"}) || len(formNames) != 1 || !slices.Equal(formNames, reportNames) {
		return Result{}, false
	}
	for _, values := range [][]value{a["classification_date"], a["form_filled_date"],
		a["commission_date"], b["classification_date"], b["commission_date"]} {
		if len(values) != 1 || dateValue(values[0].text) == "" {
			return Result{}, false
		}
	}
	var outcome evaluation
	evaluateDates(&outcome, auditInput{entries: fields, date: time.Now().UTC().Add(8 * time.Hour), docs: docs})
	if len(outcome.Manual) > 0 || len(outcome.Evidence) == 0 {
		return Result{}, false
	}
	formDoc, reportDoc := uniqueFilingReportPair(docs)
	if formDoc == nil || reportDoc == nil {
		return Result{}, false
	}
	matches := verifiedDatePair(*formDoc, *reportDoc, outcome.Evidence, false)
	conflicts := verifiedDatePair(*formDoc, *reportDoc, outcome.Evidence, true)
	_, _, findings := dateComparisonDetails(slices.Concat(matches, conflicts))
	result := Result{RuleID: "classification_date", Status: "pass", Evidence: outcome.Evidence, findings: findings,
		Message: "同一对象两份材料的定级和投入运行日期一致，备案表定级时间与填表日期为同一天。"}
	if len(outcome.Failed) == 0 {
		return result, true
	}
	result.Status, result.CrossMaterial = "fail", len(conflicts) != 0
	for _, conflict := range conflicts {
		oldLine := "备案表与定级报告的" + conflict.label + "存在明确差异"
		if index := slices.Index(outcome.Failed, oldLine); index >= 0 {
			outcome.Failed[index] = conflict.statement
		}
	}
	var table evaluation
	evaluateFilingFormDates(&table, []Document{*formDoc})
	if finding, known := filingDateConflictFinding(table); known {
		result.findings = append(result.findings, finding)
	}
	result.Message = strings.Join(outcome.Failed, "。\n") + "。"
	return result, true
}

// summaryCloudRoleText 用途 识别报告服务原文中与云角色相关的明确上下文。
// 参数 text 为实际报告原文的一段脱敏摘录。
// 返回值 正文明确提到云平台、云服务或云部署类型时为真。
func summaryCloudRoleText(text string) bool {
	return containsOne(text, []string{"云平台", "云服务", "政务云", "公有云", "私有云", "混合云", "专有云"})
}

// markSummaryAssetContext 用途 标记资产云角色审核可引用的报告 R10 实际原文。
// 参数 sources、rules 为本轮来源与终审目标规则。
// 返回值 仅在资产规则适用时标记相关云部署正文。
func markSummaryAssetContext(sources []preparedSource, rules []Rule) []preparedSource {
	if !slices.ContainsFunc(rules, func(rule Rule) bool { return rule.ID == "assets" }) {
		return sources
	}
	sources = slices.Clone(sources)
	for i := range sources {
		source := &sources[i].Prompt
		source.AssetContext = source.Category == report && source.BusinessSection == systemService &&
			source.Kind == "" && (source.RuleID == "" || source.RuleID == "business_description") &&
			summaryCloudRoleText(source.Text)
	}
	return sources
}

// summaryAssetContextPrompt 用途 说明本次保留的云角色原文可支持资产规则核对。
// 参数 sources、rules 为本次实际发送的终审来源和审核范围。
// 返回值 存在适用来源时给出模型需遵守的提示，否则返回空。
func summaryAssetContextPrompt(sources []preparedSource, rules []Rule) string {
	if !slices.ContainsFunc(rules, func(rule Rule) bool { return rule.ID == "assets" }) ||
		!slices.ContainsFunc(sources, func(source preparedSource) bool { return source.Prompt.AssetContext }) {
		return ""
	}
	return "\nassetContext 表示定级报告 R10 的实际服务描述。资产规则可引用该原文核对云角色，" +
		"部署范围、平台与业务系统归属仍须与其他同对象原文交叉核对。"
}
