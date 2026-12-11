package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"grade-business/internal/access"
	"grade-business/internal/aireview"
	"grade-business/internal/alerts"
	"grade-business/internal/app"
	"grade-business/internal/archives"
	"grade-business/internal/assessmentdue"
	"grade-business/internal/audittrail"
	"grade-business/internal/cases"
	"grade-business/internal/compliance"
	"grade-business/internal/dashboard"
	"grade-business/internal/directory"
	"grade-business/internal/filingaudit"
	"grade-business/internal/filingpolicy"
	"grade-business/internal/hazards"
	"grade-business/internal/httpx"
	"grade-business/internal/implementations"
	"grade-business/internal/knowledge"
	"grade-business/internal/materialexpiry"
	"grade-business/internal/operability"
	"grade-business/internal/precheck"
	"grade-business/internal/privacy"
	"grade-business/internal/publications"
	"grade-business/internal/remediations"
	"grade-business/internal/reportextract"
	"grade-business/internal/reporthistory"
	"grade-business/internal/reviewinbox"
	"grade-business/internal/supervision"
	"grade-business/internal/tagcatalog"
	"grade-business/internal/workflowreminders"
	"grade-business/migrations"
)

type settings struct {
	address, dsn, assets, attachments, operator string
	tlsCert, tlsKey                             string
	reviewWindows                               app.ReviewWindows
	lan                                         netip.Prefix
	filingAI                                    *filingaudit.DeepSeek
	accessOptions                               access.Options
	skipMigrations, externalReportReview        bool
	reportReviewStandby                         bool
	reportAI                                    *aireview.CLIEngine
	reviewRoot                                  string
}

type runtimeServices struct {
	extractor    *reportextract.Service
	observer     *operability.Observer
	protector    *privacy.Protector
	reportReview *aireview.Service
}

// main 启动管理端业务服务，可使用本机回环或经配置的服务器内网地址。
// 参数 无，配置通过业务版环境变量传入。
// 返回值 无，启动或运行失败时退出非零状态。
func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := runManager(ctx, os.Args[1:]); err != nil {
		slog.Error("业务管理端执行失败", "reason", err)
		os.Exit(1)
	}
}

// runManager 分派常规业务服务、独立迁移及发布探针。
// 参数 ctx 用于终止命令，args 是程序名后面的可选子命令。
// 返回值 命令失败的安全摘要，成功时为 nil。
func runManager(ctx context.Context, args []string) error {
	if len(args) == 0 {
		cfg, err := loadSettings()
		if err != nil {
			return err
		}
		return serve(ctx, cfg)
	}
	if len(args) != 1 {
		return errors.New("管理端只接受一个子命令")
	}
	switch args[0] {
	case "report-review-serve", "report-review-standby":
		cfg, err := loadServiceSettings(true)
		if err != nil {
			return err
		}
		cfg.reportReviewStandby = args[0] == "report-review-standby"
		return serveReportReview(ctx, cfg)
	case "migrate":
		return migrateDatabase(ctx)
	case "report-review-config":
		engine, err := aireview.LoadEngine(os.Getenv("GRADE_BUSINESS_AI_REVIEW_CONFIG"))
		if err != nil {
			return err
		}
		if engine == nil {
			return errors.New("请配置报告审核运行器")
		}
		return nil
	case "encrypt-personal-data":
		return encryptPersonalData(ctx)
	case "filing-topology-vision-smoke":
		cfg, err := loadSettings()
		if err != nil {
			return err
		}
		if err := cfg.filingAI.VerifySyntheticTopologyVision(ctx); err != nil {
			return err
		}
		slog.Info("合成拓扑视觉验收通过", "checked", "图中设备编号和 R02 原文")
		return nil
	case "smoke", "smoke-config":
		cfg, err := loadSmokeConfig()
		if err != nil || args[0] == "smoke-config" {
			return err
		}
		probe, cancel := context.WithTimeout(ctx, 60*time.Second)
		defer cancel()
		transport := http.DefaultTransport.(*http.Transport).Clone()
		transport.Proxy = nil
		defer transport.CloseIdleConnections()
		return runSmoke(probe, cfg, &http.Client{Transport: transport, Timeout: 12 * time.Second})
	default:
		return errors.New("不支持的管理端子命令")
	}
}

