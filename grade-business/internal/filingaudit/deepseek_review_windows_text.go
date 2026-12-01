package filingaudit

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
)

const windowTextBudget = 22 << 10
const windowSourceBudget = 360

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
}

type tableContextCell struct {
	Column     int    `json:"column"`
	ColumnSpan int    `json:"columnSpan,omitempty"`
	Text       string `json:"text"`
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
		review, truncated, err := d.assessDocumentWindow(ctx, file.doc, lines, meta, unit, store)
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
// 参数 ctx、file、lines、meta、unit、store 为任务、原件、分块文字与范围、名录和检查点。
// 返回值 已核验分块结论和行业、分块输入是否仍被裁剪及执行错误。
func (d *DeepSeek) assessDocumentWindow(ctx context.Context, file Document, lines []Line, meta reviewWindow,
	unit Unit, store ReviewCheckpoints,
) (BatchResult, bool, error) {
	part := Document{AttachmentID: file.AttachmentID, FileName: file.FileName,
		Kind: file.Kind, ScopeID: file.ScopeID, Lines: lines}
	sources, truncated := prepareAISources(part)
	for index := range sources {
		// 只向模型发送当前分块，服务端仍用同一原件的完整正文复核实际字段。
		sources[index].OriginalText = file.Lines
	}
	if len(sources) == 0 {
		return BatchResult{}, truncated, ErrNoEvidence
	}
	wire, err := d.requestBodyWithWindow(sources, unit, file.Kind, true, &meta)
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
	rules := documentRules(file.Kind)
	if store != nil {
		cached, hit, err := store.Load(ctx, key)
		if err != nil || hit && reusableRuleChecks(cached.Checks, rules) {
			return cached, truncated, err
		}
	}
	var review BatchResult
	err = d.runConversationRequest(ctx, ReviewingMaterials, wire, store, func(raw []byte) (bool, error) {
		var err error
		review.Checks, err = validateScopedItems(raw, sources, rules)
		if err == nil && len(review.Checks) == len(rules) {
			review.IndustryType = verifiedFilingIndustry(raw, sources)
		}
		return len(review.Checks) != len(rules), err
	})
	if err == nil && store != nil && reusableRuleChecks(review.Checks, rules) {
		err = store.Save(ctx, key, review)
	}
	return review, truncated || !reusableRuleChecks(review.Checks, rules), err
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
		if check.Status == "pass" && slices.ContainsFunc(check.findings, func(finding reviewFinding) bool {
			return finding.Kind == "pending" || finding.Kind == "compare"
		}) {
			check.Status = "manual"
			check.Message = strings.TrimSpace("原件内有独立事项需继续核实。\n" + check.Message)
		}
	}
}
