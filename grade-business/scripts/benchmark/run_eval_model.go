package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"grade-business/internal/filingaudit"
)

type phaseReceipt struct {
	Semantic string `json:"semantic_status"`
	Quality  string `json:"quality_status"`
}

// status 用途 读取标签对应的模型阶段是否执行。
// 参数 label 为待评分的人工标注。
// 返回值 语义合规或质量审核的实际阶段状态。
func (p phaseReceipt) status(label expectedFinding) string {
	if label.ModelPhase == "quality" || label.ModelPhase == "" && label.RuleID == "text" {
		return p.Quality
	}
	return p.Semantic
}

// complete 用途 判断没有命中时能否认定为漏报。
// 参数 label 为标注的模型职责。
// 返回值 对应模型阶段完整执行时为真。
func (p phaseReceipt) complete(label expectedFinding) bool {
	return p.status(label) == "complete"
}

// available 用途 判断模型已实际执行过对应阶段。
// 参数 label 为标注的模型职责。
// 返回值 完成或部分返回时为真，仍可记录该阶段实际命中。
func (p phaseReceipt) available(label expectedFinding) bool {
	state := p.status(label)
	return state == "complete" || state == "partial"
}

type modelMetrics struct {
	phaseReceipt
	SemanticIssue       string  `json:"semantic_issue,omitempty"`
	QualityIssue        string  `json:"quality_issue,omitempty"`
	SemanticMS          float64 `json:"semantic_elapsed_ms"`
	QualityMS           float64 `json:"quality_elapsed_ms"`
	QualityBeforeReview int     `json:"quality_advisories_before_publication"`
	QualityAfterReview  int     `json:"quality_advisories_after_publication"`
	Calls               int     `json:"calls"`
	Successful          int     `json:"successful"`
	Failed              int     `json:"failed"`
	UsageReported       int     `json:"usage_reported_calls"`
	PromptTokens        int64   `json:"reported_prompt_tokens"`
	ResponseTokens      int64   `json:"reported_completion_tokens"`
	ReasoningTokens     int64   `json:"reported_reasoning_tokens"`
	CacheReported       int     `json:"cache_reported_calls"`
	CacheHitTokens      int64   `json:"reported_cache_hit_tokens"`
	CacheMissTokens     int64   `json:"reported_cache_miss_tokens"`
	LengthStops         int     `json:"length_stops"`
}

type verifiedCase struct {
	id           string
	docs         []filingaudit.Document
	labels       expectation
	parseElapsed time.Duration
}

var fixtureDocuments = [...]struct{ name, kind string }{
	{"备案表.docx", "filing_form"},
	{"定级报告.docx", "classification_report"},
}

// runModelSuite 用途 对通过本地生成校验的合成案例执行生产模型流程。
// 参数 ctx、suite、asOf、level、config 分别为上下文、样本目录、评测日期、备案级别与授权配置路径，only 为可选的单案编号。
// 返回值 含真实模型调用及结果的批次报告，或出站前的输入配置错误。
func runModelSuite(ctx context.Context, suite string, asOf time.Time, level int, config, only string) (report, error) {
	dirs, err := suiteCaseDirs(suite)
	if err != nil {
		return report{}, err
	}
	if len(dirs) != 5 {
		return report{}, fmt.Errorf("本轮外发仅允许五份合成样本")
	}
	if only != "" {
		index := slices.IndexFunc(dirs, func(dir string) bool { return filepath.Base(dir) == only })
		if index == -1 {
			return report{}, fmt.Errorf("未找到指定合成样本 %s", only)
		}
		dirs = dirs[index : index+1]
	}
	fixtures := make([]verifiedCase, 0, len(dirs))
	for _, dir := range dirs {
		item, err := loadVerifiedCase(ctx, dir)
		if err != nil {
			return report{}, fmt.Errorf("拒绝送审 %s：%w", filepath.Base(dir), err)
		}
		fixtures = append(fixtures, item)
	}
	client, err := loadTextOnlyClient(config)
	if err != nil {
		return report{}, err
	}
	result := report{
		Mode: "production_text_model", ModelStatus: "complete", ModelProfile: client.Profile(),
		AsOf: asOf.Format(time.DateOnly), FilingLevel: level,
		MatrixDigest: filingaudit.AuditMatrixDigest(), RuleProfile: filingaudit.RuleProfile(),
	}
	for _, sample := range fixtures {
		item := runTextOnlyCase(ctx, client, sample, asOf, level)
		result.Cases = append(result.Cases, item)
		if item.Model.Semantic != "complete" || item.Model.Quality != "complete" {
			result.ModelStatus = "partial"
		}
	}
	result.Summary = summarizeCases(result.Cases)
	return result, nil
}

