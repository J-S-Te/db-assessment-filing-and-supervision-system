package aireview

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const (
	v2ParserContract = "dbdp-report-v2"
	v2ReviewContract = "dbdr-review-v2"
	maxPaddleObsBytes = 512 << 20 // 512 MiB 观测包上限
)

type paddleRouteConfig struct {
	URL            string `json:"url"`
	TokenFile      string `json:"token_file"`
	TimeoutSeconds int    `json:"timeout_seconds,omitempty"`
}

// isV2Contract 判断解析器契约是否为正式 v2（dbdp-report-v2）。
func isV2Contract(contract string) bool { return contract == v2ParserContract }

// validatePaddleRoute 校验远端 GPU PaddleOCR-VL 鉴权网关配置（仅允许 HTTPS 或本机回环隧道）。
func validatePaddleRoute(path string) (paddleRouteConfig, string, error) {
	var cfg paddleRouteConfig
	raw, err := os.ReadFile(path)
	if err != nil || json.Unmarshal(raw, &cfg) != nil {
		return cfg, "", errors.New("无法读取 PaddleOCR-VL 网关配置")
	}
	remote, err := url.Parse(strings.TrimSpace(cfg.URL))
	if err != nil || remote.Hostname() == "" || (remote.Scheme != "https" && remote.Scheme != "http") ||
		remote.User != nil || strings.TrimSpace(cfg.TokenFile) == "" {
		return cfg, "", errors.New("PaddleOCR-VL 网关配置无效，须提供受鉴权地址与令牌文件")
	}
	host := remote.Hostname()
	if remote.Scheme == "http" && host != "localhost" && !net.ParseIP(host).IsLoopback() {
		return cfg, "", errors.New("PaddleOCR-VL 明文连接必须使用本机隧道")
	}
	tokenPath := cfg.TokenFile
	if !filepath.IsAbs(tokenPath) {
		tokenPath = filepath.Join(filepath.Dir(path), tokenPath)
	}
	file, err := os.Open(tokenPath)
	if err != nil {
		return cfg, "", errors.New("PaddleOCR-VL 鉴权令牌文件不可读")
	}
	defer file.Close()
	token, err := io.ReadAll(io.LimitReader(file, 4097))
	if err != nil || len(token) > 4096 || len(bytes.TrimSpace(token)) == 0 {
		return cfg, "", errors.New("PaddleOCR-VL 鉴权令牌无效")
	}
	if cfg.TimeoutSeconds <= 0 {
		cfg.TimeoutSeconds = 3600
	}
	return cfg, tokenPath, nil
}

// envHasAuthorizedFlag 检查只读 .env 文件中是否显式授权指定布尔开关（不返回任何密钥原文）。
func envHasAuthorizedFlag(path, key string) bool {
	if strings.TrimSpace(path) == "" {
		return false
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok || strings.TrimSpace(k) != key {
			continue
		}
		v = strings.Trim(strings.TrimSpace(v), `"'`)
		v = strings.ToLower(v)
		return v == "true" || v == "1" || v == "yes"
	}
	return false
}

