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
)

// ErrSummaryBudgetExhausted 表示同一任务已用完累计终审预算，剩余项需要复核。
var ErrSummaryBudgetExhausted = errors.New("汇总终审达到累计时间上限")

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
	if ctx.Err() == nil && !time.Now().Before(deadline) && errors.Is(err, ErrSummaryIncomplete) {
		return checks, errors.Join(ErrSummaryIncomplete, ErrSummaryBudgetExhausted)
	}
	return checks, err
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

type summaryInput struct {
	Group             string            `json:"ruleGroup,omitempty"`
	Rules             []Rule            `json:"rules"`
	Unit              Unit              `json:"unit"`
	Files             []summaryFile     `json:"fileReviews"`
	Sources           []promptSource    `json:"sources"`
	ConfirmedFindings map[string]string `json:"confirmedFindings,omitempty"`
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
	return summaryInput{group, rules, maskedUnit(unit), files, sourcePrompts(sources), findings}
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

// canReusePersonConflict 用途为判断主管人员规则是否已由一对明确的主材料完成判断。
// 参数 files 为实际归批的材料，finding 为已核验的双边冲突。
// 返回值 仅在主材料各一份且指向同一单对象、备案表人员项已审核且无专家意见时为真。
func canReusePersonConflict(files []reviewedDocument, finding Result) bool {
	if !finding.CrossMaterial || finding.Status != "fail" {
		return false
	}
	var formDoc, reportDoc *reviewedDocument
	for _, file := range files {
		switch file.doc.Kind {
		case form:
			if formDoc != nil {
				return false
			}
			formDoc = &file
		case report:
			if reportDoc != nil {
				return false
			}
			reportDoc = &file
		case ExpertOpinion:
			return false
		}
	}
	if formDoc == nil || reportDoc == nil || !slices.ContainsFunc(formDoc.checks, func(check Result) bool {
		return check.RuleID == "responsible_person" && check.Status == "pass" && len(check.Evidence) != 0
	}) {
		return false
	}
	fields := collect([]Document{formDoc.doc, reportDoc.doc})
	counts, _ := valuesFor(fields[form]["current_count"], objectCountValue)
	formNames, _ := valuesFor(fields[form]["system"], comparable)
	reportNames, _ := valuesFor(fields[report]["system"], comparable)
	return len(counts) == 1 && counts[0] == "1" && len(formNames) == 1 && slices.Equal(formNames, reportNames)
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
	result := Result{RuleID: "classification_date", Status: "pass", Evidence: outcome.Evidence,
		Message: "同一对象两份材料的定级和投入运行日期一致，备案表定级时间与填表日期为同一天。"}
	if len(outcome.Failed) > 0 {
		result.Status = "fail"
		result.Message = strings.Join(outcome.Failed, "。") + "。"
	}
	return result, true
}