// encryptPersonalData 在专门的维护窗口激活目标数据库的号码字段加密。
// 参数 ctx 控制命令期限，数据库与两把密钥分别由外部环境指定。
// 返回值 激活失败的安全摘要，成功后重复执行会核对现有密钥。
func encryptPersonalData(ctx context.Context) error {
	protector, err := privacy.LoadConfiguredProtector()
	if err != nil {
		return err
	}
	if protector == nil {
		return errors.New("维护命令需要配置两把个人信息密钥文件")
	}
	dsn := strings.TrimSpace(os.Getenv("GRADE_BUSINESS_DSN"))
	if dsn == "" {
		return errors.New("请配置目标业务库 GRADE_BUSINESS_DSN")
	}
	pool, err := connect(ctx, dsn)
	if err != nil {
		return err
	}
	defer pool.Close()
	bounded, cancel := context.WithTimeout(ctx, 20*time.Minute)
	defer cancel()
	if err := migrations.Verify(bounded, pool); err != nil {
		return errors.New("目标数据库的结构未就绪，请先执行 migrate")
	}
	if err := privacy.EncryptStoredNumbers(bounded, pool, protector); err != nil {
		slog.Error("个人号码加密迁移失败", "error_type", fmt.Sprintf("%T", err))
		return errors.New("激活个人号码加密失败，事务未确认提交，请核对数据库状态与密钥")
	}
	slog.Info("个人号码加密已激活")
	return nil
}

// migrateDatabase 使用候选镜像自带的 SQL 脚本独立迁移目标业务库。
// 参数 ctx 为受发布流程控制的运行上下文，目标库来自 GRADE_BUSINESS_DSN。
// 返回值 数据库连接或迁移错误，输出不含连接凭据。
func migrateDatabase(ctx context.Context) error {
	dsn := strings.TrimSpace(os.Getenv("GRADE_BUSINESS_DSN"))
	if dsn == "" {
		return errors.New("请配置 GRADE_BUSINESS_DSN")
	}
	pool, err := connect(ctx, dsn)
	if err != nil {
		return err
	}
	defer pool.Close()
	bounded, cancel := context.WithTimeout(ctx, 4*time.Minute)
	defer cancel()
	if err := migrations.Apply(bounded, pool); err != nil {
		slog.Error("独立迁移失败", "error_type", fmt.Sprintf("%T", err))
		return errors.New("业务库迁移失败，请核对迁移记录和发布日志")
	}
	return nil
}

// loadSettings 读取部署所需的应用、数据库、材料和内网配置。
// 参数 无。
// 返回值 已校验的配置或缺少必要地址的提示。
func loadSettings() (settings, error) {
	return loadServiceSettings(false)
}

