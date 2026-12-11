package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestSplitHandlerRouting 用途：验证分流、独立故障和浏览器来源校验。
// 参数：t 为测试环境，两个上游均为合成回环服务。
// 返回值：无；一路不可用时另一服务仍返回原响应。
func TestSplitHandlerRouting(t *testing.T) {
	backend := func(label string) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if origin := r.Header.Get("Origin"); origin != "" && origin != "http://"+r.Host {
				t.Errorf("上游收到错误来源 %q", origin)
			}
			io.WriteString(w, label)
		}))
	}
	const address = "127.0.0.1:18444"
	platform, review := backend("platform"), backend("review")
	defer platform.Close()
	defer review.Close()
	handler, err := splitHandler(address, strings.TrimPrefix(platform.URL, "http://"), strings.TrimPrefix(review.URL, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	check := func(path, origin, expected string, status int) {
		t.Helper()
		req := httptest.NewRequest("GET", "http://"+address+path, nil)
		req.RemoteAddr = "127.0.0.1:54013"
		req.Header.Set("Origin", origin)
		got := httptest.NewRecorder()
		handler.ServeHTTP(got, req)
		if got.Code != status || (expected != "" && got.Body.String() != expected) {
			t.Fatalf("%s: HTTP %d %q，需要 %d %q", path, got.Code, got.Body, status, expected)
		}
	}
	for _, path := range []string{
		"/review/", "/review/review-platform.mjs", "/review-app/assets/index.js", "/reports/review-upload",
		"/reports/some-id/ai-review", "/reports/review-upload/some-id/ai-review",
		"/api/v1/ai-review/read/reports", "/api/v1/reports/some-id/ai-review/runs",
	} {
		check(path, "http://"+address, "review", 200)
	}
	for _, path := range []string{"/login", "/api/v1/auth/session", "/reports", "/api/v1/reports/some-id", "/assets/index.js", "/readyz"} {
		check(path, "", "platform", 200)
	}
	check("/review/", "https://invalid.invalid", "", 403)
	review.Close()
	check("/review/", "", "", 502)
	check("/login", "", "platform", 200)
}
