package aireview

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const tenantID = "grade-business"
const maxResultBytes = 200 << 20
const maxResultArchiveBytes = 512 << 20

type CLIConfig struct {
	ParserBinary     string `json:"parserBinary"`
	ParserContract   string `json:"parserContract,omitempty"`
	WatermarkBinary  string `json:"watermarkBinary,omitempty"`
	TemplateDir      string `json:"templateDir,omitempty"`
	ReviewerBinary   string `json:"reviewerBinary"`
	MinerUConfig     string `json:"mineruConfig,omitempty"`
	PaddleConfig     string `json:"paddleConfig,omitempty"`
	ReviewerConfig   string `json:"reviewerConfig,omitempty"`
	ReviewerRulepack string `json:"reviewerRulepack,omitempty"`
	Python           string `json:"python,omitempty"`
	ParserModelEnv   string `json:"parserModelEnv,omitempty"`
	ReviewerModelEnv string `json:"reviewerModelEnv,omitempty"`
	ProcessingNotice string `json:"processingNotice"`
	TimeoutSeconds   int    `json:"timeoutSeconds"`
	MaxPages         int    `json:"maxPages"`
	ParserCalls      int    `json:"parserCalls"`
	ReviewCalls      int    `json:"reviewCalls"`
	MaxTokens        int    `json:"maxTokens"`
}

// CLIEngine 只运行运维指定的正式可执行文件，配置摘要在服务启动时冻结。
type CLIEngine struct {
	config       CLIConfig
	profile      string
	files        map[string]string
	reviewConfig map[string]json.RawMessage
	ruleTitles   map[string]string
}