// loadServiceSettings 用途：读取平台或独立审核进程的配置。
// 参数：reviewOnly 指示进程只提供报告审核相关路由及后台任务。
// 返回值：模式对应的最小配置，参数或依赖无效时返回错误。
func loadServiceSettings(reviewOnly bool) (settings, error) {
	cfg := settings{address: env("GRADE_BUSINESS_ADDR", "127.0.0.1:18444"), dsn: os.Getenv("GRADE_BUSINESS_DSN"),
		assets: env("GRADE_BUSINESS_WEB_DIR", "./web/dist"), attachments: env("GRADE_BUSINESS_ATTACHMENT_DIR", "./data/attachments"),
		operator: env("GRADE_BUSINESS_OPERATOR", "本地业务测试")}
	host, port, err := net.SplitHostPort(cfg.address)
	number, portErr := strconv.Atoi(port)
	if err != nil || portErr != nil || number < 1 || number > 65535 ||
		!net.ParseIP(host).IsLoopback() {
		return settings{}, errors.New("请为 GRADE_BUSINESS_ADDR 配置回环地址与有效端口")
	}
	if cidr := strings.TrimSpace(os.Getenv("GRADE_BUSINESS_LAN_CIDR")); cidr != "" {
		prefix, parseErr := netip.ParsePrefix(cidr)
		if parseErr != nil || !privateIPv4Subnet(prefix) {
			return settings{}, errors.New("内网访问需要服务器私有 IPv4 地址及其网段前缀")
		}
		cfg.address = net.JoinHostPort(prefix.Addr().String(), port)
		cfg.lan = prefix.Masked()
	}
	if strings.TrimSpace(cfg.dsn) == "" {
		return settings{}, errors.New("请配置 GRADE_BUSINESS_DSN")
	}
	runMigrations, err := strconv.ParseBool(env("GRADE_BUSINESS_RUN_MIGRATIONS", "true"))
	if err != nil {
		return settings{}, errors.New("GRADE_BUSINESS_RUN_MIGRATIONS 必须是布尔值")
	}
	cfg.skipMigrations = !runMigrations
	cfg.accessOptions.SecureCookies, err = strconv.ParseBool(env("GRADE_BUSINESS_COOKIE_SECURE", "false"))
	if err != nil {
		return settings{}, errors.New("GRADE_BUSINESS_COOKIE_SECURE 必须是布尔值")
	}
	cfg.tlsCert = strings.TrimSpace(os.Getenv("GRADE_BUSINESS_TLS_CERT"))
	cfg.tlsKey = strings.TrimSpace(os.Getenv("GRADE_BUSINESS_TLS_KEY"))
	if (cfg.tlsCert == "") != (cfg.tlsKey == "") {
		return settings{}, errors.New("业务 HTTPS 需同时配置 GRADE_BUSINESS_TLS_CERT 与 GRADE_BUSINESS_TLS_KEY")
	}
	if proxy := strings.TrimSpace(os.Getenv("GRADE_BUSINESS_AUTH_TRUSTED_PROXY")); proxy != "" {
		addr, parseErr := netip.ParseAddr(proxy)
		if parseErr != nil || addr.Zone() != "" || addr.IsUnspecified() {
			return settings{}, errors.New("GRADE_BUSINESS_AUTH_TRUSTED_PROXY 必须是单一反代 IP 地址")
		}
		cfg.accessOptions.TrustedProxy = addr.Unmap()
	}
	idleMinutes, idleErr := strconv.Atoi(env("GRADE_BUSINESS_SESSION_IDLE_MINUTES", "30"))
	if idleErr != nil || idleMinutes < 1 || idleMinutes > 720 {
		return settings{}, errors.New("GRADE_BUSINESS_SESSION_IDLE_MINUTES 需为 1 至 720 之间的整数")
	}
	cfg.accessOptions.IdleTimeout = time.Duration(idleMinutes) * time.Minute
	cfg.externalReportReview, err = strconv.ParseBool(env("GRADE_BUSINESS_REPORT_REVIEW_EXTERNAL", "false"))
	if err != nil {
		return settings{}, errors.New("GRADE_BUSINESS_REPORT_REVIEW_EXTERNAL 必须是布尔值")
	}
	if reviewOnly && (cfg.lan.IsValid() || !cfg.skipMigrations || cfg.externalReportReview) {
		return settings{}, errors.New("独立审核服务必须仅监听回环、关闭平台迁移并独立加载审核配置")
	}
	if !reviewOnly {
		cfg.reviewWindows, err = loadReviewWindows()
		if err != nil {
			return settings{}, err
		}
		cfg.filingAI, err = filingaudit.LoadDeepSeek(os.Getenv("GRADE_BUSINESS_FILING_AI_CONFIG"),
			os.Getenv("DEEPSEEK_API_KEY"))
		if err != nil {
			return cfg, err
		}
		// 兼容通道默认两路。严格通道采用生产语义包的独立名额和单请求期限。
		cfg.filingAI = cfg.filingAI.WithDefaultCaseConcurrency(2).WithDefaultSemanticBundles().
			WithImageRedaction(reportextract.RedactFilingImage)
	}
	if !cfg.externalReportReview {
		cfg.reviewRoot = env("GRADE_BUSINESS_AI_REVIEW_DIR", filepath.Join(cfg.attachments, ".ai-review"))
		cfg.reportAI, err = aireview.LoadEngine(os.Getenv("GRADE_BUSINESS_AI_REVIEW_CONFIG"))
		if reviewOnly && (err != nil || cfg.reportAI == nil) {
			return settings{}, errors.New("独立审核服务的运行器配置不可用")
		}
		if err != nil {
			slog.Warn("报告审核运行器不可用，平台保留历史审核查询", "reason", err)
		}
	}
	return cfg, nil
}

