package operability

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestRouteLatencyUsesRegisteredPattern 验证路由统计覆盖授权克隆并始终隐藏真实请求参数。
// 参数 t 为测试上下文。
// 返回值 无。
func TestRouteLatencyUsesRegisteredPattern(t *testing.T) {
	var log bytes.Buffer
	observer := New()
	observer.logger = slog.New(slog.NewJSONHandler(&log, nil))
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/items/{id}", func(w http.ResponseWriter, r *http.Request) {
		if r.PathValue("id") == "" {
			http.Error(w, "no path binding", http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("/provider/{destination}/{$}", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	clones := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mux.ServeHTTP(w, r.WithContext(r.Context()))
	})
	handler := observer.Wrap(clones, mux)
	for _, id := range []string{"id-redacted-one", "id-redacted-two"} {
		r := httptest.NewRequest(http.MethodGet, "/api/v1/items/"+id+"?search=search-redacted", nil)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != http.StatusNoContent {
			t.Fatalf("包装后的路由返回 HTTP %d", w.Code)
		}
	}
	r := httptest.NewRequest(http.MethodConnect, "http://example.test/provider/route-redacted", nil)
	handler.ServeHTTP(httptest.NewRecorder(), r)
	observer.logRoutes()

	for _, forbidden := range []string{"id-redacted", "search-redacted", "route-redacted"} {
		if strings.Contains(log.String(), forbidden) {
			t.Fatalf("观测日志包含请求值 %q: %s", forbidden, &log)
		}
	}
	events := map[string]map[string]any{}
	for _, entry := range logEntries(t, &log) {
		route, _ := entry["route"].(string)
		events[route] = entry
	}
	if got := events["GET /api/v1/items/{id}"]["requests"]; got != float64(2) {
		t.Fatalf("相同路由的两个请求未合并: %#v", events)
	}
	if len(events) != 2 || events["unmatched"]["requests"] != float64(1) {
		t.Fatalf("CONNECT 请求未归入固定观测分组: %#v", events)
	}
	log.Reset()
	observer.logRoutes()
	if log.Len() != 0 {
		t.Fatalf("上个观测窗口的请求被重复计入: %s", &log)
	}
}

// logEntries 解析结构化观测日志以验证实际输出字段。
// 参数 t 为测试上下文，log 为应用日志缓冲区。
// 返回值 按输出顺序解析的日志记录。
func logEntries(t *testing.T, log *bytes.Buffer) []map[string]any {
	t.Helper()
	records := []map[string]any{}
	for _, line := range strings.Split(strings.TrimSpace(log.String()), "\n") {
		var entry map[string]any
		if err := json.Unmarshal([]byte(line), &entry); err != nil {
			t.Fatal(err)
		}
		records = append(records, entry)
	}
	return records
}