// LoadEngine 用途：读取显式部署配置，核验 CLI、预算及模型配置文件。
// 参数：path 为管理员提供的 JSON 路径；空路径表示尚未部署审核后端。
// 返回值：冻结依赖的执行器；路径、配置或资源不合法时返回无敏感信息的错误。
func LoadEngine(path string) (*CLIEngine, error) {
	if path == "" {
		return nil, nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, errors.New("无法读取报告审核配置")
	}
	cfg := CLIConfig{ParserContract: "dbdp-parsed-report-29", TimeoutSeconds: 3600, MaxPages: 1000, ParserCalls: 128, ReviewCalls: 64, MaxTokens: 1000000}
	decoder := json.NewDecoder(strings.NewReader(string(raw)))
	decoder.DisallowUnknownFields()
	if err = decoder.Decode(&cfg); err != nil {
		return nil, errors.New("报告审核配置字段无效")
	}
	if decoder.Decode(new(any)) != io.EOF {
		return nil, errors.New("报告审核配置必须只有一个 JSON 对象")
	}
	if !isReportContract(cfg.ParserContract) {
		return nil, errors.New("Parser 报告契约不受支持")
	}
	// Parser 用 -1 表示不限次，Reviewer 的次数和累计 token 用 0 表示不限。
	if cfg.TimeoutSeconds < 10 || cfg.TimeoutSeconds > 14400 ||
		cfg.MaxPages < 1 || cfg.MaxPages > 10000 ||
		(cfg.ParserCalls != -1 && (cfg.ParserCalls < 1 || cfg.ParserCalls > 10000)) ||
		cfg.ReviewCalls < 0 || cfg.ReviewCalls > 10000 ||
		(cfg.MaxTokens != 0 && (cfg.MaxTokens < 1000 || cfg.MaxTokens > 100000000)) ||
		cfg.ProcessingNotice == "" || len(cfg.ProcessingNotice) > 2048 {
		return nil, errors.New("报告审核期限、预算或数据处理说明无效")
	}
	base, _ := filepath.Abs(filepath.Dir(path))
	for _, field := range []*string{&cfg.ParserBinary, &cfg.WatermarkBinary, &cfg.ReviewerBinary, &cfg.MinerUConfig, &cfg.PaddleConfig, &cfg.ReviewerConfig, &cfg.Python, &cfg.ParserModelEnv, &cfg.ReviewerModelEnv, &cfg.TemplateDir} {
		if *field != "" && !filepath.IsAbs(*field) {
			*field = filepath.Join(base, *field)
		}
	}
	if isV2Contract(cfg.ParserContract) {
		return loadV2Engine(cfg)
	}
	engine := &CLIEngine{config: cfg, files: map[string]string{}}
	for _, name := range []string{cfg.ParserBinary, cfg.ReviewerBinary, cfg.MinerUConfig, cfg.ReviewerConfig, cfg.Python, cfg.ParserModelEnv, cfg.ReviewerModelEnv} {
		if name == "" {
			continue
		}
		file, err := os.Open(name)
		if err != nil {
			return nil, errors.New("报告审核依赖文件不可用")
		}
		info, statErr := file.Stat()
		sum, hashErr := hashReader(file)
		file.Close()
		if statErr != nil || !info.Mode().IsRegular() || hashErr != nil {
			return nil, errors.New("报告审核依赖文件格式无效")
		}
		if (name == cfg.ParserBinary || name == cfg.ReviewerBinary) && (info.Mode().Perm()&0111 == 0 || info.Mode().Perm()&0022 != 0) {
			return nil, errors.New("审核 CLI 必须可执行且不能由组或其他用户修改")
		}
		engine.files[name] = sum
	}
	if cfg.ParserBinary == "" || cfg.ReviewerBinary == "" || cfg.MinerUConfig == "" || cfg.ReviewerConfig == "" {
		return nil, errors.New("需要正式 Parser、Reviewer 和各自配置")
	}
	if err := validateMinerURoute(cfg.MinerUConfig); err != nil {
		return nil, err
	}
	if cfg.TemplateDir != "" {
		if err := filepath.WalkDir(cfg.TemplateDir, func(path string, entry fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if entry.IsDir() {
				return nil
			}
			if !entry.Type().IsRegular() {
				return errors.New("模板目录仅接受常规文件")
			}
			file, err := os.Open(path)
			if err != nil {
				return err
			}
			defer file.Close()
			sum, err := hashReader(file)
			if err == nil {
				engine.files[path] = sum
			}
			return err
		}); err != nil {
			return nil, errors.New("无法冻结 Parser 模板目录")
		}
		for _, required := range []string{"template-2025-binding.json", "template-2025-source-index.json"} {
			if engine.files[filepath.Join(cfg.TemplateDir, required)] == "" {
				return nil, errors.New("Parser 模板目录缺少绑定配置或来源索引")
			}
		}
	}
	reviewer, err := os.ReadFile(cfg.ReviewerConfig)
	if err != nil || json.Unmarshal(reviewer, &engine.reviewConfig) != nil || engine.reviewConfig == nil {
		return nil, errors.New("Reviewer 配置不是有效对象")
	}
	if cfg.ReviewerRulepack != "" {
		path := cfg.ReviewerRulepack
		if !filepath.IsAbs(path) {
			path = filepath.Join(base, path)
		}
		engine.ruleTitles, err = loadReviewRuleTitles(path)
		if err != nil {
			return nil, err
		}
	}
	// 将可信配置内的已知资源路径转为原目录下的绝对路径，避免任务目录改变解析语义。
	for _, key := range []string{"rulepack", "normative_basis_file", "review_methods_file"} {
		var value string
		if item := engine.reviewConfig[key]; item != nil {
			if json.Unmarshal(item, &value) != nil {
				return nil, errors.New("Reviewer 资源路径字段无效")
			}
			if value != "" {
				if !filepath.IsAbs(value) {
					value = filepath.Join(filepath.Dir(cfg.ReviewerConfig), value)
				}
				encoded, _ := json.Marshal(value)
				engine.reviewConfig[key] = encoded
				file, err := os.Open(value)
				if err != nil {
					return nil, errors.New("Reviewer 依据资源不可用")
				}
				sum, err := hashReader(file)
				file.Close()
				if err != nil {
					return nil, errors.New("Reviewer 依据资源不可读")
				}
				engine.files[value] = sum
			}
		}
	}
	// 展示文案不改变已冻结任务的审核身份。
	cfg.ReviewerRulepack = ""
	frozen, _ := json.Marshal(struct {
		Config CLIConfig
		Files  map[string]string
	}{cfg, engine.files})
	engine.profile = hashBytes(frozen)
	return engine, nil
}

