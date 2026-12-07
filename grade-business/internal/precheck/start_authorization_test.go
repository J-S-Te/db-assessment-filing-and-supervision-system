package precheck

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestStartHTTPAcceptsOptionalAuthorization 用途 验证预审启动接受可选授权且拒绝伪造字段。
// 参数 t 为 HTTP 测试上下文。
// 返回值 无；只有合法申请才会访问备案快照。
func TestStartHTTPAcceptsOptionalAuthorization(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		valid      bool
	}{
		{"旧空请求", "", true},
		{"省略授权字段", "{}", true},
		{"显式授权", `{"authorizeExternalProcessing":true}`, true},
		{"显式不授权", `{"authorizeExternalProcessing":false}`, true},
		{"未知身份字段", `{"authorizeExternalProcessing":true,"authorizedBy":"伪造账号"}`, false},
		{"非法空值", `{"authorizeExternalProcessing":null}`, false},
		{"非布尔值", `{"authorizeExternalProcessing":"true"}`, false},
		{"重复授权字段", `{"authorizeExternalProcessing":true,"authorizeExternalProcessing":false}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			called := false
			service := New(nil, func(context.Context, string) (Snapshot, error) {
				called = true
				return Snapshot{}, ErrNotFound
			})
			request := httptest.NewRequest(http.MethodPost, "/api/v1/filings/filing/prechecks",
				strings.NewReader(tc.body))
			request.Header.Set("Content-Type", "application/json")
			response := httptest.NewRecorder()
			service.startHTTP(response, request)
			want := http.StatusBadRequest
			if tc.valid {
				want = http.StatusNotFound
			}
			if response.Code != want || called != tc.valid {
				t.Fatalf("响应 %d，访问备案快照 %t：%s", response.Code, called, response.Body.String())
			}
		})
	}
}
