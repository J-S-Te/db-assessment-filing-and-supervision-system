package main

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httputil"
	"net/netip"
	"net/url"
	"os"
	"time"
)

// main 用途：运行独立的回环路由入口，服务于测试服原有 TLS 反代。
// 参数：依次为回环入口、平台服务、报告审核服务地址。
// 返回值：无；地址错误或入口退出时以非零状态结束。
func main() {
	if len(os.Args) != 4 {
		fmt.Fprintln(os.Stderr, "需要回环入口、平台服务和审核服务三个监听地址")
		os.Exit(2)
	}
	handler, err := splitHandler(os.Args[1], os.Args[2], os.Args[3])
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	server := &http.Server{
		Addr: os.Args[1], Handler: handler, ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout: 2 * time.Minute, WriteTimeout: 3 * time.Minute, IdleTimeout: time.Minute,
		MaxHeaderBytes: 32 << 10,
	}
	if err := server.ListenAndServe(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// splitHandler 用途：按固定入口隔离审核和平台请求，并保留来源校验。
// 参数：edge 为入口地址，platform 与 review 为各自进程的私有回环地址。
// 返回值：分流处理器，地址重复或不在 IPv4 回环时返回错误。
func splitHandler(edge, platform, review string) (http.Handler, error) {
	for _, host := range []string{edge, platform, review} {
		address, err := netip.ParseAddrPort(host)
		if err != nil || address.Addr() != netip.MustParseAddr("127.0.0.1") || address.Port() == 0 {
			return nil, errors.New("入口和上游必须为明确的 IPv4 回环地址")
		}
	}
	if edge == platform || edge == review || platform == review {
		return nil, errors.New("入口、平台和审核必须使用独立端口")
	}
	reviewProxy := upstream(review)
	mux := http.NewServeMux()
	for _, pattern := range []string{
		"/review", "/review/{$}", "/review/{asset...}", "/review-app/assets/{asset...}",
		"/reports/review-upload", "/reports/review-upload/{id}/ai-review", "/reports/{id}/ai-review",
		"/api/v1/ai-review/{resource...}", "/api/v1/reports/{id}/ai-review/{resource...}",
	} {
		mux.Handle(pattern, reviewProxy)
	}
	mux.Handle("/", upstream(platform))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		peer, _, err := net.SplitHostPort(r.RemoteAddr)
		if err != nil || peer != "127.0.0.1" || r.Host != edge {
			http.Error(w, "无效的本地代理来源", http.StatusBadRequest)
			return
		}
		if origin := r.Header.Get("Origin"); origin != "" {
			source, err := url.Parse(origin)
			if err != nil || source.Host != edge || (source.Scheme != "http" && source.Scheme != "https") ||
				source.User != nil || source.Path != "" || source.RawQuery != "" || source.Fragment != "" {
				http.Error(w, "无效的请求来源", http.StatusForbidden)
				return
			}
		}
		mux.ServeHTTP(w, r)
	}), nil
}

func upstream(address string) *httputil.ReverseProxy {
	target := &url.URL{Scheme: "http", Host: address}
	return &httputil.ReverseProxy{
		Rewrite: func(request *httputil.ProxyRequest) {
			request.SetURL(target)
			request.Out.Header.Del("Authorization")
			if request.In.Header.Get("Origin") != "" {
				request.Out.Header.Set("Origin", target.String())
			}
			if source := request.In.Header.Values("X-Real-IP"); len(source) == 1 {
				if ip, err := netip.ParseAddr(source[0]); err == nil && ip.Zone() == "" && !ip.IsUnspecified() {
					request.Out.Header.Set("X-Real-IP", ip.Unmap().String())
				} else {
					request.Out.Header.Del("X-Real-IP")
				}
			} else {
				request.Out.Header.Del("X-Real-IP")
			}
			if proto := request.In.Header.Get("X-Forwarded-Proto"); proto == "http" || proto == "https" {
				request.Out.Header.Set("X-Forwarded-Proto", proto)
			}
		},
	}
}
