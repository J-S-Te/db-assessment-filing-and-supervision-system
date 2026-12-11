// 读取本地备案样本，执行正式 Go 取证和发布规则，对照独立人工标注评分。
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"grade-business/internal/filingaudit"
)

const (
	defectLabel    = "明确缺陷"
	attentionLabel = "建议关注"
)

type expectation struct {
	ExpectedMaxDefects *int              `json:"expected_max_defects"`
	MustHit            []expectedFinding `json:"must_hit"`
}

type expectedFinding struct {
	ID            string   `json:"id"`
	RuleID        string   `json:"rule_id"`
	CheckKey      string   `json:"check_key,omitempty"`
	Severity      string   `json:"severity"`
	Keywords      []string `json:"keywords,omitempty"`
	KeywordAny    []string `json:"keyword_any,omitempty"`
	RequiresModel bool     `json:"requires_model,omitempty"`
	ModelPhase    string   `json:"model_phase,omitempty"`
}

type findingResult struct {
	expectedFinding
	Result              string `json:"result"`
	MatchedConclusionID string `json:"matched_conclusion_id,omitempty"`
}

type caseResult struct {
	ID                 string                        `json:"id"`
	Verdict            string                        `json:"verdict"`
	ExpectedMaxDefects *int                          `json:"expected_max_defects,omitempty"`
	DefectCount        int                           `json:"defect_count"`
	AdvisoryCount      int                           `json:"advisory_count"`
	CoverageStatus     string                        `json:"coverage_status"`
	Counts             map[string]int                `json:"counts"`
	Expectations       []findingResult               `json:"expectations"`
	UnexpectedDefects  []filingaudit.AuditConclusion `json:"unexpected_defects"`
	Conclusions        []filingaudit.AuditConclusion `json:"conclusions"`
	ParseElapsedMS     float64                       `json:"parse_elapsed_ms"`
	AuditElapsedMS     float64                       `json:"audit_elapsed_ms"`
	ElapsedMS          float64                       `json:"elapsed_ms"`
	ModelCalls         int                           `json:"model_calls"`
	Model              *modelMetrics                 `json:"model,omitempty"`
}

type recall struct {
	Expected     int      `json:"expected"`
	Evaluated    int      `json:"evaluated"`
	Matched      int      `json:"matched"`
	NotEvaluated int      `json:"not_evaluated"`
	Rate         *float64 `json:"rate"`
}

type summary struct {
	CaseCount                     int      `json:"case_count"`
	PassedCases                   int      `json:"passed_cases"`
	FailedCases                   int      `json:"failed_cases"`
	PartialCases                  int      `json:"partial_cases"`
	HighSeverityRecall            recall   `json:"high_severity_recall"`
	AdvisoryRecall                recall   `json:"advisory_recall"`
	PositiveCases                 int      `json:"positive_cases"`
	PositiveFalsePositiveCases    int      `json:"positive_false_positive_cases"`
	PositiveZeroFalsePositiveRate *float64 `json:"positive_zero_false_positive_rate"`
	AverageCaseElapsedMS          float64  `json:"average_case_elapsed_ms"`
	ModelCalls                    int      `json:"model_calls"`
}

type report struct {
	Mode         string       `json:"mode"`
	ModelStatus  string       `json:"model_status"`
	ModelProfile string       `json:"model_profile,omitempty"`
	AsOf         string       `json:"as_of"`
	FilingLevel  int          `json:"filing_level"`
	MatrixDigest string       `json:"matrix_digest"`
	RuleProfile  string       `json:"rule_profile"`
	Summary      summary      `json:"summary"`
	Cases        []caseResult `json:"cases"`
}

