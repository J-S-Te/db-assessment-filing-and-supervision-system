package filingaudit

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// DeepSeekConfig 承载可调整的 DeepSeek 预审参数，不含凭据。
type DeepSeekConfig struct {
	SupportsSeed                      bool                `json:"supports_seed,omitempty"`
	BaseURL                           string              `json:"-"`
	VisionModel                       string              `json:"vision_model,omitempty"`
	Model                             string              `json:"model"`
	ReasoningEffort                   string              `json:"reasoning_effort"`
	DocumentReasoningEffort           string              `json:"document_reasoning_effort"`
	SummaryReasoningEffort            string              `json:"summary_reasoning_effort,omitempty"`
	IncludeImages                     bool                `json:"include_images"` // 历史配置兼容，视觉只读取明确批准的区域。
	VisionRegions                     []VisionRegion      `json:"vision_regions,omitempty"`
	TimeoutSeconds                    int                 `json:"timeout_seconds"`
	SummaryTimeoutSeconds             int                 `json:"summary_timeout_seconds,omitempty"`
	MaxTokens                         int                 `json:"max_tokens"`
	ReportMaxTokens                   int                 `json:"report_max_tokens,omitempty"`
	SummaryMaxTokens                  int                 `json:"summary_max_tokens,omitempty"`
	RetryMaxTokens                    int                 `json:"retry_max_tokens,omitempty"`
	MaxBatchModelCalls                int64               `json:"max_batch_model_calls,omitempty"`
	MaxBatchTokens                    int64               `json:"max_batch_tokens,omitempty"`
	ReuseVerifiedGradeEvidence        bool                `json:"reuse_verified_grade_evidence,omitempty"`
	ReuseExactWindowWork              bool                `json:"reuse_exact_window_work,omitempty"`
	RequireGradeObligationReceipts    bool                `json:"require_grade_obligation_receipts,omitempty"`
	TrialWindowOutputBudget           bool                `json:"trial_window_output_budget,omitempty"`
	TrialWindowRelationships          bool                `json:"trial_window_relationships,omitempty"`
	OptimizeTerminalSummary           bool                `json:"optimize_terminal_summary,omitempty"`
	TerminalCodeMerge                 bool                `json:"terminal_code_merge,omitempty"`
	SemanticSectionBundles            bool                `json:"semantic_section_bundles,omitempty"`
	SemanticRequest                   DeepSeekStageConfig `json:"semantic_request,omitzero"`
	QualityRequest                    DeepSeekStageConfig `json:"quality_request,omitzero"`
	PruneLocalRules                   bool                `json:"prune_local_rules,omitempty"`
	EnableMathPrefilter               bool                `json:"enable_math_prefilter,omitempty"`
	ObjectScopedSources               bool                `json:"object_scoped_sources,omitempty"`
	ObserveSourceReads                bool                `json:"observe_source_reads,omitempty"`
	SemanticQuality                   bool                `json:"semantic_quality,omitempty"`
	RequireTerminalObligationReceipts bool                `json:"require_terminal_obligation_receipts,omitempty"`
	GlobalModelConcurrency            int                 `json:"global_model_concurrency,omitempty"`
	CaseModelConcurrency              int                 `json:"case_model_concurrency,omitempty"`
	// caseConcurrencyExplicit 记录部署方是否显式给出单案并发，供生产默认值判断。
	caseConcurrencyExplicit      bool
	IndependentReviewConcurrency int  `json:"independent_review_concurrency,omitempty"`
	OverlapReviewStages          bool `json:"overlap_review_stages,omitempty"`
	ReuseStableArtifacts         bool `json:"reuse_stable_artifacts,omitempty"`
	LocateEvidence               bool `json:"locate_evidence,omitempty"`
	maxTokensExplicit            bool
	semanticBundlesExplicit      bool
}

// DeepSeekStageConfig 保存阶段的模型思考模式和包含推理内容的输出总额度。
type DeepSeekStageConfig struct {
	Thinking        string `json:"thinking,omitempty"`
	ReasoningEffort string `json:"reasoning_effort,omitempty"`
	MaxTokens       int    `json:"max_tokens,omitempty"`
}

const stageMinOutputTokens = 4096

type deepSeekFile struct {
	DeepSeekConfig
	APIKey              string `json:"api_key"`
	MaxBatchConcurrency *int   `json:"max_batch_concurrency,omitempty"`
}

const LocalDeepSeekConfig = "./config/filing-audit.deepseek.local.json"