// newPlatformReportReview 用途 接入维护方提供的运行器，并将目录异常限制在报告审核功能内。
// 参数 pool、records 为平台数据库和材料服务，engine、root 为审核执行器和工件目录。
// 返回值 正常审核服务，或保留数据库查询的只读服务及其初始化错误。
func newPlatformReportReview(pool *pgxpool.Pool, records *cases.Service, engine aireview.Engine,
	root string,
) (*aireview.Service, error) {
	review, err := aireview.New(pool, records, engine, root)
	if err == nil {
		return review, nil
	}
	slog.Warn("报告审核工件目录不可用，平台保留历史审核查询", "reason", err)
	return aireview.New(pool, records, nil, "")
}

// privateIPv4Subnet 校验部署网段完全包含在 IPv4 私网地址段中。
// 参数 network 为含服务器地址及子网长度的前缀。
// 返回值 前缀完全位于 RFC 1918 私网时为真。
func privateIPv4Subnet(network netip.Prefix) bool {
	for _, cidr := range []string{"10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16"} {
		private := netip.MustParsePrefix(cidr)
		if network.Bits() >= private.Bits() && private.Contains(network.Addr()) {
			return true
		}
	}
	return false
}

// loadReviewWindows 读取各阶段可配置的工作日数及本地测试缺省值。
// 参数 无，从应用启动配置读取。
// 返回值 已校验的审核工作日数，或仅包含无效配置项名称的错误。
func loadReviewWindows() (app.ReviewWindows, error) {
	var windows app.ReviewWindows
	for _, field := range []struct {
		name, fallback string
		destination    *int
	}{
		{"GRADE_BUSINESS_FILING_REVIEW_DAYS", "3", &windows.FilingDays},
		{"GRADE_BUSINESS_FILING_FINAL_REVIEW_DAYS", "5", &windows.FilingFinalDays},
		{"GRADE_BUSINESS_REPORT_REVIEW_DAYS", "5", &windows.ReportDays},
		{"GRADE_BUSINESS_IMPLEMENTATION_REVIEW_DAYS", "3", &windows.ImplementationDays},
		{"GRADE_BUSINESS_REMEDIATION_REVIEW_DAYS", "3", &windows.RemediationDays},
	} {
		value, err := strconv.Atoi(env(field.name, field.fallback))
		if err != nil || value < 0 || value > 365 {
			return app.ReviewWindows{}, fmt.Errorf("%s 需为 0 至 365 之间的整数", field.name)
		}
		*field.destination = value
	}
	return windows, nil
}

// env 获取部署配置或测试环境默认值。
// 参数 key 为环境变量名，fallback 为缺省值。
// 返回值 当前采用的配置值。
func env(key, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(key)); value != "" {
		return value
	}
	return fallback
}