// main 用途 启动批量评测并按本地脚本规范返回状态。
// 参数 无，输入从命令行读取。
// 返回值 无，异常退出码为 1，严格校验未达标为 2。
func main() {
	suite := flag.String("suite", "../test", "包含 case_* 子目录的样本根目录")
	out := flag.String("out", "-", "输出 JSON 文件路径，- 表示标准输出")
	asOf := flag.String("as-of", "", "业务核对日期（YYYY-MM-DD），省略时使用北京时间当日")
	level := flag.Int("filing-level", 0, "办件登记等级，0 表示未知，1–5 表示已设定等级")
	strict := flag.Bool("strict", false, "存在评测未达标或未覆盖项时以 2 退出")
	modelConfig := flag.String("model-config", "", "通过显式授权开启纯文本模型评测的配置文件")
	allowExternal := flag.Bool("allow-external", false, "允许把已验证的五套合成样本脱敏正文送至配置的模型端点")
	onlyCase := flag.String("case", "", "仅执行明确授权的单个 case_*")
	rescore := flag.String("rescore", "", "从已存储的结构化报告重算评分，不发模型请求")
	flag.Parse()

	date, err := reviewDate(*asOf)
	if err == nil && (*level < 0 || *level > 5) {
		err = fmt.Errorf("备案等级必须在 0–5 范围内")
	}
	if err == nil && (*allowExternal != (*modelConfig != "")) {
		err = fmt.Errorf("外发评测须同时指定 --allow-external 和 --model-config")
	}
	if err == nil && (*rescore != "" && (*allowExternal || *onlyCase != "") || *onlyCase != "" && !*allowExternal) {
		err = fmt.Errorf("--rescore 只在离线重算使用，--case 只在授权的单案模型复验使用")
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	var result report
	switch {
	case *rescore != "":
		result, err = rescoreReport(*rescore)
	case *allowExternal:
		result, err = runModelSuite(context.Background(), *suite, date, *level, *modelConfig, *onlyCase)
	default:
		result, err = runSuite(context.Background(), *suite, date, *level)
	}
	if err == nil {
		err = writeReport(*out, result)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if *strict && result.Summary.PassedCases != len(result.Cases) {
		os.Exit(2)
	}
}

// rescoreReport 用途 从已落盘的结论和黄金标签重算分数，保留所有真实执行统计。
// 参数 path 为此前评测的结构化报告文件。
// 返回值 重算的报告或读取、解析错误，不触发重新送审。
func rescoreReport(path string) (report, error) {
	var result report
	payload, err := os.ReadFile(path)
	if err != nil {
		return result, fmt.Errorf("读取历史报告：%w", err)
	}
	if err := json.Unmarshal(payload, &result); err != nil {
		return result, fmt.Errorf("解析历史报告：%w", err)
	}
	if len(result.Cases) == 0 {
		return result, fmt.Errorf("历史报告没有样本结论")
	}
	for i, item := range result.Cases {
		labels := expectation{ExpectedMaxDefects: item.ExpectedMaxDefects}
		for _, row := range item.Expectations {
			labels.MustHit = append(labels.MustHit, row.expectedFinding)
		}
		var phases phaseReceipt
		if item.Model != nil {
			phases = item.Model.phaseReceipt
		}
		scored := scoreCaseWithModel(item.ID, labels, item.Conclusions, phases)
		item.ExpectedMaxDefects, item.Verdict = scored.ExpectedMaxDefects, scored.Verdict
		item.Expectations, item.UnexpectedDefects = scored.Expectations, scored.UnexpectedDefects
		item.Counts, item.DefectCount, item.AdvisoryCount = scored.Counts, scored.DefectCount, scored.AdvisoryCount
		if item.Model != nil && (phases.Semantic != "complete" || phases.Quality != "complete") && item.Verdict == "passed" {
			item.Verdict = "partial"
		}
		result.Cases[i] = item
	}
	result.Summary = summarizeCases(result.Cases)
	return result, nil
}

// reviewDate 用途 设定可复现的本地规则评测日期。
// 参数 raw 为命令行提供的北京时间日期，可为空。
// 返回值 北京时区的日期或格式错误。
func reviewDate(raw string) (time.Time, error) {
	beijing := time.FixedZone("UTC+8", 8*60*60)
	if raw == "" {
		raw = time.Now().In(beijing).Format(time.DateOnly)
	}
	return time.ParseInLocation(time.DateOnly, raw, beijing)
}

// runSuite 用途 按固定目录顺序执行样本并汇总结果。
// 参数 ctx 为执行上下文，suite 为样本根目录，asOf 为评测日期，level 为办件登记等级。
// 返回值 可解释的完整报告或输入、执行错误。
func runSuite(ctx context.Context, suite string, asOf time.Time, level int) (report, error) {
	result := report{
		Mode: "offline_production_local_rules", ModelStatus: "not_run",
		AsOf: asOf.Format(time.DateOnly), FilingLevel: level,
		MatrixDigest: filingaudit.AuditMatrixDigest(), RuleProfile: filingaudit.RuleProfile(),
	}
	dirs, err := suiteCaseDirs(suite)
	if err != nil {
		return report{}, err
	}
	for _, dir := range dirs {
		item, err := runCase(ctx, dir, asOf, level)
		if err != nil {
			return report{}, fmt.Errorf("%s：%w", filepath.Base(dir), err)
		}
		result.Cases = append(result.Cases, item)
	}
	result.Summary = summarizeCases(result.Cases)
	return result, nil
}

// suiteCaseDirs 用途 枚举约定目录，保持每次按同一顺序审核。
// 参数 suite 为调用者选择的样本根路径。
// 返回值 样本路径列表或目录读取错误。
func suiteCaseDirs(suite string) ([]string, error) {
	entries, err := os.ReadDir(suite)
	if err != nil {
		return nil, fmt.Errorf("读取样本目录：%w", err)
	}
	var dirs []string
	for _, entry := range entries {
		if entry.IsDir() && strings.HasPrefix(entry.Name(), "case_") {
			dirs = append(dirs, filepath.Join(suite, entry.Name()))
		}
	}
	if len(dirs) == 0 {
		return nil, fmt.Errorf("样本目录没有 case_* 子目录")
	}
	return dirs, nil
}

// runCase 用途 对一对已脱敏原件执行解析、审核并评分。
// 参数 ctx 为运行上下文，dir 为样本目录，asOf 为业务核对日期，level 为办件登记等级。
// 返回值 单案报告、分阶段耗时或输入错误。
func runCase(ctx context.Context, dir string, asOf time.Time, level int) (caseResult, error) {
	labels, err := readExpectation(filepath.Join(dir, "expected.json"))
	if err != nil {
		return caseResult{}, err
	}
	started := time.Now()
	form, err := readDocument(ctx, dir, "备案表.docx", "filing_form")
	if err != nil {
		return caseResult{}, err
	}
	design, err := readDocument(ctx, dir, "定级报告.docx", "classification_report")
	if err != nil {
		return caseResult{}, err
	}
	parsed := time.Now()
	coverage, conclusions := localAudit([]filingaudit.Document{form, design}, asOf, level)
	finished := time.Now()
	result := scoreCase(filepath.Base(dir), labels, conclusions)
	result.CoverageStatus = coverage.Status
	result.ParseElapsedMS = float64(parsed.Sub(started).Microseconds()) / 1000
	result.AuditElapsedMS = float64(finished.Sub(parsed).Microseconds()) / 1000
	result.ElapsedMS = float64(finished.Sub(started).Microseconds()) / 1000
	return result, nil
}

// readExpectation 用途 读取独立保存的预期标签，并拒绝容易造成虚假命中的空标签。
// 参数 name 为单案的 expected.json。
// 返回值 可用于评分的标注或错误。
func readExpectation(name string) (expectation, error) {
	payload, err := os.ReadFile(name)
	if err != nil {
		return expectation{}, fmt.Errorf("读取预期：%w", err)
	}
	var labels expectation
	if err := json.Unmarshal(payload, &labels); err != nil {
		return expectation{}, fmt.Errorf("解析预期：%w", err)
	}
	if labels.MustHit == nil || labels.ExpectedMaxDefects != nil && *labels.ExpectedMaxDefects < 0 {
		return expectation{}, fmt.Errorf("预期必须包含 must_hit 数组，缺陷上限须非负")
	}
	if len(labels.MustHit) == 0 && labels.ExpectedMaxDefects == nil {
		return expectation{}, fmt.Errorf("未标注埋雷时须指定允许的缺陷总数")
	}
	seen := make(map[string]bool)
	for _, label := range labels.MustHit {
		if label.ID == "" || seen[label.ID] || label.RuleID == "" ||
			label.Severity != defectLabel && label.Severity != attentionLabel ||
			label.CheckKey == "" && len(label.Keywords)+len(label.KeywordAny) == 0 ||
			label.ModelPhase != "" && (!label.RequiresModel ||
				label.ModelPhase != "semantic" && label.ModelPhase != "quality") {
			return expectation{}, fmt.Errorf("无效或重复的埋雷标注 %q", label.ID)
		}
		for _, word := range slices.Concat(label.Keywords, label.KeywordAny) {
			if filingaudit.NormalizeEntityText(word) == "" {
				return expectation{}, fmt.Errorf("标注 %q 包含空关键词", label.ID)
			}
		}
		seen[label.ID] = true
	}
	return labels, nil
}

// readDocument 用途 通过线上使用的 Word 结构化解析器读取真实文档。
// 参数 ctx 为运行上下文，dir、name 指向本地文件，kind 为当前材料类型。
// 返回值 带真实原件位置的文档，或读取、解析错误。
func readDocument(ctx context.Context, dir, name, kind string) (filingaudit.Document, error) {
	source, err := os.Open(filepath.Join(dir, name))
	if err != nil {
		return filingaudit.Document{}, err
	}
	defer source.Close()
	info, err := source.Stat()
	if err != nil {
		return filingaudit.Document{}, err
	}
	return parseCaseDocument(ctx, name, kind, source, info.Size())
}

// parseCaseDocument 用途 通过生产解析器读取已打开的本地数据。
// 参数 ctx、name、kind、source、size 分别为上下文、文件名称、类型、读取源与长度。
// 返回值 保留实际位置的结构化材料及解析错误。
func parseCaseDocument(ctx context.Context, name, kind string, source io.ReaderAt, size int64) (
	filingaudit.Document, error,
) {
	lines, err := filingaudit.Parse(ctx, name, source, size, nil)
	if err != nil {
		return filingaudit.Document{}, fmt.Errorf("解析 %s：%w", name, err)
	}
	if len(lines) == 0 {
		return filingaudit.Document{}, fmt.Errorf("%s 未解析出可审核内容", name)
	}
	return filingaudit.Document{AttachmentID: kind, FileName: name, Kind: kind, Lines: lines}, nil
}

// localAudit 用途 沿用预审服务的本地模式终态规则和可定位发布流程。
// 参数 docs 为本次原件，asOf 为业务日期，level 为办件登记等级。
// 返回值 实际覆盖与正式终态结论，不接入生产库或外部模型。
func localAudit(docs []filingaudit.Document, asOf time.Time, level int) (
	*filingaudit.Coverage, []filingaudit.AuditConclusion,
) {
	docs = filingaudit.FilingReviewMaterials(docs)
	unit := filingaudit.Unit{DirectoryUnbound: true}
	plan := planLocalAudit(docs, unit, nil)
	return publishAudit(docs, plan, filingaudit.Evaluate(docs, unit, asOf), filingaudit.BatchResult{},
		false, level, false)
}

// planLocalAudit 用途 在语义调用前或回包后规划可独立结清的本地检查。
// 参数 docs 为材料、unit 为名录上下文、observations 为可用拓扑证据。
// 返回值 生产确定性检查计划。
func planLocalAudit(docs []filingaudit.Document, unit filingaudit.Unit, observations []filingaudit.Evidence) []filingaudit.AuditSubcheck {
	plan := filingaudit.PlanAuditSubchecks(docs, unit)
	plan = append(plan, filingaudit.PlanLocalSealChecks(docs, unit)...)
	return append(plan, filingaudit.PlanInterconnectionSubchecks(docs, observations)...)
}

// publishAudit 用途 以生产证据门控公布本地或模型回执。
// 参数 docs、plan、checks、batch 为原件、本地计划、审核结果和覆盖账本。
// 参数 finished 表示模型合规阶段完成，level 为备案等级，locate 开启引文定位。
// 返回值 当前覆盖和统一终态结论。
func publishAudit(docs []filingaudit.Document, plan []filingaudit.AuditSubcheck, checks []filingaudit.Result,
	batch filingaudit.BatchResult, finished bool, level int, locate bool,
) (*filingaudit.Coverage, []filingaudit.AuditConclusion) {
	var missing []filingaudit.Rule
	if len(batch.Checks) != 0 {
		checks, missing, _ = filingaudit.ModelRuleReceipts(checks)
	}
	filingaudit.AppendLocalTopologyEvidence(checks, docs)
	filingaudit.ApplyProvenDateSubchecks(checks, plan, docs)
	filingaudit.PublishVerifiedPersonnel(checks, docs)
	filingaudit.ApplyProvenFieldSubchecks(checks, plan)
	filingaudit.AttachFilingIndustry(checks, docs, batch.IndustryType)
	checks = filingaudit.EnforceEvidenceBoundResults(checks)
	batch.SubcheckPlan = plan
	coverage := filingaudit.AuditCoverage(docs, batch, checks, finished)
	checks = filingaudit.EnforceCoverageGapState(checks, coverage)
	filingaudit.AttachUnlocatedDefectGaps(checks, coverage)
	filingaudit.RecordUnexecutedModelRules(coverage, missing)
	filingaudit.PublishLocalSealChecks(checks, coverage, docs)
	filingaudit.ReconcileTerminalAuditSummary(checks, coverage, docs)
	filingaudit.EnforcePreparedCrossAnchors(checks, coverage, docs)
	issues := filingaudit.PublishTerminalAuditIssues(checks, coverage, docs)
	issues = filingaudit.ApplyTableApplicability(issues, level)
	if locate {
		issues, _ = filingaudit.PublishEvidenceLocations(docs, checks, coverage, issues)
	}
	filingaudit.AttachWordEvidenceAnchors(docs, checks, coverage, issues)
	return coverage, filingaudit.BuildAuditConclusions(coverage, issues, docs...)
}

// scoreCase 用途 对照标签和实际发布结果评分并展示超出预期的缺陷。
// 参数 id 为样本编号，labels 为预先指定的标注，items 为实际终态结论。
// 返回值 单案命中明细、未测试范围和验收状态。
func scoreCase(id string, labels expectation, items []filingaudit.AuditConclusion) caseResult {
	return scoreCaseWithModel(id, labels, items, phaseReceipt{})
}

// scoreCaseWithModel 用途 根据各模型阶段完成情况计分并保留实际命中的结论。
// 参数 id、labels、items 分别为样本、人工标注和终态结果，phases 包含两次模型阶段的状态。
// 返回值 按实际覆盖区分命中、漏报和未评测的单案评分。
func scoreCaseWithModel(id string, labels expectation, items []filingaudit.AuditConclusion, phases phaseReceipt) caseResult {
	matched, used := matchFindings(labels.MustHit, items, phases)
	result := caseResult{
		ID: id, Verdict: "passed", ExpectedMaxDefects: labels.ExpectedMaxDefects, Conclusions: items,
		Counts: make(map[string]int), Expectations: make([]findingResult, 0, len(labels.MustHit)),
		UnexpectedDefects: []filingaudit.AuditConclusion{},
	}
	for i, item := range items {
		result.Counts[item.Conclusion]++
		if item.Conclusion == "defect" && !used[i] {
			result.UnexpectedDefects = append(result.UnexpectedDefects, item)
		}
	}
	result.DefectCount, result.AdvisoryCount = result.Counts["defect"], result.Counts["attention"]
	for i, label := range labels.MustHit {
		row := findingResult{expectedFinding: label, Result: "missed"}
		switch {
		case matched[i] >= 0:
			row.Result, row.MatchedConclusionID = "matched", items[matched[i]].ID
		case label.RequiresModel && !phases.complete(label):
			row.Result = "not_evaluated"
			if result.Verdict == "passed" {
				result.Verdict = "partial"
			}
		default:
			result.Verdict = "failed"
		}
		result.Expectations = append(result.Expectations, row)
	}
	if labels.ExpectedMaxDefects != nil && result.DefectCount > *labels.ExpectedMaxDefects {
		result.Verdict = "failed"
	}
	return result
}

// matchFindings 用途 建立埋雷和正式结论的最大单射匹配，避免一条结果重复计分。
// 参数 labels 为预期埋雷，items 为真实终态结论，phases 为模型阶段状态。
// 返回值 各标签命中的结论下标及各结论是否已命中，-1 表示未命中。
func matchFindings(labels []expectedFinding, items []filingaudit.AuditConclusion, phases phaseReceipt) ([]int, []bool) {
	matched, owners := make([]int, len(labels)), make([]int, len(items))
	for i := range matched {
		matched[i] = -1
	}
	for i := range owners {
		owners[i] = -1
	}
	for i, label := range labels {
		if !label.RequiresModel || phases.available(label) {
			assignFinding(i, labels, items, owners, make([]bool, len(items)))
		}
	}
	used := make([]bool, len(items))
	for i, owner := range owners {
		if owner >= 0 {
			matched[owner], used[i] = i, true
		}
	}
	return matched, used
}

// assignFinding 用途 从当前标签沿可匹配结论重新分配，保留更多独立命中。
// 参数 index、labels、items 为当前标签下标和两侧数据，owners、visited 记录归属与本轮访问。
// 返回值 找到且落实一条空闲匹配时为真。
func assignFinding(index int, labels []expectedFinding, items []filingaudit.AuditConclusion,
	owners []int, visited []bool,
) bool {
	for i, item := range items {
		if visited[i] || !findingMatches(labels[index], item) {
			continue
		}
		visited[i] = true
		if owners[i] < 0 || assignFinding(owners[i], labels, items, owners, visited) {
			owners[i] = index
			return true
		}
	}
	return false
}

// findingMatches 用途 按实际发布的等级、规则、检查点与关键词比对标签。
// 参数 label 是人工预期，item 是发布结论。
// 返回值 匹配所有强制条件并至少匹配一条备选关键词时为真。
func findingMatches(label expectedFinding, item filingaudit.AuditConclusion) bool {
	status := "defect"
	if label.Severity == attentionLabel {
		status = "attention"
	}
	ruleMatches := slices.Contains(item.RuleIDs, label.RuleID)
	if label.RuleID == "text" && item.Quality && item.Title == "文字质量" {
		ruleMatches = true
	}
	if item.Conclusion != status || !ruleMatches || label.CheckKey != "" && item.CheckKey != label.CheckKey {
		return false
	}
	text := filingaudit.NormalizeEntityText(item.Title + " " + item.Reason)
	contains := func(word string) bool {
		key := filingaudit.NormalizeEntityText(word)
		if strings.Contains(text, key) {
			return true
		}
		// 文字质量回执往往只在原因中写错字短形，完整术语仍在已核验的原文引文里。
		return label.RuleID == "text" && item.Quality && slices.ContainsFunc(item.Evidence, func(ref filingaudit.Evidence) bool {
			return ref.Kind == "text" && ref.Location != "" &&
				strings.Contains(filingaudit.NormalizeEntityText(ref.Quote), key)
		})
	}
	for _, word := range label.Keywords {
		if !contains(word) {
			return false
		}
	}
	return len(label.KeywordAny) == 0 || slices.ContainsFunc(label.KeywordAny, contains)
}

// summarizeCases 用途 计算正样本零误报率、按等级拆分的召回率及平均耗时。
// 参数 cases 为全批完整单案报告。
// 返回值 当分母缺失时比率为 null 的报告汇总。
func summarizeCases(cases []caseResult) summary {
	totals := summary{CaseCount: len(cases)}
	for _, item := range cases {
		totals.AverageCaseElapsedMS += item.ElapsedMS
		totals.ModelCalls += item.ModelCalls
		switch item.Verdict {
		case "passed":
			totals.PassedCases++
		case "failed":
			totals.FailedCases++
		case "partial":
			totals.PartialCases++
		}
		if item.ExpectedMaxDefects != nil && *item.ExpectedMaxDefects == 0 && len(item.Expectations) == 0 {
			totals.PositiveCases++
			if item.DefectCount > 0 {
				totals.PositiveFalsePositiveCases++
			}
		}
		for _, row := range item.Expectations {
			line := &totals.HighSeverityRecall
			if row.Severity == attentionLabel {
				line = &totals.AdvisoryRecall
			}
			accumulateRecall(line, row.Result)
		}
	}
	totals.HighSeverityRecall.Rate = rate(totals.HighSeverityRecall.Matched, totals.HighSeverityRecall.Evaluated)
	totals.AdvisoryRecall.Rate = rate(totals.AdvisoryRecall.Matched, totals.AdvisoryRecall.Evaluated)
	totals.PositiveZeroFalsePositiveRate = rate(totals.PositiveCases-totals.PositiveFalsePositiveCases, totals.PositiveCases)
	if len(cases) > 0 {
		totals.AverageCaseElapsedMS /= float64(len(cases))
	}
	return totals
}

// accumulateRecall 用途 将一条埋雷的覆盖和命中状态登记到对应评分桶。
// 参数 line 为分等级统计，result 为当前标签的评分状态。
// 返回值 无。
func accumulateRecall(line *recall, result string) {
	line.Expected++
	if result == "not_evaluated" {
		line.NotEvaluated++
		return
	}
	line.Evaluated++
	if result == "matched" {
		line.Matched++
	}
}

// rate 用途 计算可解释的样本比率。
// 参数 n 为分子，d 为分母。
// 返回值 非零分母的浮点比率，未评测时为 nil。
func rate(n, d int) *float64 {
	if d == 0 {
		return nil
	}
	value := float64(n) / float64(d)
	return &value
}

// writeReport 用途 将完整报告写入指定位置，明确返回写入错误。
// 参数 out 为文件路径或标准输出记号，result 为已完成的全批结果。
// 返回值 无错误时为 nil。
func writeReport(out string, result report) error {
	payload, err := json.MarshalIndent(result, "", "  ")
	if err != nil {
		return err
	}
	payload = append(payload, '\n')
	if out == "-" {
		_, err := os.Stdout.Write(payload)
		return err
	}
	return os.WriteFile(out, payload, 0600)
}