// validateMinerURoute 确保审核运行器只使用主服务器去水印、GPU 初读的交接。
func validateMinerURoute(path string) error {
	var cfg struct {
		URL               string `json:"remote_url"`
		TokenFile         string `json:"remote_token_file"`
		PreprocessLocally bool   `json:"remote_preprocess_locally"`
		PreflightLocally  bool   `json:"remote_preflight_locally"`
		Watermark         struct {
			Mode string `json:"mode"`
		} `json:"watermark"`
	}
	raw, err := os.ReadFile(path)
	if err != nil || json.Unmarshal(raw, &cfg) != nil {
		return errors.New("无法读取审核用 MinerU 客户端配置")
	}
	remote, err := url.Parse(cfg.URL)
	if err != nil || remote.Hostname() == "" || (remote.Scheme != "https" && remote.Scheme != "http") ||
		remote.User != nil || cfg.TokenFile == "" || !cfg.PreprocessLocally || !cfg.PreflightLocally ||
		cfg.Watermark.Mode != "rust" {
		return errors.New("审核运行器要求主服务器 Rust 去水印、本地预检及受鉴权 GPU 初读")
	}
	host := remote.Hostname()
	if remote.Scheme == "http" && host != "localhost" && !net.ParseIP(host).IsLoopback() {
		return errors.New("GPU 初读的明文连接必须使用本机隧道")
	}
	tokenPath := cfg.TokenFile
	if !filepath.IsAbs(tokenPath) {
		tokenPath = filepath.Join(filepath.Dir(path), tokenPath)
	}
	file, err := os.Open(tokenPath)
	if err != nil {
		return errors.New("GPU 初读鉴权文件不可读")
	}
	defer file.Close()
	token, err := io.ReadAll(io.LimitReader(file, 4097))
	if err != nil || len(token) > 4096 || len(bytes.TrimSpace(token)) == 0 {
		return errors.New("GPU 初读鉴权文件无效")
	}
	return nil
}

// Profile 用途：返回代码、可信配置和依赖摘要组成的实际执行身份。
// 参数：无。
// 返回值：不包含凭据原文的 SHA-256。
func (e *CLIEngine) Profile() string { return e.profile }

// Capabilities 用途：描述已部署能力、调用额度及数据出站说明。
// 参数：无。
// 返回值：只含非敏感部署信息，按两套模型配置分别开放语义审核和全阶段审核。
func (e *CLIEngine) Capabilities() Capabilities {
	modes := []string{modeDeterministic}
	if e.config.ReviewerModelEnv != "" {
		modes = append(modes, modeSemantic)
		if e.config.ParserModelEnv != "" {
			modes = append(modes, modeFull)
		}
	}
	return Capabilities{Profile: e.profile, Enabled: true, Modes: modes, MaxPages: e.config.MaxPages, ParserCalls: e.config.ParserCalls, ReviewCalls: e.config.ReviewCalls, MaxTokens: e.config.MaxTokens, ProcessingNotice: e.config.ProcessingNotice}
}

func (e *CLIEngine) unchanged() error {
	for path, want := range e.files {
		file, err := os.Open(path)
		if err != nil {
			return ErrConflict
		}
		actual, err := hashReader(file)
		file.Close()
		if err != nil || actual != want {
			return ErrConflict
		}
	}
	return nil
}

func scopeFor(j Job) string { return "report/" + j.ReportID + "/source/" + j.SourceSHA256 }

// reviewerExecutionMode 将平台模式映射至 Reviewer 的正式执行模式。
func reviewerExecutionMode(mode string) string {
	if usesReviewModel(mode) {
		return "AUTHORIZED_REAL_MODEL_REVIEW"
	}
	return "OFFLINE_DETERMINISTIC"
}

