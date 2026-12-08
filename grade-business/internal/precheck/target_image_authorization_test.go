package precheck

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestTargetImageAuthorizationRequiresTextConsent 用途 保证旧批次文本授权不会隐含完整目标图的外发。
// 参数 t 为预审请求授权测试的上下文。
// 返回值 无，隐含授权或非法字段通过时测试失败。
func TestTargetImageAuthorizationRequiresTextConsent(t *testing.T) {
	for _, tc := range []struct {
		body             string
		accepted, images bool
	}{
		{`{"authorizeExternalProcessing":true}`, true, false},
		{`{"authorizeExternalProcessing":true,"authorizeTargetImages":true}`, true, true},
		{`{"authorizeTargetImages":true}`, false, false},
		{`{"authorizeExternalProcessing":true,"authorizeTargetImages":null}`, false, false},
	} {
		req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(tc.body))
		req.Header.Set("Content-Type", "application/json")
		_, images, valid := parsePrecheckAuthorization(httptest.NewRecorder(), req)
		if valid != tc.accepted || images != tc.images {
			t.Fatalf("外发授权解码错误: %s -> valid=%t images=%t", tc.body, valid, images)
		}
	}
}