// serve 迁移业务库，挂载业务接口并启动 HTTP 服务。
// 参数 ctx 控制应用生命周期，cfg 为本地业务配置。
// 返回值 数据库、存储、构建产物或监听错误。
func serve(ctx context.Context, cfg settings) error {
	pool, err := connect(ctx, cfg.dsn)
	if err != nil {
		return err
	}
	defer pool.Close()
	if err := prepareSchema(ctx, pool, cfg.skipMigrations); err != nil {
		return err
	}
	protector, err := privacy.LoadConfiguredProtector()
	if err != nil {
		return err
	}
	verifyStorage, cancelStorage := context.WithTimeout(ctx, 5*time.Second)
	err = privacy.VerifyStorage(verifyStorage, pool, protector)
	cancelStorage()
	if err != nil {
		return err
	}
	if protector != nil {
		ctx = privacy.WithProtector(ctx, protector)
	}
	records, err := cases.New(pool, cfg.attachments, cfg.operator)
	if err != nil {
		return errors.New("业务材料存储初始化失败")
	}
	if err := records.EnableFilingWordCache(); err != nil {
		return errors.New("备案旧 Word 缓存初始化失败")
	}
	var reportEngine aireview.Engine
	if cfg.reportAI != nil {
		reportEngine = cfg.reportAI
	}
	var reportReview *aireview.Service
	if !cfg.externalReportReview {
		reportReview, err = newPlatformReportReview(pool, records, reportEngine, cfg.reviewRoot)
		if err != nil {
			return errors.New("报告审核存储初始化失败")
		}
	}
	pages, err := app.Frontend(os.DirFS(cfg.assets))
	if err != nil {
		return errors.New("请先构建前端产物，确认 GRADE_BUSINESS_WEB_DIR")
	}
	checks := precheck.New(pool, materialSource(records), materialContent(records, cfg.filingAI))
	checks.WithUnitSource(records.FilingAuditUnit)
	checks.WithDirectoryAudit(records.FilingAuditDirectoryChecks)
	strictFilingAudit := cfg.filingAI.SemanticBundlesEnabled()
	if cfg.filingAI != nil {
		checks.WithAssessor(cfg.filingAI)
	}
	if strictFilingAudit {
		checks.UsePreparedContent()
		records.WithFilingWarmNotification(checks.NotifyPreparation)
	}
	runtime := runtimeServices{
		extractor: reportextract.New(pool, records, cfg.operator), observer: operability.New(), protector: protector,
		reportReview: reportReview,
	}
	handler := routes(cfg, pool, records, checks, pages, runtime)
	worker, cancelWorker := context.WithCancel(ctx)
	var workers sync.WaitGroup
	defer func() {
		cancelWorker()
		workers.Wait()
	}()
	workers.Go(func() { checks.Run(worker) })
	workers.Go(func() { checks.RunPreparation(worker) })
	if !strictFilingAudit {
		workers.Go(func() { records.RunFilingWordConversions(worker) })
	}
	workers.Go(func() { records.RunFilingWordCacheCleanup(worker) })
	workers.Go(func() { runtime.extractor.Run(worker) })
	if reportReview != nil {
		workers.Go(func() { reportReview.Run(worker) })
	}
	workers.Go(func() { runtime.observer.Run(worker, pool) })
	localAlerts := alerts.NewWithRuleWindows(pool, "本地预警任务", alerts.RuleWindows{
		InitialDays: cfg.reviewWindows.FilingDays, FinalDays: cfg.reviewWindows.FilingFinalDays,
	})
	workers.Go(func() { localAlerts.Run(worker) })
	expiries := materialexpiry.New(pool, records, cfg.operator)
	workers.Go(func() { expiries.Run(worker) })
	assessmentDues := assessmentdue.New(pool, cfg.operator)
	workers.Go(func() { assessmentDues.Run(worker) })
	workers.Go(func() {
		workflowreminders.Run(worker, pool, cfg.reviewWindows.DeadlineWindows())
	})
	return listen(ctx, cfg, handler)
}

// prepareSchema 在本地兼容自动迁移，显式发布模式只核验镜像要求的版本。
// 参数 ctx 控制启动时间，pool 为业务库，skip 表示应当已有独立迁移记录。
// 返回值 未迁移完整、迁移失败或数据库错误时返回安全摘要。
func prepareSchema(ctx context.Context, pool *pgxpool.Pool, skip bool) error {
	bounded, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	if skip {
		if err := migrations.Verify(bounded, pool); err != nil {
			return errors.New("业务库迁移版本未就绪，请先执行独立迁移")
		}
		return nil
	}
	if err := migrations.Apply(bounded, pool); err != nil {
		slog.Error("业务库迁移发生错误", "error_type", fmt.Sprintf("%T", err))
		return errors.New("业务库迁移失败，请核对迁移配置")
	}
	return nil
}

// connect 建立本地业务数据库连接池并检查连通性。
// 参数 ctx 控制连接期限，dsn 为单独配置的业务库地址。
// 返回值 正常的数据库连接池或不含凭据的连接错误。
func connect(ctx context.Context, dsn string) (*pgxpool.Pool, error) {
	config, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return nil, errors.New("业务库地址配置无效")
	}
	config.ConnConfig.ConnectTimeout = 5 * time.Second
	config.MaxConns = 12
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		return nil, errors.New("业务库连接池初始化失败")
	}
	probe, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := pool.Ping(probe); err != nil {
		pool.Close()
		return nil, errors.New("无法连接业务库")
	}
	return pool, nil
}