// Execute 用途：在冻结原件上运行正式解析、审核和结果校验，保留私有运行工件。
// 参数：ctx 控制停止；in 为服务端任务路径；stage 在每个外部阶段前重新鉴权并登记状态。
// 返回值：已核对身份的正式结果，CLI 错误、依赖变化或引用异常时拒收。
// 约束：不使用 shell；不继承平台数据库凭据；需要的模型必须具有部署配置和本次任务授权。
func (e *CLIEngine) Execute(ctx context.Context, in Input, stage func(string) error) (Output, error) {
	if isV2Contract(e.config.ParserContract) {
		return e.executeV2(ctx, in, stage)
	}
	if !hasMode(e.Capabilities().Modes, in.Job.Mode) {
		return Output{}, ErrUnavailable
	}
	ctx, cancel := context.WithTimeout(ctx, time.Duration(e.config.TimeoutSeconds)*time.Second)
	defer cancel()
	if err := e.unchanged(); err != nil {
		return Output{}, err
	}
	parentPath := ""
	if in.ParentDirectory != "" {
		parentPath = filepath.Join(in.ParentDirectory, "result", "final-result.json")
		parent, err := os.Open(parentPath)
		if err != nil {
			return Output{}, ErrConflict
		}
		limited := &io.LimitedReader{R: parent, N: maxResultArchiveBytes + 1}
		digest, err := hashReader(limited)
		parent.Close()
		if err != nil || limited.N == 0 || in.ParentSHA256 == "" || digest != in.ParentSHA256 {
			return Output{}, ErrConflict
		}
	}
	original := filepath.Join(in.Directory, "original.pdf")
	file, err := os.Open(original)
	if err != nil {
		return Output{}, err
	}
	actual, err := hashReader(file)
	file.Close()
	if err != nil || actual != in.Job.SourceSHA256 {
		return Output{}, ErrConflict
	}
	if err = stage("PARSING"); err != nil {
		return Output{}, err
	}
	cfg := e.config
	args := []string{"parse", "-pages", in.Job.Pages, "-mineru-config", cfg.MinerUConfig, "-format", "json", "-timeout", fmt.Sprintf("%ds", cfg.TimeoutSeconds), "-model-calls", fmt.Sprint(cfg.ParserCalls), "-model-parallelism", "2", "-model-retries", "1"}
	if cfg.TemplateDir != "" {
		args = append(args, "-template-dir", cfg.TemplateDir)
	}
	if cfg.Python != "" {
		args = append(args, "-python", cfg.Python)
	}
	if in.Job.Mode == modeFull {
		args = append(args, "-model-env", cfg.ParserModelEnv)
	} else {
		args = append(args, "-multimodal=false")
	}
	args = append(args, original)
	publication := filepath.Join(in.Directory, "publication.json")
	if err = runCommand(ctx, cfg.ParserBinary, args, publication, filepath.Join(in.Directory, "parser.log"), 128<<20); err != nil {
		return Output{}, errors.New("正式 Parser 未完成")
	}
	file, err = os.Open(publication)
	if err != nil {
		return Output{}, err
	}
	publicationSHA, err := hashReader(file)
	file.Close()
	if err != nil {
		return Output{}, err
	}
	if err = e.unchanged(); err != nil {
		return Output{}, err
	}
	reviewConfig := map[string]json.RawMessage{}
	for key, value := range e.reviewConfig {
		reviewConfig[key] = value
	}
	mode := reviewerExecutionMode(in.Job.Mode)
	for key, value := range map[string]any{"tenant_id": tenantID, "access_scope": scopeFor(in.Job), "execution_mode": mode, "max_model_calls": cfg.ReviewCalls, "max_total_tokens": cfg.MaxTokens, "cache_dir": filepath.Join(in.Directory, "cache")} {
		encoded, _ := json.Marshal(value)
		reviewConfig[key] = encoded
	}
	encoded, _ := json.Marshal(reviewConfig)
	configPath := filepath.Join(in.Directory, "review-config.json")
	if err = os.WriteFile(configPath, encoded, 0600); err != nil {
		return Output{}, err
	}
	// 在任何审核模型调用前核对解析产物的原件绑定，再由正式 CLI 验证完整发布契约。
	parsed, err := readLimited(publication, 128<<20)
	if err != nil {
		return Output{}, err
	}
	var identity struct {
		Contract string `json:"contract"`
		Document struct {
			ID  string `json:"id"`
			SHA string `json:"sha256"`
		} `json:"document"`
	}
	if json.Unmarshal(parsed, &identity) != nil || identity.Contract != cfg.ParserContract || identity.Document.SHA != in.Job.SourceSHA256 || identity.Document.ID != "sha256:"+in.Job.SourceSHA256 {
		return Output{}, ErrConflict
	}
	if err = runCommand(ctx, cfg.ReviewerBinary, []string{"doctor", "--input", publication, "--config", configPath}, filepath.Join(in.Directory, "intake-verification.json"), filepath.Join(in.Directory, "intake-verification.log"), 1<<20); err != nil {
		return Output{}, errors.New("正式 Parser 发布未通过验入")
	}
	if err = stage("REVIEWING"); err != nil {
		return Output{}, err
	}
	resultDir := filepath.Join(in.Directory, "result")
	args = []string{"review-facts", "--input", publication, "--config", configPath, "--out", resultDir, "--execution-mode", mode, "--allow-gaps"}
	if usesReviewModel(in.Job.Mode) {
		args = append(args, "--env", cfg.ReviewerModelEnv)
	}
	if parentPath != "" {
		args = append(args, "--reassess-from", parentPath)
	}
	if err = runCommand(ctx, cfg.ReviewerBinary, args, filepath.Join(in.Directory, "review-receipt.json"), filepath.Join(in.Directory, "reviewer.log"), maxResultBytes); err != nil {
		return Output{}, errors.New("正式 Reviewer 未完成")
	}
	if err = stage("VALIDATING"); err != nil {
		return Output{}, err
	}
	archivePath := filepath.Join(resultDir, "final-result.json")
	info, err := os.Stat(archivePath)
	if err != nil {
		return Output{}, err
	}
	if !info.Mode().IsRegular() || info.Size() > maxResultArchiveBytes {
		return Output{}, ErrInput
	}
	if err = runCommand(ctx, cfg.ReviewerBinary, []string{"verify", "--run", resultDir}, filepath.Join(in.Directory, "verification.json"), filepath.Join(in.Directory, "verification.log"), 1<<20); err != nil {
		return Output{}, errors.New("正式结果验证未通过")
	}
	archive, err := os.Open(archivePath)
	if err != nil {
		return Output{}, err
	}
	defer archive.Close()
	raw, digest, err := readResultProjection(ctx, archive, maxResultArchiveBytes)
	if err != nil {
		return Output{}, err
	}
	if _, err = validateResult(raw, in.Job, publicationSHA, identity.Contract); err != nil {
		return Output{}, err
	}
	return Output{Result: raw, PublicationSHA256: publicationSHA, archiveSHA256: digest}, nil
}