// DefaultCaseModelConcurrency 是生产装配未显式配置单案并发时的默认值。
const DefaultCaseModelConcurrency = 4

// LoadDeepSeek 读取指定配置并用运行时凭据构造客户端。
// 参数 path 为可选配置文件位置，key 为进程环境中的 DeepSeek API 密钥，
// 显式路径经 checkDeepSeekConfigPath 校验为不含 .. 分量的 JSON 文件。
// 返回值 已配置的客户端，未启用时为空，配置异常时为错误。
func LoadDeepSeek(path, key string) (*DeepSeek, error) {
	if strings.TrimSpace(path) == "" {
		path = LocalDeepSeekConfig
	}
	if err := checkDeepSeekConfigPath(path); err != nil {
		return nil, err
	}
	config := deepSeekFile{DeepSeekConfig: defaultDeepSeekConfig()}
	root, rootErr := os.OpenRoot(filepath.Dir(path))
	if rootErr != nil {
		if !errors.Is(rootErr, os.ErrNotExist) || path != LocalDeepSeekConfig {
			return nil, errors.New("无法读取 DeepSeek 预审配置文件")
		}
	} else {
		defer root.Close()
		file, err := root.Open(filepath.Base(path))
		if err == nil {
			defer file.Close()
			config, err = readDeepSeekConfig(file)
			if err != nil {
				return nil, err
			}
		} else if !errors.Is(err, os.ErrNotExist) || path != LocalDeepSeekConfig {
			return nil, errors.New("无法读取 DeepSeek 预审配置文件")
		}
	}
	key = strings.TrimSpace(key)
	if key == "" {
		key = strings.TrimSpace(config.APIKey)
	}
	if key == "" {
		return nil, nil
	}
	if strings.ContainsAny(key, "\r\n\x00") {
		return nil, errors.New("DeepSeek API Key 包含非法字符")
	}
	endpoint, err := configuredDeepSeekEndpoint(os.Getenv("DEEPSEEK_BASE_URL"))
	if err != nil {
		return nil, err
	}
	config.BaseURL = endpoint
	if vision := strings.TrimSpace(os.Getenv("DEEPSEEK_VISION_MODEL")); vision != "" {
		config.VisionModel = vision
	}
	if strings.ContainsAny(config.VisionModel, "\r\n\x00") {
		return nil, errors.New("DEEPSEEK_VISION_MODEL 包含非法字符")
	}
	return newDeepSeek(config.DeepSeekConfig, key), nil
}

// configuredDeepSeekEndpoint 用途 校验同账号的 OpenAI 兼容端点并补齐 Chat Completions 路径。
// 参数 base 为空值、HTTPS 基址或完整的 Chat Completions 端点。
// 返回值 受信部署配置中解析出的请求地址或配置错误。
func configuredDeepSeekEndpoint(base string) (string, error) {
	base = strings.TrimSpace(base)
	if base == "" {
		return "", nil
	}
	endpoint, err := url.Parse(base)
	if err != nil || endpoint.Scheme != "https" || endpoint.Hostname() == "" ||
		endpoint.User != nil || endpoint.RawQuery != "" || endpoint.Fragment != "" {
		return "", errors.New("DEEPSEEK_BASE_URL 必须为不含凭据、查询参数和片段的 HTTPS 地址")
	}
	endpoint.Path = strings.TrimRight(endpoint.Path, "/")
	if !strings.HasSuffix(endpoint.Path, "/chat/completions") {
		endpoint.Path += "/chat/completions"
	}
	return endpoint.String(), nil
}

// checkDeepSeekConfigPath 校验部署方显式指定的预审配置文件位置。
// 参数 path 为环境变量给出的配置路径，允许绝对路径或工作目录相对路径。
// 返回值 路径不含 .. 目录分量且指向 .json 文件时为 nil，否则为错误。
func checkDeepSeekConfigPath(path string) error {
	for _, element := range strings.FieldsFunc(path, func(char rune) bool {
		return char == '/' || char == '\\'
	}) {
		if element == ".." {
			return errors.New("DeepSeek 预审配置路径不允许包含 .. 目录分量")
		}
	}
	if strings.ToLower(filepath.Ext(path)) != ".json" {
		return errors.New("DeepSeek 预审配置路径须指向 .json 配置文件")
	}
	return nil
}