// loadV2Engine 加载并核验 v2 解析器/审核器/去水印工具及 PaddleOCR-VL 网关配置。
// 为支持 CI/CD 经 current 软链热更新 v2 二进制，profile 冻结受控配置路径与配置摘要，
// 具体二进制版本在每次任务启动时经 EvalSymlinks 原子锁定至单一不可变发布目录。
func loadV2Engine(cfg CLIConfig) (*CLIEngine, error) {
	if cfg.ParserBinary == "" || cfg.ReviewerBinary == "" || cfg.WatermarkBinary == "" || cfg.PaddleConfig == "" {
		return nil, errors.New("v2 模式需要正式 dbparser2、lpreview2、pdf-watermark 与 PaddleOCR-VL 网关配置")
	}
	for _, bin := range []string{cfg.ParserBinary, cfg.ReviewerBinary, cfg.WatermarkBinary} {
		if _, err := resolveExecutable(bin); err != nil {
			return nil, err
		}
	}
	if _, _, err := validatePaddleRoute(cfg.PaddleConfig); err != nil {
		return nil, err
	}
	configFiles := map[string]string{}
	for _, path := range []string{cfg.PaddleConfig, cfg.Python, cfg.ParserModelEnv, cfg.ReviewerModelEnv} {
		if path == "" {
			continue
		}
		file, err := os.Open(path)
		if err != nil {
			return nil, errors.New("v2 报告审核配置或依赖文件不可用")
		}
		info, statErr := file.Stat()
		sum, hashErr := hashReader(file)
		file.Close()
		if statErr != nil || !info.Mode().IsRegular() || hashErr != nil {
			return nil, errors.New("v2 报告审核配置或依赖文件格式无效")
		}
		configFiles[path] = sum
	}
	frozen, _ := json.Marshal(struct {
		Config CLIConfig
		Files  map[string]string
	}{cfg, configFiles})
	return &CLIEngine{
		config:  cfg,
		profile: hashBytes(frozen),
		files:   configFiles,
	}, nil
}

// resolveExecutable 解析软链并校验可执行文件为常规文件且不可由组/其他用户改写。
func resolveExecutable(path string) (string, error) {
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", errors.New("审核 CLI 路径不可解析")
	}
	info, err := os.Stat(resolved)
	if err != nil || !info.Mode().IsRegular() {
		return "", errors.New("审核 CLI 必须为常规文件")
	}
	if info.Mode().Perm()&0111 == 0 || info.Mode().Perm()&0022 != 0 {
		return "", errors.New("审核 CLI 必须可执行且不能由组或其他用户修改")
	}
	return resolved, nil
}

// callPaddleGPU 将去水印后的阅读视图 PDF 经受鉴权通道送往远端 GPU PaddleOCR-VL，保存单成员 observation.zip。
func callPaddleGPU(ctx context.Context, paddleCfg paddleRouteConfig, tokenPath, pdfPath, outZipPath string) error {
	tokenRaw, err := os.ReadFile(tokenPath)
	if err != nil {
		return errors.New("无法读取 PaddleOCR-VL 鉴权令牌")
	}
	token := strings.TrimSpace(string(tokenRaw))
	pdfFile, err := os.Open(pdfPath)
	if err != nil {
		return err
	}
	defer pdfFile.Close()
	info, err := pdfFile.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() <= 0 {
		return errors.New("待解析 PDF 无效")
	}

	endpoint := strings.TrimRight(strings.TrimSpace(paddleCfg.URL), "/") + "/predict"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, pdfFile)
	if err != nil {
		return err
	}
	req.ContentLength = info.Size()
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/pdf")

	client := &http.Client{Timeout: time.Duration(paddleCfg.TimeoutSeconds) * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("调用远端 GPU PaddleOCR-VL 失败: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("远端 GPU PaddleOCR-VL 返回状态 %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	out, err := os.OpenFile(outZipPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	limited := &io.LimitedReader{R: resp.Body, N: maxPaddleObsBytes + 1}
	n, copyErr := io.Copy(out, limited)
	syncErr := out.Sync()
	closeErr := out.Close()
	if copyErr != nil || syncErr != nil || closeErr != nil || n == 0 || limited.N == 0 {
		_ = os.Remove(outZipPath)
		return errors.New("PaddleOCR-VL 观测产物无效或超过大小上限")
	}
	return nil
}

// runWatermarkStep 执行本地 Rust 去水印；普通与无打开密码权限加密 PDF 产出清洁视图，
// 退出码 10/11/12（需打开密码/混合 xref/数字签名）按策略安全回落原件。
func runWatermarkStep(ctx context.Context, wmBin, originalPDF, cleanTarget, receiptPath, logPath string) (string, error) {
	err := runCommand(ctx, wmBin, []string{originalPDF, cleanTarget, "--transient"}, receiptPath, logPath, 1<<20)
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) && (exitErr.ExitCode() == 10 || exitErr.ExitCode() == 11 || exitErr.ExitCode() == 12) {
			return originalPDF, nil
		}
		return "", errors.New("本地 PDF 去水印失败")
	}
	raw, err := readLimited(receiptPath, 1<<20)
	if err != nil {
		return "", err
	}
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	var receipt struct {
		EffectivePath string `json:"effective_path"`
	}
	if len(lines) == 0 || json.Unmarshal([]byte(lines[len(lines)-1]), &receipt) != nil || strings.TrimSpace(receipt.EffectivePath) == "" {
		return "", errors.New("去水印回执格式无效")
	}
	resolved, err := filepath.Abs(receipt.EffectivePath)
	if err != nil {
		return "", err
	}
	// 只接受原件本身或本次任务生成的 cleanTarget，拒绝任意外部路径。
	wantOriginal, _ := filepath.Abs(originalPDF)
	wantClean, _ := filepath.Abs(cleanTarget)
	if resolved != wantOriginal && resolved != wantClean {
		return "", ErrConflict
	}
	return resolved, nil
}

