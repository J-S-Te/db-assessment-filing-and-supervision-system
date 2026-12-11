package main

import (
	"context"
	"errors"
	"io/fs"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"grade-business/internal/access"
	"grade-business/internal/aireview"
	"grade-business/internal/app"
	"grade-business/internal/cases"
	"grade-business/internal/knowledge"
	"grade-business/internal/privacy"
)

const reviewReadPath = "/api/v1/ai-review/read"
const reviewAssetPath = "/review-app"

// serveReportReview 用途：独立运行审核队列和报告审核页面，复用平台的会话及材料只读契约。
// 参数：ctx 为进程生命周期，cfg 为审核进程专用配置。
// 返回值：配置、共享库或监听出错时返回错误。
func serveReportReview(ctx context.Context, cfg settings) error {
	pool, err := connect(ctx, cfg.dsn)
	if err != nil {
		return err
	}
	defer pool.Close()
	// 审核进程只依赖已有的审核迁移，不校验或执行其它模块的迁移。
	check, cancel := context.WithTimeout(ctx, 5*time.Second)
	err = aireview.VerifySchema(check, pool)
	cancel()
	if err != nil {
		return err
	}
	protector, err := privacy.LoadConfiguredProtector()
	if err != nil {
		return err
	}
	check, cancel = context.WithTimeout(ctx, 5*time.Second)
	err = privacy.VerifyStorage(check, pool, protector)
	cancel()
	if err != nil {
		return err
	}
	if protector != nil {
		ctx = privacy.WithProtector(ctx, protector)
	}
	records, err := cases.New(pool, cfg.attachments, cfg.operator)
	if err != nil {
		return errors.New("审核服务无法访问报告材料目录")
	}
	var engine aireview.Engine
	if !cfg.reportReviewStandby {
		engine = cfg.reportAI
	}
	service, err := aireview.New(pool, records, engine, cfg.reviewRoot)
	if err != nil {
		return errors.New("审核服务无法初始化私有工件目录")
	}
	handler, err := reportReviewRoutes(cfg, pool, records, service, os.DirFS(cfg.assets))
	if err != nil {
		return err
	}
	handler = app.LocalBoundary(cfg.address, cfg.lan, handler)
	if protector != nil {
		next := handler
		handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			next.ServeHTTP(w, r.WithContext(privacy.WithProtector(r.Context(), protector)))
		})
	}
	if cfg.reportReviewStandby {
		return listen(ctx, cfg, handler)
	}
	worker, stopWorker := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		service.Run(worker)
	}()
	defer func() {
		stopWorker()
		<-done
	}()
	return listen(ctx, cfg, handler)
}

// reportReviewRoutes 用途：只暴露审核页面、队列和经同一权限校验的资料读取。
// 参数：cfg 为会话配置，pool 为共享库，records 和 service 为材料与审核服务，assets 为独立静态包。
// 返回值：受保护的 HTTP 处理器，缺少构建产物时返回错误。
func reportReviewRoutes(cfg settings, pool *pgxpool.Pool, records *cases.Service,
	service *aireview.Service, assets fs.FS,
) (http.Handler, error) {
	pages, err := app.Frontend(assets)
	if err != nil {
		return nil, errors.New("缺少独立报告审核前端构建产物")
	}
	reviewFiles, err := fs.Sub(assets, "review")
	if err != nil {
		return nil, err
	}
	if _, err = fs.Stat(reviewFiles, "review-platform.mjs"); err != nil {
		return nil, errors.New("缺少报告审核工作台模块")
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, r *http.Request) { ready(w, r, pool) })
	app.RegisterIndependentAIReview(mux, reviewFiles)
	service.Register(mux)
	mux.Handle("GET /reports/review-upload", pages)
	mux.Handle("GET /reports/review-upload/{id}/ai-review", pages)
	mux.Handle("GET /reports/{id}/ai-review", pages)
	mux.Handle("GET "+reviewAssetPath+"/assets/{asset...}", http.StripPrefix(reviewAssetPath, pages))

	accounts := access.New(pool, cfg.accessOptions)
	readMux := http.NewServeMux()
	records.RegisterReportReviewReads(readMux)
	knowledge.New(pool).RegisterReportReviewReads(readMux)
	read := accounts.ProtectReportReview(readMux)
	main := accounts.ProtectReportReview(mux)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if cfg.reportReviewStandby && r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Retry-After", "60")
			http.Error(w, "审核服务正在交接，暂时只读", http.StatusServiceUnavailable)
			return
		}
		if suffix, ok := strings.CutPrefix(r.URL.Path, reviewReadPath+"/"); ok {
			if r.Method != http.MethodGet && r.Method != http.MethodHead {
				w.Header().Set("Allow", "GET, HEAD")
				http.Error(w, "只读资料接口", http.StatusMethodNotAllowed)
				return
			}
			if suffix != "reports" && !strings.HasPrefix(suffix, "reports/") &&
				suffix != "knowledge" && !strings.HasPrefix(suffix, "knowledge/") {
				http.NotFound(w, r)
				return
			}
			// 使用既有路径匹配鉴权规则，同时仅注册已列出的只读处理器。
			inner := r.Clone(r.Context())
			inner.URL.Path = "/api/v1/" + suffix
			inner.URL.RawPath = ""
			read.ServeHTTP(w, inner)
			return
		}
		main.ServeHTTP(w, r)
	}), nil
}