// defaultDeepSeekConfig 用途 提供仅设置运行时密钥时使用的预审参数。
// 参数 无。
// 返回值 DeepSeek 模型、思考档位、超时和输出长度的默认值。
func defaultDeepSeekConfig() DeepSeekConfig {
	return DeepSeekConfig{
		Model: "deepseek-flash", ReasoningEffort: "high", DocumentReasoningEffort: "high",
		TimeoutSeconds: 180, MaxTokens: 16384, GlobalModelConcurrency: 6,
		IncludeImages: true, EnableMathPrefilter: true,
	}
}

// readDeepSeekConfig 用途 校验可在官方请求中生效的模型和思考档位。
// 参数 source 为 JSON 配置文件内容。
// 返回值 补齐默认值的配置，或静态配置错误。
func readDeepSeekConfig(source io.Reader) (deepSeekFile, error) {
	config := deepSeekFile{DeepSeekConfig: defaultDeepSeekConfig()}
	config.DocumentReasoningEffort = ""
	const maxConfigBytes = 64 << 10
	data, err := io.ReadAll(io.LimitReader(source, maxConfigBytes+1))
	if err != nil || len(data) > maxConfigBytes {
		return config, errors.New("DeepSeek 预审配置读取失败或超过 64 KiB")
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	var extra json.RawMessage
	if err := decoder.Decode(&config); err != nil || decoder.Decode(&extra) != io.EOF {
		return config, errors.New("DeepSeek 预审配置必须是一个 JSON 对象")
	}
	var output struct {
		MaxTokens              *int  `json:"max_tokens"`
		CaseModelConcurrency   *int  `json:"case_model_concurrency"`
		SemanticSectionBundles *bool `json:"semantic_section_bundles"`
		EnableMathPrefilter    *bool `json:"enable_math_prefilter"`
	}
	// 严格解析已完成。独立识别字段是否显式给出，保留相同数值时的部署语义。
	if err := json.Unmarshal(data, &output); err != nil {
		return config, errors.New("DeepSeek 预审输出配置无法读取")
	}
	config.maxTokensExplicit = output.MaxTokens != nil
	config.caseConcurrencyExplicit = output.CaseModelConcurrency != nil
	config.semanticBundlesExplicit = output.SemanticSectionBundles != nil
	if output.EnableMathPrefilter != nil {
		config.EnableMathPrefilter = *output.EnableMathPrefilter
	}
	if err := validateVisionRegions(config.VisionRegions); err != nil {
		return config, err
	}
	if config.Model != "deepseek-flash" {
		return config, errors.New("DeepSeek-V4.1-Flash 的 API 模型标识是 deepseek-flash")
	}
	config.ReasoningEffort = strings.ToLower(strings.TrimSpace(config.ReasoningEffort))
	config.DocumentReasoningEffort = strings.ToLower(strings.TrimSpace(config.DocumentReasoningEffort))
	if config.DocumentReasoningEffort == "" {
		config.DocumentReasoningEffort = config.ReasoningEffort
	}
	config.SummaryReasoningEffort = strings.ToLower(strings.TrimSpace(config.SummaryReasoningEffort))
	if !validReasoningEffort(config.ReasoningEffort) || !validReasoningEffort(config.DocumentReasoningEffort) ||
		config.SummaryReasoningEffort != "" && !validReasoningEffort(config.SummaryReasoningEffort) {
		return config, errors.New("DeepSeek reasoning_effort、document_reasoning_effort 和 summary_reasoning_effort 只接受 none、low、high 或 max")
	}
	if config.TimeoutSeconds < 5 || config.TimeoutSeconds > 900 || config.MaxTokens < 2048 ||
		config.MaxTokens > 393216 {
		return config, errors.New("DeepSeek timeout_seconds 须为 5–900，max_tokens 须为 2048–393216")
	}
	if config.SummaryTimeoutSeconds != 0 && (config.SummaryTimeoutSeconds < 15 || config.SummaryTimeoutSeconds > 900) {
		return config, errors.New("DeepSeek summary_timeout_seconds 须为 0 或 15–900")
	}
	for _, budget := range []int{config.ReportMaxTokens, config.SummaryMaxTokens, config.RetryMaxTokens} {
		if budget != 0 && (budget < 2048 || budget > 393216) {
			return config, errors.New("DeepSeek 分阶段输出上限须为 2048–393216")
		}
	}
	for _, stage := range []struct {
		name  string
		value *DeepSeekStageConfig
	}{{"semantic_request", &config.SemanticRequest}, {"quality_request", &config.QualityRequest}} {
		if err := stage.value.validate(); err != nil {
			return config, errors.New("DeepSeek " + stage.name + ": " + err.Error())
		}
	}
	if config.MaxBatchModelCalls < 0 || config.MaxBatchTokens < 0 {
		return config, errors.New("DeepSeek 整案请求次数和 token 上限不能为负数")
	}
	if config.GlobalModelConcurrency < 0 {
		return config, errors.New("DeepSeek 全局并发上限不能为负数")
	}
	if config.IndependentReviewConcurrency < 0 || config.IndependentReviewConcurrency > 4 {
		return config, errors.New("DeepSeek independent_review_concurrency 只接受 0（全部规则组并发）或 1–4")
	}
	if config.CaseModelConcurrency < 0 || config.CaseModelConcurrency > 4 {
		return config, errors.New("DeepSeek case_model_concurrency 只接受 0（不限制单案）或 1–4")
	}
	if limit := config.MaxBatchConcurrency; limit != nil {
		if *limit < 1 || *limit > maxBatchConcurrency {
			return config, errors.New("DeepSeek max_batch_concurrency 只接受 1–5")
		}
		if config.caseConcurrencyExplicit && config.CaseModelConcurrency != *limit {
			return config, errors.New("DeepSeek max_batch_concurrency 和 case_model_concurrency 的显式配置值不一致")
		}
		config.CaseModelConcurrency, config.caseConcurrencyExplicit = *limit, true
	}
	return config, nil
}

// validate 用途 归一化并校验单阶段的 OpenAI 兼容请求选项。
// 参数 无。
// 返回值 非法档位、矛盾设定或不满足阶段预算的配置错误。
func (stage *DeepSeekStageConfig) validate() error {
	stage.Thinking = strings.ToLower(strings.TrimSpace(stage.Thinking))
	stage.ReasoningEffort = strings.ToLower(strings.TrimSpace(stage.ReasoningEffort))
	if stage.Thinking != "" && stage.Thinking != "enabled" && stage.Thinking != "disabled" {
		return errors.New("thinking 只接受 enabled 或 disabled")
	}
	if stage.ReasoningEffort != "" && stage.ReasoningEffort != "medium" &&
		!validReasoningEffort(stage.ReasoningEffort) {
		return errors.New("reasoning_effort 只接受 none、low、medium、high 或 max")
	}
	if stage.Thinking == "enabled" && stage.ReasoningEffort == "none" ||
		stage.Thinking == "disabled" && stage.ReasoningEffort != "" && stage.ReasoningEffort != "none" {
		return errors.New("thinking 与 reasoning_effort 冲突")
	}
	if stage.MaxTokens != 0 && (stage.MaxTokens < stageMinOutputTokens || stage.MaxTokens > 393216) {
		return errors.New("max_tokens 须为 4096–393216，省略时使用阶段默认值")
	}
	return nil
}

// independentReviewLimit 用途 读取单批独立审核可并行执行的模型请求数。
// 参数 无。
// 返回值 本批已按材料量确定的名额；尚未确定时为配置的固定名额，未配置时为现行默认名额。
func (d *DeepSeek) independentReviewLimit() int {
	// 零表示不限制单份材料的规则组并行数，由全局供应商名额控制实际并发。
	return d.config.IndependentReviewConcurrency
}

// validReasoningEffort 用途 检查配置是否使用模型支持的推理档位。
// 参数 effort 为已去除空白并转为小写的档位。
// 返回值 支持该档位时为真。
func validReasoningEffort(effort string) bool {
	switch effort {
	case "none", "low", "high", "max":
		return true
	default:
		return false
	}
}

// reviewProfileInput 汇总会改变审核判断的配置、规则目录和正式提示文本。
type reviewProfileInput struct {
	Config  DeepSeekConfig `json:"config"`
	Rules   []Rule         `json:"rules"`
	Prompts string         `json:"prompts"`
}

// reviewPromptMaterial 汇集会改变判断结果的正式提示文本。
// 参数 无。
// 返回值 供档案指纹使用的稳定文本。
func reviewPromptMaterial() string {
	return strings.Join([]string{
		auditSystemPrompt, serverComparisonPrompt, localAuditScopePrompt,
		filingFormReviewPrompt, filingIndustryPrompt, classificationReportReviewPrompt,
	}, "\x00")
}

// Profile 用途 生成用于材料预审缓存的参数指纹。
// 参数 无。
// 返回值 随规则目录、提示文本或模型参数变化的标识。
func (d *DeepSeek) Profile() string { return d.profileWithRules(Rules()) }

// profileWithRules 用途 按给定规则目录生成审核档案指纹。
// 参数 rules 为本次参与判断的规则目录。
// 返回值 随规则、提示文本、模型参数和图像协议变化的标识。
func (d *DeepSeek) profileWithRules(rules []Rule) string {
	config := d.config
	// 调度预算影响允许发出的请求，已核验判断的复用条件不随额度变化。
	config.MaxBatchModelCalls, config.MaxBatchTokens = 0, 0
	config.GlobalModelConcurrency = 0
	config.CaseModelConcurrency = 0
	config.IndependentReviewConcurrency = 0
	config.EnableMathPrefilter = false
	// 引文回查仅标注终审输出，保留旧批次及模型检查点的档案指纹。
	config.LocateEvidence = false
	prompts := reviewPromptMaterial() + "\x00" + checkpointProtocol
	if config.SemanticSectionBundles {
		prompts += "\x00" + semanticBundlePrompt + "\x00" + semanticDefaultReasoningEffort
		if d.productionSemantic {
			prompts += "\x00" + semanticCompactPrompt + "\x00" + string(embeddedAuditMatrix) + "\x00" +
				d.config.BaseURL + "\x00" + d.config.VisionModel
		}
	}
	if d.TargetVisionEnabled() {
		// 目标图提示词参与指纹，旧版视觉缺口不能覆盖新契约的核验结果。
		prompts += "\x00" + topologyVisionInstructions
	}
	if config.SemanticQuality {
		prompts += "\x00" + qualityWindowPrompt + "\x00" + qualityDefaultReasoningEffort
	}
	raw, _ := json.Marshal(reviewProfileInput{Config: config, Rules: rules, Prompts: prompts})
	if d.imageTextVersion != "" {
		raw = append(raw, '\n')
		raw = append(raw, originalImageTextProtocol...)
		raw = append(raw, '\n')
		raw = append(raw, d.imageTextVersion...)
	}
	digest := sha256.Sum256(raw)
	return "deepseek-" + hex.EncodeToString(digest[:])
}

// MathPrefilterEnabled 用途 返回数学前置总开关，供预审服务在模型调用前接线。
func (d *DeepSeek) MathPrefilterEnabled() bool { return d != nil && d.config.EnableMathPrefilter }

// EvidenceLocationEnabled 用途 报告当前预审是否显式开启终审引文回查。
// 参数 无。
// 返回值 启用终审引文标注时为真。
func (d *DeepSeek) EvidenceLocationEnabled() bool { return d.config.LocateEvidence }

// Timeout 返回一次 DeepSeek API 调用允许的最长时长。
// 参数 无。
// 返回值 配置中已校验的调用期限。
func (d *DeepSeek) Timeout() time.Duration {
	if d.productionSemantic {
		return semanticRequestTimeout
	}
	return time.Duration(d.config.TimeoutSeconds) * time.Second
}

// SemanticBundlesEnabled 用途 告知服务器是否需要为当前审核协议预提取材料。
// 参数 无。
// 返回值 只有启用语义包的有效模型配置才返回真。
func (d *DeepSeek) SemanticBundlesEnabled() bool {
	return d != nil && d.config.SemanticSectionBundles
}

// WithDefaultSemanticBundles 用途 配置管理服务的严格语义审核及生产模型预算。
// 参数 无，使用配置中明确关闭语义包的值及进程级模型名额。
// 返回值 严格通道的客户端副本，或已关闭语义包的原客户端。
func (d *DeepSeek) WithDefaultSemanticBundles() *DeepSeek {
	if d == nil || d.productionSemantic ||
		(d.config.semanticBundlesExplicit && !d.config.SemanticSectionBundles) {
		return d
	}
	configured := *d
	configured.productionSemantic = true
	configured.config.SemanticSectionBundles = true
	limit := semanticBundleConcurrency
	if d.config.caseConcurrencyExplicit && d.config.CaseModelConcurrency > 0 {
		limit = min(d.config.CaseModelConcurrency, maxBatchConcurrency)
	}
	configured.config.CaseModelConcurrency = limit
	configured.provider = newProviderAdmissionForCase(d.config.GlobalModelConcurrency, limit)
	client := *d.client
	client.Timeout = semanticRequestTimeout
	configured.client = &client
	return &configured
}