// materialSource 将备案持久化材料映射成最小预审输入。
// 参数 records 为处理备案及附件的业务服务。
// 返回值 按备案标识读取版本和所需证据的函数。
func materialSource(records *cases.Service) precheck.Source {
	return func(ctx context.Context, id string) (precheck.Snapshot, error) {
		snapshot, err := records.FilingMaterials(ctx, id)
		if errors.Is(err, cases.ErrNotFound) {
			return precheck.Snapshot{}, precheck.ErrNotFound
		}
		if err != nil {
			return precheck.Snapshot{}, err
		}
		materials := make([]precheck.Material, 0, len(snapshot.Attachments))
		for _, file := range snapshot.Attachments {
			materials = append(materials, precheck.Material{ID: file.ID, Kind: file.Kind, FileName: file.FileName, Digest: file.Digest})
		}
		return precheck.Snapshot{Revision: snapshot.Revision, Materials: materials}, nil
	}
}

// materialContent 用途为组装备案例后台预审的正文、拓扑文字和授权视觉区域。
// 参数 records 为按快照读取附件的服务，model 为可选的视觉配置。
// 返回值 原件文本、本机拓扑文字及与批准原件摘要匹配的脱敏图像来源。
func materialContent(records *cases.Service, model *filingaudit.DeepSeek) precheck.ContentSource {
	return func(ctx context.Context, id string, materials []precheck.Material) ([]filingaudit.Document, filingaudit.Unit, error) {
		topologyBudget := 3
		// 每次解析后可能立即对同一原件取证；下一个原件始终替换前次锚点。
		var originals []filingaudit.Line
		return records.FilingAuditContent(ctx, id, materials, func(ctx context.Context,
			doc filingaudit.Document, name string, source io.ReaderAt, size int64,
		) (filingaudit.Document, error) {
			originals = nil
			var lines []filingaudit.Line
			var err error
			if model.SemanticBundlesEnabled() {
				lines, err = model.ParsePreparedReviewMaterial(ctx, name, source, size,
					reportextract.FilingPDFText, reportextract.AttachFilingPDFBoxes)
			} else {
				lines, err = model.ParseReviewMaterial(ctx, id, name, source, size, reportextract.FilingPDFText)
			}
			doc.Lines = lines
			if err == nil && doc.Kind == filingpolicy.DirectDocumentKind {
				originals = lines
			}
			return doc, err
		}, func(ctx context.Context, docs []filingaudit.Document, name string, source io.ReaderAt, size int64) {
			readFilingEvidence(ctx, docs, originals, name, source, size, model, &topologyBudget)
			originals = nil
		})
	}
}

