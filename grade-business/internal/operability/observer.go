package operability

import (
	"context"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	reportInterval = time.Minute
	slowRequest    = time.Second
	maxRoutes      = 512
	unmatchedRoute = "unmatched"
	overflowRoute  = "other"
)

var latencyBounds = [...]time.Duration{
	5 * time.Millisecond, 10 * time.Millisecond, 25 * time.Millisecond, 50 * time.Millisecond,
	100 * time.Millisecond, 250 * time.Millisecond, 500 * time.Millisecond, time.Second,
	2 * time.Second, 5 * time.Second, 10 * time.Second,
}

// Observer 在本进程按固定窗口汇总路由耗时并采集数据库压力。
type Observer struct {
	logger *slog.Logger
	mu     sync.Mutex
	routes map[string]*routeLatency
}

type routeLatency struct {
	requests, slow int64
	total, max     time.Duration
	buckets        [len(latencyBounds)]int64
}

// New 建立使用应用日志记录运行观测的独立收集器。
// 参数 无。
// 返回值 可包装路由并周期记录本地统计的收集器。
func New() *Observer {
	return &Observer{logger: slog.Default(), routes: make(map[string]*routeLatency)}
}

// Wrap 记录认证、路由处理和响应生成的总耗时。
// 参数 next 为业务入口，mux 为已注册模板的路由器，可在认证转发复制请求时解析模板。
// 返回值 保持原响应行为的 HTTP 处理器。
func (o *Observer) Wrap(next http.Handler, mux *http.ServeMux) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		defer func() {
			elapsed := time.Since(start)
			route := unmatchedRoute
			// CONNECT 的重定向模式可能带实际路径，固定归入未匹配分组。
			if r.Method != http.MethodConnect {
				pattern := r.Pattern
				if pattern == "" && mux != nil {
					_, pattern = mux.Handler(r)
				}
				if pattern != "" {
					route = pattern
				}
			}
			o.record(route, elapsed)
		}()
		next.ServeHTTP(w, r)
	})
}

// Run 在进程生命周期内定期将 HTTP、连接池和任务积压指标写入应用日志。
// 参数 ctx 控制采集何时停止，pool 为业务数据库连接池。
// 返回值 无。
func (o *Observer) Run(ctx context.Context, pool *pgxpool.Pool) {
	tick := time.NewTicker(reportInterval)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			o.logRoutes()
			o.logDatabase(ctx, pool)
		}
	}
}

// record 把完成的请求计入当前路由观测窗口。
// 参数 route 为已注册模板或固定分组，elapsed 为请求处理耗时。
// 返回值 无。
func (o *Observer) record(route string, elapsed time.Duration) {
	o.mu.Lock()
	defer o.mu.Unlock()
	entry := o.routes[route]
	if entry == nil {
		if len(o.routes) >= maxRoutes {
			route = overflowRoute
		}
		entry = o.routes[route]
		if entry == nil {
			entry = &routeLatency{}
			o.routes[route] = entry
		}
	}
	entry.requests++
	entry.total += elapsed
	entry.max = max(entry.max, elapsed)
	if elapsed >= slowRequest {
		entry.slow++
	}
	for index, bound := range latencyBounds {
		if elapsed <= bound {
			entry.buckets[index]++
			break
		}
	}
}

// logRoutes 写出本窗口中收到请求的各路由耗时统计。
// 参数 无。
// 返回值 无。
func (o *Observer) logRoutes() {
	o.mu.Lock()
	window := o.routes
	o.routes = make(map[string]*routeLatency)
	o.mu.Unlock()
	for route, latency := range window {
		o.logger.Info("HTTP 路由耗时", "route", route, "requests", latency.requests,
			"mean_ms", float64(latency.total)/float64(time.Millisecond)/float64(latency.requests),
			"p95_upper_ms", float64(latency.p95Upper())/float64(time.Millisecond),
			"max_ms", float64(latency.max)/float64(time.Millisecond), "slow_requests", latency.slow)
	}
}

// p95Upper 返回包含第 95 百分位请求的耗时区间上界。
// 参数 无。
// 返回值 固定区间上界，超出固定区间时使用窗口实际最大耗时。
func (a routeLatency) p95Upper() time.Duration {
	rank := (a.requests*95 + 99) / 100
	var seen int64
	for index, count := range a.buckets {
		seen += count
		if seen >= rank {
			return min(latencyBounds[index], a.max)
		}
	}
	return a.max
}