// loadVerifiedCase 用途 在读取任何模型配置之前检查生成清单、标签和两份已核对摘要的文档。
// 参数 ctx 为本地读取上下文，dir 为待评测病例目录。
// 返回值 已解析且可复用的纯文本输入，或生成凭据、文件错误。
func loadVerifiedCase(ctx context.Context, dir string) (verifiedCase, error) {
	labels, err := readExpectation(filepath.Join(dir, "expected.json"))
	if err != nil {
		return verifiedCase{}, err
	}
	started := time.Now()
	files, err := verifiedGenerated(dir)
	if err != nil {
		return verifiedCase{}, err
	}
	item := verifiedCase{id: filepath.Base(dir), labels: labels}
	for i, file := range fixtureDocuments {
		raw := files[i]
		doc, err := parseCaseDocument(ctx, file.name, file.kind, bytes.NewReader(raw), int64(len(raw)))
		if err != nil {
			return verifiedCase{}, err
		}
		// 只保留生产结构化文本。媒体关联只用于识别边界，不随审核传输。
		doc.Images, doc.TargetImages, doc.LocalTopologyText = nil, nil, nil
		item.docs = append(item.docs, doc)
	}
	item.parseElapsed = time.Since(started)
	return item, nil
}

// verifiedGenerated 用途 验证生成清单中的两个文档摘要并保留核对过的文件内容。
// 参数 dir 为当前合成样本目录。
// 返回值 两份允许解析的文档二进制，或文件、清单、摘要错误。
func verifiedGenerated(dir string) ([2][]byte, error) {
	var files [2][]byte
	root, err := os.OpenRoot(dir)
	if err != nil {
		return files, err
	}
	defer root.Close()
	payload, err := readBoundedFile(root, "generated.json", 64<<10)
	if err != nil {
		return files, fmt.Errorf("读取合成样本清单：%w", err)
	}
	var manifest struct {
		Hashes map[string]string `json:"generated_sha256"`
	}
	if err := json.Unmarshal(payload, &manifest); err != nil || len(manifest.Hashes) != len(files) {
		return files, fmt.Errorf("generated.json 缺少两份合成文档摘要")
	}
	for index, file := range fixtureDocuments {
		raw, err := readBoundedFile(root, file.name, 20<<20)
		if err != nil {
			return files, err
		}
		sum := sha256.Sum256(raw)
		if !strings.EqualFold(manifest.Hashes[file.name], hex.EncodeToString(sum[:])) {
			return files, fmt.Errorf("合成文档 %s 与生成清单的 SHA-256 不一致", file.name)
		}
		files[index] = raw
	}
	return files, nil
}

// readBoundedFile 用途 读取样本目录内有尺寸上限的单个文件。
// 参数 root 为封闭的样本目录，name 为相对文件名，limit 为最大字节数。
// 返回值 文件内容，或文件超出边界、为空等错误。
func readBoundedFile(root *os.Root, name string, limit int64) ([]byte, error) {
	file, err := root.Open(name)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	raw, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil {
		return nil, err
	}
	if len(raw) == 0 || int64(len(raw)) > limit {
		return nil, fmt.Errorf("%s 为空或超过 %d 字节", name, limit)
	}
	return raw, nil
}