// routes 装配同源页面、业务路由和就绪检查。
// 参数 cfg 为本地服务和审核期限配置，pool 为业务库，records 和 checks 为业务服务，pages 为前端资源，运行组件由当前进程共享。
// 返回值 应用了本机访问边界的完整 HTTP 处理器。
func routes(cfg settings, pool *pgxpool.Pool, records *cases.Service,
	checks *precheck.Service, pages http.Handler, components ...runtimeServices,
) http.Handler {
	var runtime runtimeServices
	if len(components) != 0 {
		runtime = components[0]
	}
	if runtime.extractor == nil {
		runtime.extractor = reportextract.New(pool, records, cfg.operator)
	}
	mux := http.NewServeMux()
	records.Register(mux)
	records.RegisterOperatorFilingRoutes(mux)
	records.RegisterOperatorApplicationRoutes(mux)
	implementation := implementations.New(pool, cfg.operator)
	implementation.Register(mux)
	knowledge.New(pool).Register(mux)
	checks.Register(mux)
	records.RegisterIssueReviews(mux, checks.Get)
	plans := remediations.New(pool, records, cfg.operator)
	plans.Register(mux)
	plans.RegisterOperator(mux)
	ledger := hazards.New(pool, records, cfg.operator)
	ledger.Register(mux)
	ledger.RegisterWorkbench(mux)
	ledger.RegisterOperator(mux)
	ledger.RegisterInstitution(mux)
	if !cfg.externalReportReview {
		reportReview := runtime.reportReview
		if reportReview == nil {
			reportReview, _ = aireview.New(pool, records, nil, "")
		}
		reportReview.Register(mux)
	}
	runtime.extractor.Register(mux)
	reporthistory.NewWithAttachments(pool, records, cfg.operator).Register(mux)
	compliance.New(pool, cfg.operator).Register(mux)
	archives.Register(mux, pool)
	directory.Register(mux, pool)
	alertService := alerts.NewWithRuleWindows(pool, cfg.operator, alerts.RuleWindows{
		InitialDays: cfg.reviewWindows.FilingDays, FinalDays: cfg.reviewWindows.FilingFinalDays,
	})
	alertService.Register(mux)
	alertService.RegisterOperator(mux)
	alertService.RegisterInstitution(mux)
	materialexpiry.New(pool, records, cfg.operator).Register(mux)
	assessmentdue.New(pool, cfg.operator).Register(mux)
	publications.NewWithAttachments(pool, cfg.operator, records).Register(mux)
	supervision.New(pool, records, cfg.operator).Register(mux)
	dashboard.Register(mux, pool, cfg.reviewWindows.DeadlineWindows())
	audittrail.New(pool).Register(mux)
	tagcatalog.Register(mux, pool)
	reviewinbox.Register(mux, pool, receiptDistrictScope)
	workflowreminders.Register(mux, pool)
	app.RegisterWorkbenchOverview(mux, pool, cfg.reviewWindows)
	app.RegisterWorkdayCalendar(mux, pool, cfg.operator)
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, r *http.Request) {
		if cfg.externalReportReview {
			w.Header().Set("X-Grade-Report-Review-External", "true")
		}
		ready(w, r, pool)
	})
	if !cfg.externalReportReview {
		app.RegisterAIReview(mux, os.DirFS(filepath.Join(cfg.assets, "review")))
	}
	mux.Handle("/", pages)
	handler := app.LocalBoundary(cfg.address, cfg.lan, access.New(pool, cfg.accessOptions).Protect(mux))
	if runtime.protector != nil {
		protected := handler
		handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			protected.ServeHTTP(w, r.WithContext(privacy.WithProtector(r.Context(), runtime.protector)))
		})
	}
	if runtime.observer != nil {
		return runtime.observer.Wrap(handler, mux)
	}
	return handler
}

// receiptDistrictScope 将审核回执绑定在当前监管员的可信辖区内。
// 参数 ctx 为请求身份，filing 为受控备案查询，param 为授权区县数组参数。
// 返回值 可用的 SQL 条件和授权辖区，非监管席位返回 nil 范围。
func receiptDistrictScope(ctx context.Context, filing, param string) (string, []string) {
	districts := access.Districts(ctx)
	if districts == nil || filing == "" {
		return "", districts
	}
	return access.FilingDistrictScope(filing, param, false), districts
}

// ready 提供仅含业务服务就绪状态的探针。
// 参数 w 为响应对象，r 为探活请求，pool 为业务库。
// 返回值 无。
func ready(w http.ResponseWriter, r *http.Request, pool *pgxpool.Pool) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	if err := pool.Ping(ctx); err != nil {
		httpx.Error(w, 503, "not_ready", "业务库暂不可用")
		return
	}
	httpx.JSON(w, 200, struct {
		Status string `json:"status"`
	}{"ready"})
}

// listen 在指定的本机地址提供业务 HTTP 并等待平滑停止。
// 配置了 GRADE_BUSINESS_TLS_CERT 与 GRADE_BUSINESS_TLS_KEY 时直接以 HTTPS 提供，会话 Cookie 自动携带 Secure。
// 参数 ctx 控制运行，cfg 为含监听地址与可选证书的业务配置，handler 为业务应用入口。
// 返回值 监听、服务或关停错误。
func listen(ctx context.Context, cfg settings, handler http.Handler) error {
	socket, err := net.Listen("tcp", cfg.address)
	if err != nil {
		return errors.New("本机业务端口无法使用，请选择空闲端口")
	}
	server := &http.Server{Handler: handler, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 2 * time.Minute,
		WriteTimeout: 2 * time.Minute, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 32 << 10}
	done := make(chan error, 1)
	go func() {
		if cfg.tlsCert != "" {
			done <- server.ServeTLS(socket, cfg.tlsCert, cfg.tlsKey)
			return
		}
		done <- server.Serve(socket)
	}()
	scheme := "http"
	if cfg.tlsCert != "" {
		scheme = "https"
	}
	slog.Info("本地业务管理端可访问", "address", scheme+"://"+cfg.address)
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		shut, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		return server.Shutdown(shut)
	}
}
