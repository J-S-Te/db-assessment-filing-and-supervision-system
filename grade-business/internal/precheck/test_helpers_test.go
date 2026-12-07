package precheck

import "testing"

// startAuthorized 用途 以测试账号发起预审，避免未授权分支改变模型链路断言。
// 参数 t 为测试上下文，service 为预审服务，filing 为备案标识。
// 返回值 新建批次或发起错误。
func startAuthorized(t *testing.T, service *Service, filing string) (Job, error) {
	t.Helper()
	return service.startWithAuthorization(t.Context(), filing, false, "test-actor")
}