// readResultProjection 用途：从通过正式校验的归档流式提取平台使用的账本与索引。
// 参数：ctx 控制取消，archive 为完整归档，maximum 为读取字节上限。
// 返回值：平台查询所需 JSON 和完整归档摘要；格式、大小或读流异常时返回错误。
func readResultProjection(ctx context.Context, archive io.Reader, maximum int64) ([]byte, string, error) {
	limited := &io.LimitedReader{R: archive, N: maximum + 1}
	digest := sha256.New()
	dec := json.NewDecoder(io.TeeReader(limited, digest))
	dec.UseNumber()
	token, err := dec.Token()
	if err != nil || token != json.Delim('{') {
		return nil, "", ErrInput
	}
	fields := map[string]json.RawMessage{}
	var bytesRead int
	for dec.More() {
		token, err := dec.Token()
		if err != nil {
			return nil, "", err
		}
		field := token.(string) // 对象值前的有效令牌只能是字段名。
		switch field {
		case "schema_version", "fixture_kind", "run_id", "status", "identity", "intake_identity",
			"evidence_index", "checks", "findings", "gaps", "model_requests", "metrics", "coverage",
			"versions", "limitations":
			var value json.RawMessage
			if err := dec.Decode(&value); err != nil {
				return nil, "", err
			}
			bytesRead += len(field) + len(value) + 4
			if bytesRead > maxResultBytes-2 {
				return nil, "", ErrInput
			}
			fields[field] = value
		default:
			if err := skipResultField(ctx, dec); err != nil {
				return nil, "", err
			}
		}
		if err := ctx.Err(); err != nil {
			return nil, "", err
		}
	}
	if _, err := dec.Token(); err != nil {
		return nil, "", err
	}
	var trailing any
	if err := dec.Decode(&trailing); err != io.EOF || limited.N == 0 {
		return nil, "", ErrInput
	}
	raw := make([]byte, 0, bytesRead+2)
	raw = append(raw, '{')
	for field, value := range fields {
		if len(raw) > 1 {
			raw = append(raw, ',')
		}
		raw = strconv.AppendQuote(raw, field)
		raw = append(raw, ':')
		raw = append(raw, value...)
	}
	raw = append(raw, '}')
	return raw, hex.EncodeToString(digest.Sum(nil)), nil
}

// skipResultField 读完仅归档的字段，避免为未查询的条目构造内存对象。
func skipResultField(ctx context.Context, dec *json.Decoder) error {
	depth := 0
	for {
		token, err := dec.Token()
		if err != nil {
			return err
		}
		switch token {
		case json.Delim('{'), json.Delim('['):
			depth++
		case json.Delim('}'), json.Delim(']'):
			depth--
		}
		if depth == 0 {
			return nil
		}
		if err := ctx.Err(); err != nil {
			return err
		}
	}
}