// loadTextOnlyClient 用途 复用生产模型配置、关闭图像并启用语义合规和质量审核。
// 参数 name 为调用者明确提供的受信模型配置路径。
// 返回值 生产纯文本模型客户端，或安全处理后的配置错误。
func loadTextOnlyClient(name string) (*filingaudit.DeepSeek, error) {
	config, key, err := textOnlyConfig(name)
	if err != nil {
		return nil, err
	}
	dir, err := os.MkdirTemp("", "filing-gold-model-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	filename := filepath.Join(dir, "model.json")
	if err := os.WriteFile(filename, config, 0600); err != nil {
		return nil, err
	}
	client, err := filingaudit.LoadDeepSeek(filename, key)
	if err != nil {
		return nil, err
	}
	if client == nil {
		return nil, fmt.Errorf("未配置模型密钥")
	}
	return client.WithDefaultCaseConcurrency(filingaudit.DefaultCaseModelConcurrency).WithDefaultSemanticBundles(), nil
}

// textOnlyConfig 用途 从授权配置提取凭据并生成不会启用视觉的无密钥配置。
// 参数 name 为调用者提供的模型配置文件。
// 返回值 临时运行配置、仅供生产客户端使用的内存密钥或读取错误。
func textOnlyConfig(name string) ([]byte, string, error) {
	root, err := os.OpenRoot(filepath.Dir(name))
	if err != nil {
		return nil, "", err
	}
	defer root.Close()
	raw, err := readBoundedFile(root, filepath.Base(name), 64<<10)
	if err != nil {
		return nil, "", err
	}
	var config map[string]json.RawMessage
	if err := json.Unmarshal(raw, &config); err != nil || config == nil {
		return nil, "", fmt.Errorf("模型配置须是 JSON 对象")
	}
	key := strings.TrimSpace(os.Getenv("DEEPSEEK_API_KEY"))
	if key == "" && config["api_key"] != nil {
		if err := json.Unmarshal(config["api_key"], &key); err != nil {
			return nil, "", fmt.Errorf("模型密钥字段格式无效")
		}
	}
	for _, field := range []string{"api_key", "vision_model", "vision_regions"} {
		delete(config, field)
	}
	config["include_images"] = json.RawMessage("false")
	config["semantic_section_bundles"] = json.RawMessage("true")
	config["semantic_quality"] = json.RawMessage("true")
	config["overlap_review_stages"] = json.RawMessage("false")
	wire, err := json.Marshal(config)
	return wire, key, err
}

// runTextOnlyCase 用途 使用生产合规及质量调用执行一个已验证的纯文本病例。
// 参数 ctx、client、sample 为运行上下文、已限制图像的客户端及合成材料，asOf、level 为业务日期和备案级别。
// 返回值 带阶段状态、实际请求计量与终态结论的单案报告。
func runTextOnlyCase(ctx context.Context, client *filingaudit.DeepSeek, sample verifiedCase, asOf time.Time,
	level int,
) caseResult {
	started := time.Now()
	unit := filingaudit.Unit{DirectoryUnbound: true}
	plan := planLocalAudit(sample.docs, unit, nil)
	if client.MathPrefilterEnabled() {
		math := filingaudit.BuildMathPrefilter(sample.docs, plan)
		plan = append(plan, math.Subchecks...)
		ctx = filingaudit.WithMathPrefilterResults(ctx, math)
	}
	var usage modelMetrics
	ctx = observedModelContext(ctx, client.ModelBatchLimits(), &usage)
	batch, finished := assessTextStages(ctx, client, sample.docs, unit, &usage)
	checks := batch.Checks
	if len(checks) == 0 {
		checks = filingaudit.Evaluate(sample.docs, unit, asOf)
	}
	coverage, conclusions := publishAudit(sample.docs, plan, checks, batch, finished, level, client.EvidenceLocationEnabled())
	usage.QualityBeforeReview = qualityAdvisoryCount(batch.Quality)
	usage.QualityAfterReview = qualityAdvisoryCount(coverage.Quality)
	result := scoreCaseWithModel(sample.id, sample.labels, conclusions, usage.phaseReceipt)
	if (!finished || usage.Quality != "complete") && result.Verdict == "passed" {
		result.Verdict = "partial"
	}
	result.CoverageStatus = coverage.Status
	result.Model, result.ModelCalls = &usage, usage.Calls
	result.ParseElapsedMS = milliseconds(sample.parseElapsed)
	result.AuditElapsedMS = milliseconds(time.Since(started))
	result.ElapsedMS = result.ParseElapsedMS + result.AuditElapsedMS
	return result
}

// qualityAdvisoryCount 用途 统计同一批质量回执在终审前后的建议数。
// 参数 quality 为当前阶段的结构化质量审核结果。
// 返回值 建议关注的条数。
func qualityAdvisoryCount(quality *filingaudit.QualityReview) int {
	if quality == nil {
		return 0
	}
	count := 0
	for _, finding := range quality.Findings {
		if finding.Severity == "advisory" {
			count++
		}
	}
	return count
}

// assessTextStages 用途 顺序执行独立合规及质量阶段，保存失败信息和实际有效部分。
// 参数 ctx、client、docs、unit 和 stats 分别为带预算上下文、模型、纯文本材料、名录和计量。
// 返回值 可发布的模型阶段结果及合规阶段是否完整。
func assessTextStages(ctx context.Context, client *filingaudit.DeepSeek, docs []filingaudit.Document,
	unit filingaudit.Unit, stats *modelMetrics,
) (filingaudit.BatchResult, bool) {
	started := time.Now()
	reviewCtx, cancel := context.WithTimeout(ctx, 75*time.Second)
	batch, err := client.AssessBatch(reviewCtx, docs, unit, nil)
	cancel()
	if err == nil {
		err = batch.RecoverableReviewGap()
	}
	finished := err == nil && len(batch.Checks) != 0
	stats.Semantic, stats.SemanticIssue = "complete", ""
	if !finished {
		stats.Semantic, stats.SemanticIssue = "partial", modelIssue(err)
	}
	stats.SemanticMS = milliseconds(time.Since(started))

	started = time.Now()
	qualityCtx, cancel := context.WithTimeout(ctx, 90*time.Second)
	quality, err := client.ReviewQuality(qualityCtx, docs)
	cancel()
	stats.Quality, stats.QualityMS = quality.Status, milliseconds(time.Since(started))
	if stats.Quality != "complete" {
		stats.QualityIssue = modelIssue(err)
	}
	batch.Quality = &quality
	return batch, finished
}

// observedModelContext 用途 按配置限制整案发送量并收集不含模型原文的实际计量。
// 参数 ctx、limits、stats 为运行上下文、单案模型预算和当前样本模型统计。
// 返回值 包含预算闸门及使用观察器的模型上下文。
func observedModelContext(ctx context.Context, limits filingaudit.ModelBatchLimits, stats *modelMetrics) context.Context {
	var reservedCalls, reservedTokens int64
	ctx = filingaudit.WithModelRequestGate(ctx, func(_ context.Context, tokens int64) error {
		if reservedCalls >= limits.Calls {
			return filingaudit.ErrModelCallBudget
		}
		if tokens > limits.Tokens-reservedTokens {
			return filingaudit.ErrModelTokenBudget
		}
		reservedCalls++
		reservedTokens += tokens
		return nil
	})
	var mutex sync.Mutex
	return filingaudit.WithUsageObserver(ctx, func(_ context.Context, usage filingaudit.Usage) {
		if usage.HTTPStatus == 0 && (usage.Trace == nil || usage.Trace.RequestSentUnixMS == 0) {
			return
		}
		mutex.Lock()
		defer mutex.Unlock()
		stats.Calls++
		if usage.FinishReason == "length" {
			stats.LengthStops++
		}
		if usage.Outcome == "success" {
			stats.Successful++
		} else {
			stats.Failed++
		}
		if usage.Reported {
			stats.UsageReported++
			stats.PromptTokens += usage.PromptTokens
			stats.ResponseTokens += usage.CompletionTokens
			stats.ReasoningTokens += usage.ReasoningTokens
		}
		if usage.CacheReported {
			stats.CacheReported++
			stats.CacheHitTokens += usage.CacheHitTokens
			stats.CacheMissTokens += usage.CacheMissTokens
		}
	})
}

// modelIssue 用途 把执行错误转换为可公开的简短原因，避免保存供应商正文。
// 参数 err 为模型或回执校验错误。
// 返回值 已知的生产错误说明或未完整交回结论的提示。
func modelIssue(err error) string {
	if err != nil {
		if reason := filingaudit.ModelFailureMessage(err); reason != "" {
			return reason
		}
	}
	return "模型阶段未交回完整可验证结果"
}

// milliseconds 用途 转换微秒精度的墙钟时间。
// 参数 elapsed 为实测时间差。
// 返回值 以毫秒表达的耗时。
func milliseconds(elapsed time.Duration) float64 {
	return float64(elapsed.Microseconds()) / 1000
}