// executeV2 执行 v2 端到端链路：原件校验 → Rust 去水印 → GPU PaddleOCR-VL → dbparser2 → lpreview2 doctor/run/verify。
func (e *CLIEngine) executeV2(ctx context.Context, in Input, stage func(string) error) (Output, error) {
	if !hasMode(e.Capabilities().Modes, in.Job.Mode) {
		return Output{}, ErrUnavailable
	}
	ctx, cancel := context.WithTimeout(ctx, time.Duration(e.config.TimeoutSeconds)*time.Second)
	defer cancel()
	if err := e.unchanged(); err != nil {
		return Output{}, err
	}
	cfg := e.config
	wmBin, err := resolveExecutable(cfg.WatermarkBinary)
	if err != nil {
		return Output{}, err
	}
	parserBin, err := resolveExecutable(cfg.ParserBinary)
	if err != nil {
		return Output{}, err
	}
	reviewerBin, err := resolveExecutable(cfg.ReviewerBinary)
	if err != nil {
		return Output{}, err
	}
	paddleCfg, tokenPath, err := validatePaddleRoute(cfg.PaddleConfig)
	if err != nil {
		return Output{}, err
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

	// 1. 本地去水印生成阅读视图（普通与权限加密 PDF 均产出清晰无水印视图）
	cleanTarget := filepath.Join(in.Directory, "clean-view.pdf")
	effectivePDF, err := runWatermarkStep(
		ctx,
		wmBin,
		original,
		cleanTarget,
		filepath.Join(in.Directory, "watermark-receipt.json"),
		filepath.Join(in.Directory, "watermark.log"),
	)
	if err != nil {
		return Output{}, err
	}
	defer func() {
		if effectivePDF != original {
			_ = os.Remove(cleanTarget)
		}
	}()
	effFile, err := os.Open(effectivePDF)
	if err != nil {
		return Output{}, err
	}
	effectiveSHA, err := hashReader(effFile)
	effFile.Close()
	if err != nil {
		return Output{}, err
	}

	// 2. 将去水印阅读视图送往远端 GPU PaddleOCR-VL 产出单成员 observation.zip
	obsZip := filepath.Join(in.Directory, "observation.zip")
	if err = callPaddleGPU(ctx, paddleCfg, tokenPath, effectivePDF, obsZip); err != nil {
		return Output{}, err
	}

	// 3. 运行 dbparser2（同样使用去水印阅读视图，避免 VLM 渲页受水印干扰）
	publication := filepath.Join(in.Directory, "publication.json")
	parserArgs := []string{
		"-obs", obsZip,
		"-pdf", effectivePDF,
		"-format", "json",
		"-out", publication,
		"-timeout", fmt.Sprintf("%ds", cfg.TimeoutSeconds),
	}
	if in.Job.Mode == modeFull && cfg.ParserModelEnv != "" {
		parserArgs = append(parserArgs, "-model-env", cfg.ParserModelEnv)
	}
	extraPATH := ""
	if cfg.Python != "" {
		extraPATH = filepath.Dir(cfg.Python)
	}
	if err = runCommandWithPath(ctx, parserBin, parserArgs, filepath.Join(in.Directory, "parser.stdout"), filepath.Join(in.Directory, "parser.log"), 4<<20, extraPATH); err != nil {
		return Output{}, errors.New("正式 v2 解析器未完成")
	}
	pubFile, err := os.Open(publication)
	if err != nil {
		return Output{}, err
	}
	publicationSHA, err := hashReader(pubFile)
	pubFile.Close()
	if err != nil {
		return Output{}, err
	}

	parsedBytes, err := readLimited(publication, 128<<20)
	if err != nil {
		return Output{}, err
	}
	var parsedIdentity struct {
		Contract string `json:"contract"`
		Meta     struct {
			SourceSHA256 string `json:"source_sha256"`
		} `json:"meta"`
	}
	if json.Unmarshal(parsedBytes, &parsedIdentity) != nil ||
		parsedIdentity.Contract != v2ParserContract ||
		parsedIdentity.Meta.SourceSHA256 != effectiveSHA {
		return Output{}, ErrConflict
	}

	// 4. 运行 lpreview2 doctor 验入
	if err = runCommand(ctx, reviewerBin, []string{"doctor", "--input", publication}, filepath.Join(in.Directory, "intake-verification.json"), filepath.Join(in.Directory, "intake-verification.log"), 1<<20); err != nil {
		return Output{}, errors.New("正式 v2 解析发布未通过验入")
	}

	if err = stage("REVIEWING"); err != nil {
		return Output{}, err
	}

	// 5. 运行 lpreview2 run
	resultDir := filepath.Join(in.Directory, "result")
	reviewArgs := []string{
		"run",
		"--input", publication,
		"--pdf", effectivePDF,
		"--out", resultDir,
		"--tenant", tenantID,
		"--scope", scopeFor(in.Job),
		"--allow-gaps",
	}
	if cfg.Python != "" {
		reviewArgs = append(reviewArgs, "--python", cfg.Python)
	}
	if usesReviewModel(in.Job.Mode) && cfg.ReviewerModelEnv != "" {
		reviewArgs = append(reviewArgs,
			"--semantic",
			"--env", cfg.ReviewerModelEnv,
			"--cache-dir", filepath.Join(in.Directory, "cache"),
		)
		if envHasAuthorizedFlag(cfg.ReviewerModelEnv, "REVIEW_VISION_AUTHORIZED") {
			reviewArgs = append(reviewArgs, "--visual-verify")
		}
		if cfg.ReviewCalls > 0 {
			reviewArgs = append(reviewArgs, "--max-semantic-calls", strconv.Itoa(cfg.ReviewCalls))
		}
	}
	if err = runCommand(ctx, reviewerBin, reviewArgs, filepath.Join(in.Directory, "review-receipt.json"), filepath.Join(in.Directory, "reviewer.log"), 16<<20); err != nil {
		return Output{}, errors.New("正式 v2 审核器未完成")
	}

	if err = stage("VALIDATING"); err != nil {
		return Output{}, err
	}

	// 6. 运行 lpreview2 verify 独立核验
	if err = runCommand(ctx, reviewerBin, []string{"verify", "--run", resultDir}, filepath.Join(in.Directory, "verification.json"), filepath.Join(in.Directory, "verification.log"), 1<<20); err != nil {
		return Output{}, errors.New("正式 v2 审核结果核验未通过")
	}
	reviewPath := filepath.Join(resultDir, "review.json")
	reviewRaw, err := readLimited(reviewPath, maxResultBytes)
	if err != nil {
		return Output{}, err
	}
	archiveSHA := hashBytes(reviewRaw)

	// 在持久化投影中补充原件↔去水印视图双 SHA-256 绑定，磁盘上的 result/review.json 保持原样不变。
	stored, err := attachPlatformBinding(reviewRaw, v2PlatformBinding{
		OriginalSHA256:   in.Job.SourceSHA256,
		EffectiveSHA256:  effectiveSHA,
		WatermarkApplied: effectiveSHA != in.Job.SourceSHA256,
	})
	if err != nil {
		return Output{}, err
	}
	if _, err = validateV2Result(stored, in.Job, publicationSHA); err != nil {
		return Output{}, err
	}
	return Output{Result: stored, PublicationSHA256: publicationSHA, archiveSHA256: archiveSHA}, nil
}

// runCommandWithPath 与 runCommand 相同，支持将受控 Python 目录前置加入子进程 PATH。
func runCommandWithPath(ctx context.Context, binary string, args []string, outPath, logPath string, maximum int64, prependPATH string) error {
	if prependPATH == "" {
		return runCommand(ctx, binary, args, outPath, logPath, maximum)
	}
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
	basePath := os.Getenv("PATH")
	if basePath != "" {
		cmd.Env = append(cmd.Env, "PATH="+prependPATH+string(os.PathListSeparator)+basePath)
	} else {
		cmd.Env = append(cmd.Env, "PATH="+prependPATH)
	}
	for _, key := range []string{"LANG", "LC_ALL", "SSL_CERT_FILE", "SSL_CERT_DIR", "SYSTEMROOT", "GOMEMLIMIT"} {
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

type v2PlatformBinding struct {
	OriginalSHA256   string `json:"original_sha256"`
	EffectiveSHA256  string `json:"effective_sha256"`
	WatermarkApplied bool   `json:"watermark_applied"`
}

func attachPlatformBinding(reviewRaw []byte, binding v2PlatformBinding) ([]byte, error) {
	var top map[string]json.RawMessage
	if err := json.Unmarshal(reviewRaw, &top); err != nil || top == nil {
		return nil, ErrInput
	}
	encoded, err := json.Marshal(binding)
	if err != nil {
		return nil, err
	}
	top["platform_binding"] = encoded
	return json.Marshal(top)
}

type v2EvidenceRef struct {
	Path    string   `json:"path"`
	Pages   []int    `json:"pages,omitempty"`
	Quote   string   `json:"quote,omitempty"`
	Raw     string   `json:"raw,omitempty"`
	Origins []string `json:"origins,omitempty"`
	Status  string   `json:"status,omitempty"`
}

type v2CalculationProof struct {
	Formula           string `json:"formula"`
	Reported          string `json:"reported"`
	RecomputedExact   string `json:"recomputed_exact"`
	RecomputedDecimal string `json:"recomputed_decimal,omitempty"`
}

type v2Issue struct {
	IssueID            string              `json:"issue_id"`
	Severity           string              `json:"severity"`
	Source             string              `json:"source"`
	Domain             string              `json:"domain"`
	Code               string              `json:"code"`
	Title              string              `json:"title"`
	Summary            string              `json:"summary"`
	Observed           string              `json:"observed,omitempty"`
	Expected           string              `json:"expected,omitempty"`
	Calculation        *v2CalculationProof `json:"calculation,omitempty"`
	Evidences          []v2EvidenceRef     `json:"evidences"`
	SuggestedAction    string              `json:"suggested_action,omitempty"`
	VerificationStatus string              `json:"verification_status,omitempty"`
	VerificationNote   string              `json:"verification_note,omitempty"`
}

type v2ReviewQueueItem struct {
	ItemID             string          `json:"item_id"`
	Domain             string          `json:"domain"`
	Code               string          `json:"code"`
	Title              string          `json:"title"`
	Summary            string          `json:"summary"`
	OriginalSeverity   string          `json:"original_severity,omitempty"`
	Observed           string          `json:"observed,omitempty"`
	Expected           string          `json:"expected,omitempty"`
	VerificationStatus string          `json:"verification_status,omitempty"`
	VerificationNote   string          `json:"verification_note,omitempty"`
	Evidences          []v2EvidenceRef `json:"evidences"`
}

type v2Gap struct {
	GapID  string `json:"gap_id"`
	Kind   string `json:"kind"`
	Domain string `json:"domain"`
	Code   string `json:"code"`
	Path   string `json:"path,omitempty"`
	Pages  []int  `json:"pages,omitempty"`
	Reason string `json:"reason"`
}

type v2ReviewDoc struct {
	Contract        string             `json:"contract"`
	PlatformBinding *v2PlatformBinding `json:"platform_binding,omitempty"`
	Summary         *pageSummary       `json:"summary,omitempty"`
	Run             struct {
		RunID                 string `json:"run_id"`
		Status                string `json:"status"`
		ExecutionMode         string `json:"execution_mode"`
		TenantID              string `json:"tenant_id"`
		AccessScope           string `json:"access_scope"`
		InputContract         string `json:"input_contract"`
		InputSHA256           string `json:"input_sha256"`
		SourceSHA256          string `json:"source_sha256"`
		SemanticReviewEnabled bool   `json:"semantic_review_enabled"`
	} `json:"run"`
	Issues      []v2Issue           `json:"issues"`
	ReviewQueue []v2ReviewQueueItem `json:"review_queue"`
	Gaps        []v2Gap             `json:"gaps"`
}

// isV2ReviewPayload 判断存储结果 JSON 是否为 dbdr-review-v2 契约。
func isV2ReviewPayload(raw []byte) bool {
	var probe struct {
		Contract string `json:"contract"`
	}
	return json.Unmarshal(raw, &probe) == nil && probe.Contract == v2ReviewContract
}

// validateV2Result 强校验 dbdr-review-v2 结果的身份、原件/阅读视图双摘要绑定、执行模式与页码合法性。
func validateV2Result(raw []byte, job Job, publicationSHA string) (string, error) {
	if len(raw) > maxResultBytes {
		return "", ErrInput
	}
	var doc v2ReviewDoc
	if err := json.Unmarshal(raw, &doc); err != nil {
		return "", ErrInput
	}
	if doc.Contract != v2ReviewContract || doc.Run.RunID == "" ||
		(doc.Run.Status != "COMPLETED" && doc.Run.Status != "COMPLETED_WITH_GAPS") ||
		doc.Run.TenantID != tenantID || doc.Run.AccessScope != scopeFor(job) ||
		doc.Run.InputContract != v2ParserContract || doc.Run.InputSHA256 != publicationSHA {
		return "", ErrConflict
	}
	if doc.PlatformBinding != nil {
		if doc.PlatformBinding.OriginalSHA256 != job.SourceSHA256 ||
			doc.PlatformBinding.EffectiveSHA256 == "" ||
			doc.Run.SourceSHA256 != doc.PlatformBinding.EffectiveSHA256 {
			return "", ErrConflict
		}
	} else if doc.Run.SourceSHA256 != job.SourceSHA256 {
		return "", ErrConflict
	}
	if usesReviewModel(job.Mode) && !doc.Run.SemanticReviewEnabled {
		return "", ErrConflict
	}
	if job.Mode == modeDeterministic && doc.Run.SemanticReviewEnabled {
		return "", ErrConflict
	}
	pages, _, err := ParsePages(job.Pages, 10000)
	if err != nil {
		return "", err
	}
	selected := make(map[int]bool, len(pages))
	for _, p := range pages {
		selected[p] = true
	}
	checkEvidences := func(evs []v2EvidenceRef) bool {
		for _, ev := range evs {
			for _, p := range ev.Pages {
				if p < 1 || !selected[p] {
					return false
				}
			}
		}
		return true
	}
	seenIssue := map[string]bool{}
	for _, issue := range doc.Issues {
		if issue.IssueID == "" || seenIssue[issue.IssueID] || !checkEvidences(issue.Evidences) {
			return "", ErrConflict
		}
		seenIssue[issue.IssueID] = true
	}
	seenQueue := map[string]bool{}
	for _, item := range doc.ReviewQueue {
		if item.ItemID == "" || seenQueue[item.ItemID] || !checkEvidences(item.Evidences) {
			return "", ErrConflict
		}
		seenQueue[item.ItemID] = true
	}
	return doc.Run.Status, nil
}

func v2Priority(severity string) string {
	switch severity {
	case "SUBSTANTIVE_ERROR":
		return "P0"
	case "QUALITY_DEFECT":
		return "P1"
	case "ADVISORY":
		return "P2"
	default:
		return "P1"
	}
}

func collectV2PagesAndQuotes(evs []v2EvidenceRef, selected map[int]bool) (*int, []int, []pageQuote) {
	var primary *int
	pages := []int{}
	quotes := []pageQuote{}
	seenPages := map[int]bool{}
	seenQuotes := map[pageQuote]bool{}
	for _, ev := range evs {
		text := strings.TrimSpace(ev.Quote)
		if text == "" {
			text = strings.TrimSpace(ev.Raw)
		}
		var clipped string
		if text != "" {
			runes := []rune(text)
			clipped = string(runes[:min(160, len(runes))])
		}
		for _, p := range ev.Pages {
			if !selected[p] {
				continue
			}
			if primary == nil {
				v := p
				primary = &v
			}
			if !seenPages[p] {
				seenPages[p] = true
				pages = append(pages, p)
			}
			if clipped != "" {
				q := pageQuote{Page: p, Quote: clipped}
				if !seenQuotes[q] {
					seenQuotes[q] = true
					quotes = append(quotes, q)
				}
			}
		}
	}
	slices.Sort(pages)
	return primary, pages, quotes
}

func formatV2IssueReason(issue v2Issue) string {
	parts := []string{}
	if s := strings.TrimSpace(issue.Summary); s != "" {
		parts = append(parts, s)
	}
	if issue.Calculation != nil {
		calc := fmt.Sprintf("原报告值：%s；复算值：%s", issue.Calculation.Reported, issue.Calculation.RecomputedExact)
		if issue.Calculation.RecomputedDecimal != "" && issue.Calculation.RecomputedDecimal != issue.Calculation.RecomputedExact {
			calc += "（约 " + issue.Calculation.RecomputedDecimal + "）"
		}
		parts = append(parts, calc)
	} else {
		if obs := strings.TrimSpace(issue.Observed); obs != "" {
			parts = append(parts, "实印："+obs)
		}
		if exp := strings.TrimSpace(issue.Expected); exp != "" {
			parts = append(parts, "应为："+exp)
		}
	}
	if note := strings.TrimSpace(issue.VerificationNote); note != "" {
		parts = append(parts, "核证："+note)
	}
	return strings.Join(parts, "；")
}

func formatV2QueueReason(item v2ReviewQueueItem) string {
	parts := []string{}
	if s := strings.TrimSpace(item.Summary); s != "" {
		parts = append(parts, s)
	}
	if obs := strings.TrimSpace(item.Observed); obs != "" {
		parts = append(parts, "实印："+obs)
	}
	if exp := strings.TrimSpace(item.Expected); exp != "" {
		parts = append(parts, "应为："+exp)
	}
	if note := strings.TrimSpace(item.VerificationNote); note != "" {
		parts = append(parts, "核证说明："+note)
	}
	return strings.Join(parts, "；")
}

func formatV2GapLimitation(g v2Gap) string {
	label := "审核缺口"
	switch g.Kind {
	case "PARSER_GAP":
		label = "解析缺口"
	case "PARSER_NOT_RUN":
		label = "解析未执行"
	case "NEEDS_EXTERNAL_CONTEXT":
		label = "缺少外部依据"
	case "EXECUTION_SKIPPED":
		label = "规则未执行"
	}
	loc := ""
	if len(g.Pages) > 0 {
		nums := make([]string, len(g.Pages))
		for i, p := range g.Pages {
			nums[i] = strconv.Itoa(p)
		}
		loc = "第 " + strings.Join(nums, "、") + " 页："
	}
	reason := strings.TrimSpace(g.Reason)
	if reason == "" {
		reason = g.Code
	}
	return fmt.Sprintf("[%s] %s%s", label, loc, reason)
}

// projectV2PageItems 将 dbdr-review-v2 的正式问题、待复核项与缺口投影为前端工作台 pageView。
func projectV2PageItems(raw []byte, job Job, view *pageView) error {
	var doc v2ReviewDoc
	if len(raw) > maxResultBytes || json.Unmarshal(raw, &doc) != nil || doc.Contract != v2ReviewContract {
		return ErrConflict
	}
	pages, _, err := ParsePages(job.Pages, 10000)
	if err != nil {
		return err
	}
	selected := make(map[int]bool, len(pages))
	for _, p := range pages {
		selected[p] = true
	}
	if doc.Summary != nil {
		summaryCopy := *doc.Summary
		view.Summary = &summaryCopy
	}
	for _, issue := range doc.Issues {
		if issue.IssueID == "" {
			continue
		}
		primary, itemPages, quotes := collectV2PagesAndQuotes(issue.Evidences, selected)
		title := strings.TrimSpace(issue.Title)
		if title == "" {
			title = issue.Code
		}
		var numSum *numericSummary
		if issue.Calculation != nil {
			computed := strings.TrimSpace(issue.Calculation.RecomputedExact)
			if dec := strings.TrimSpace(issue.Calculation.RecomputedDecimal); dec != "" && dec != computed {
				computed = dec + "（精确值 " + computed + "）"
			}
			numSum = &numericSummary{
				PrintedTotal: strings.TrimSpace(issue.Calculation.Reported),
				Computed:     computed,
				Formula:      strings.TrimSpace(issue.Calculation.Formula),
			}
		}
		view.Items = append(view.Items, pageItem{
			ID:                 "issue:" + issue.IssueID,
			Type:               "FINDING",
			Category:           "ISSUE",
			Source:             strings.TrimSpace(issue.Source),
			Domain:             strings.TrimSpace(issue.Domain),
			Code:               strings.TrimSpace(issue.Code),
			Title:              title,
			Priority:           v2Priority(issue.Severity),
			Reason:             formatV2IssueReason(issue),
			Observed:           strings.TrimSpace(issue.Observed),
			Expected:           strings.TrimSpace(issue.Expected),
			Action:             strings.TrimSpace(issue.SuggestedAction),
			VerificationStatus: strings.TrimSpace(issue.VerificationStatus),
			VerificationNote:   strings.TrimSpace(issue.VerificationNote),
			NumericSummary:     numSum,
			Primary:            primary,
			Pages:              itemPages,
			Quotes:             quotes,
		})
	}
	for _, item := range doc.ReviewQueue {
		if item.ItemID == "" {
			continue
		}
		primary, itemPages, quotes := collectV2PagesAndQuotes(item.Evidences, selected)
		title := strings.TrimSpace(item.Title)
		if title == "" {
			title = item.Code
		}
		view.Items = append(view.Items, pageItem{
			ID:                 "review:" + item.ItemID,
			Type:               "FINDING",
			Category:           "REVIEW_QUEUE",
			Domain:             strings.TrimSpace(item.Domain),
			Code:               strings.TrimSpace(item.Code),
			Title:              title,
			Priority:           v2Priority(item.OriginalSeverity),
			Reason:             formatV2QueueReason(item),
			Observed:           strings.TrimSpace(item.Observed),
			Expected:           strings.TrimSpace(item.Expected),
			VerificationStatus: strings.TrimSpace(item.VerificationStatus),
			VerificationNote:   strings.TrimSpace(item.VerificationNote),
			Primary:            primary,
			Pages:              itemPages,
			Quotes:             quotes,
		})
	}
	if len(doc.Gaps) > 0 {
		seen := map[string]bool{}
		for _, g := range doc.Gaps {
			validPages := make([]int, 0, len(g.Pages))
			for _, p := range g.Pages {
				if selected[p] && !slices.Contains(validPages, p) {
					validPages = append(validPages, p)
				}
			}
			slices.Sort(validPages)
			view.Gaps = append(view.Gaps, pageGap{
				GapID:  g.GapID,
				Kind:   g.Kind,
				Domain: strings.TrimSpace(g.Domain),
				Code:   strings.TrimSpace(g.Code),
				Pages:  validPages,
				Reason: strings.TrimSpace(g.Reason),
			})
			line := formatV2GapLimitation(g)
			if !seen[line] {
				seen[line] = true
				view.Limitations = append(view.Limitations, line)
			}
		}
	}
	return nil
}