// reportPageCount 只读取冻结原件的物理页数，用于确认整份报告的实际范围。
func reportPageCount(ctx context.Context, path string) (int, error) {
	ctx, stop := context.WithTimeout(ctx, 10*time.Second)
	defer stop()
	cmd := exec.CommandContext(ctx, "pdfinfo", path)
	cmd.Env = []string{"LC_ALL=C"}
	var output bytes.Buffer
	cmd.Stdout = &limitWriter{&output, 64 << 10, stop}
	if err := cmd.Run(); err != nil {
		return 0, err
	}
	for _, line := range strings.Split(output.String(), "\n") {
		if count, ok := strings.CutPrefix(line, "Pages:"); ok {
			return strconv.Atoi(strings.TrimSpace(count))
		}
	}
	return 0, errors.New("PDF 未返回物理页数")
}

type limitWriter struct {
	file   io.Writer
	left   int64
	cancel context.CancelFunc
}

func (w *limitWriter) Write(raw []byte) (int, error) {
	if int64(len(raw)) > w.left {
		w.cancel()
		return 0, errors.New("CLI 输出超过限额")
	}
	n, err := w.file.Write(raw)
	w.left -= int64(n)
	return n, err
}

// runCommand 用途：在私有目录运行固定 CLI，隔离父进程凭据并限制输出。
// 参数：ctx 控制期限；binary、args 来自可信配置；两个路径为私有新工件；maximum 为 stdout 字节上限。
// 返回值：进程或持久化错误；取消时终止本次子进程组，不重试外部调用。
func runCommand(ctx context.Context, binary string, args []string, outPath, logPath string, maximum int64) error {
	out, err := os.OpenFile(outPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer out.Close()
	log, err := os.OpenFile(logPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer log.Close()
	child, stop := context.WithCancel(ctx)
	defer stop()
	cmd := exec.CommandContext(child, binary, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		if errors.Is(err, syscall.ESRCH) {
			return os.ErrProcessDone
		}
		return err
	}
	cmd.WaitDelay = 3 * time.Second
	cmd.Stdout = &limitWriter{out, maximum, stop}
	cmd.Stderr = &limitWriter{log, 8 << 20, stop}
	cmd.Dir = filepath.Dir(outPath)
	cmd.Env = []string{}
	// 子进程只从显式配置读取模型凭据，不继承平台数据库及其他业务密钥。
	for _, key := range []string{"PATH", "LANG", "LC_ALL", "SSL_CERT_FILE", "SSL_CERT_DIR", "SYSTEMROOT", "GOMEMLIMIT"} {
		if v, ok := os.LookupEnv(key); ok {
			cmd.Env = append(cmd.Env, key+"="+v)
		}
	}
	if err = cmd.Run(); err != nil {
		return err
	}
	if err = out.Sync(); err != nil {
		return err
	}
	return log.Sync()
}

func hashReader(reader io.Reader) (string, error) {
	h := sha256.New()
	if _, err := io.Copy(h, reader); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
func readLimited(path string, maximum int64) ([]byte, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	raw, err := io.ReadAll(io.LimitReader(file, maximum+1))
	if err != nil {
		return nil, err
	}
	if int64(len(raw)) > maximum {
		return nil, errors.New("审核产物超过限额")
	}
	return raw, nil
}

type finalIdentity struct {
	Tenant      string `json:"tenant_id"`
	Source      string `json:"source_sha256"`
	Publication string `json:"publication_sha256"`
	Report      string `json:"report_id"`
}
type anchor struct {
	ID    string `json:"id"`
	Kind  string `json:"source_kind"`
	SHA   string `json:"source_sha256"`
	Page  *int   `json:"page_no_1based"`
	Quote string `json:"quote"`
}
type ledgerItem struct {
	ID          string   `json:"instance_id"`
	Run         string   `json:"run_id"`
	Refs        []string `json:"source_refs"`
	CounterRefs []string `json:"counter_evidence_refs"`
	FindingIDs  []string `json:"finding_ids"`
}
type finalFinding struct {
	ID          string   `json:"finding_id"`
	Instance    string   `json:"instance_id"`
	Run         string   `json:"run_id"`
	Refs        []string `json:"source_refs"`
	CounterRefs []string `json:"counter_evidence_refs"`
}

// isReportContract 识别平台支持的正式页级报告契约。
func isReportContract(contract string) bool {
	switch contract {
	case v2ParserContract, "dbdp-parsed-report-29", "dbdp-parsed-report-30", "dbdp-parsed-report-31":
		return true
	default:
		return false
	}
}

// ValidateResult 用途：在 CLI 正式校验之外强制绑定平台任务、原件及引用集合。
// 参数：raw 为正式最终结果；job 为冻结任务；publicationSHA 为实际 Parser JSON 字节摘要。
// 返回值：实际完成状态；跨报告、未知引用或错误模式的结果拒收。
func ValidateResult(raw []byte, job Job, publicationSHA string) (string, error) {
	if isV2ReviewPayload(raw) {
		return validateV2Result(raw, job, publicationSHA)
	}
	return validateResult(raw, job, publicationSHA, "")
}

func validateResult(raw []byte, job Job, publicationSHA, expectedContract string) (string, error) {
	var doc struct {
		Schema   string        `json:"schema_version"`
		Run      string        `json:"run_id"`
		Status   string        `json:"status"`
		Identity finalIdentity `json:"identity"`
		Intake   struct {
			Contract    string `json:"publication_contract"`
			Source      string `json:"source_sha256"`
			Publication string `json:"publication_sha256"`
			Tenant      string `json:"tenant_id"`
			Scope       string `json:"access_scope"`
		} `json:"intake_identity"`
		Evidence struct {
			Scope   string   `json:"access_scope"`
			Anchors []anchor `json:"anchors"`
		} `json:"evidence_index"`
		Checks   []ledgerItem   `json:"checks"`
		Findings []finalFinding `json:"findings"`
		Metrics  struct {
			Mode string `json:"execution_mode"`
		} `json:"metrics"`
	}
	if len(raw) > maxResultBytes || json.Unmarshal(raw, &doc) != nil {
		return "", ErrInput
	}
	mode := reviewerExecutionMode(job.Mode)
	if doc.Schema != "lp-final-review-result-1" || doc.Run == "" || (doc.Status != "COMPLETED" && doc.Status != "COMPLETED_WITH_GAPS") || doc.Identity.Source != job.SourceSHA256 || doc.Identity.Report != job.SourceSHA256 || doc.Identity.Tenant != tenantID || doc.Identity.Publication != publicationSHA || !isReportContract(doc.Intake.Contract) || (expectedContract != "" && doc.Intake.Contract != expectedContract) || doc.Intake.Source != job.SourceSHA256 || doc.Intake.Publication != publicationSHA || doc.Intake.Tenant != tenantID || doc.Intake.Scope != scopeFor(job) || doc.Evidence.Scope != scopeFor(job) || doc.Metrics.Mode != mode || len(doc.Checks) == 0 {
		return "", ErrConflict
	}
	pages, _, err := ParsePages(job.Pages, 10000)
	if err != nil {
		return "", err
	}
	selected := map[int]bool{}
	for _, page := range pages {
		selected[page] = true
	}
	anchors := map[string]bool{}
	for _, a := range doc.Evidence.Anchors {
		if a.ID == "" || anchors[a.ID] {
			return "", ErrConflict
		}
		anchors[a.ID] = true
		if a.SHA == job.SourceSHA256 && a.Page != nil && !selected[*a.Page] {
			return "", ErrConflict
		}
		if strings.HasPrefix(a.Kind, "REPORT_") && a.SHA != job.SourceSHA256 {
			return "", ErrConflict
		}
	}
	refsValid := func(refs []string) bool {
		for _, id := range refs {
			if !anchors[id] {
				return false
			}
		}
		return true
	}
	checks := map[string]ledgerItem{}
	for _, check := range doc.Checks {
		if check.ID == "" || check.Run != doc.Run || !refsValid(check.Refs) || !refsValid(check.CounterRefs) {
			return "", ErrConflict
		}
		if _, ok := checks[check.ID]; ok {
			return "", ErrConflict
		}
		checks[check.ID] = check
	}
	found := map[string]bool{}
	for _, finding := range doc.Findings {
		check, ok := checks[finding.Instance]
		if !ok || finding.ID == "" || found[finding.ID] || finding.Run != doc.Run || !hasMode(check.FindingIDs, finding.ID) || !refsValid(finding.Refs) || !refsValid(finding.CounterRefs) {
			return "", ErrConflict
		}
		found[finding.ID] = true
	}
	for _, check := range checks {
		for _, id := range check.FindingIDs {
			if !found[id] {
				return "", ErrConflict
			}
		}
	}
	return doc.Status, nil
}
