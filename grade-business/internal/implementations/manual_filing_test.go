package implementations

import (
	"net/http"
	"testing"
)

// TestInstitutionManualFiling 验证机构保存手填备案、回读关联信息及机构范围。
// 参数 t 为隔离 PostgreSQL 和真实业务路由的测试上下文。
// 返回值 无。
func TestInstitutionManualFiling(t *testing.T) {
	pool := isolatedImplementationPool(t)
	mux := implementationTestMux(t, pool)
	filingID := implementationTestFiling(t, pool, "MANUAL-BA-01", approved)
	foreign := implementationTestFiling(t, pool, "MANUAL-BA-02", approved)
	implementationTestFiling(t, pool, "MANUAL-BA-03", initial)
	setImplementationFilingInstitution(t, pool, foreign, "另一家机构")
	endpoint := firstImplementationPath + firstImplementationScope()
	body := map[string]any{
		"type": routine, "reporter": "测试人员", "plannedStart": "2027-01-04",
		"plannedEnd": "2027-01-07", "plan": "系统迁移及影响范围。",
	}
	body["filing"] = map[string]string{
		"number": " manual-ba-01 ", "systemName": " 测试系统 ", "organizationName": " 测试单位 ",
	}
	created := decodeResponse[mutation](t, callImplementation(mux, http.MethodPost, endpoint, body), 201)
	result := decodeResponse[detail](t, callImplementation(mux, http.MethodGet,
		firstImplementationPath+"/"+created.ID+firstImplementationScope(), nil), 200)
	if result.FilingID != filingID || result.FilingNumber != "MANUAL-BA-01" ||
		result.SystemName != "测试系统" || result.OrganizationName != "测试单位" || result.Contact != "" {
		t.Fatalf("手填备案报备回读不符：%+v", result)
	}
	assertManualFilingRejected(t, mux, endpoint, body)
}

// assertManualFilingRejected 核对编号、名称、范围及请求结构均受服务端校验。
// 参数 t、mux 为测试与业务路由，endpoint 为机构路径，body 为刚使用过的测试输入。
// 返回值 无。
func assertManualFilingRejected(t *testing.T, mux *http.ServeMux, endpoint string, body map[string]any) {
	t.Helper()
	filing := body["filing"].(map[string]string)
	for _, number := range []string{"MANUAL-BA-02", "MANUAL-BA-03", "MANUAL-BA-不存在"} {
		filing["number"] = number
		result := decodeResponse[map[string]string](t, callImplementation(mux,
			http.MethodPost, endpoint, body), 400)
		if result["code"] != "invalid_filing" {
			t.Fatalf("无权或无效备案应统一拒绝：%+v", result)
		}
	}
	filing["number"], filing["systemName"] = "MANUAL-BA-01", "另一个系统"
	result := decodeResponse[map[string]string](t, callImplementation(mux,
		http.MethodPost, endpoint, body), 400)
	if result["code"] != "invalid_filing" {
		t.Fatalf("备案系统不匹配应拒绝：%+v", result)
	}
	filing["systemName"], filing["organizationName"] = "测试系统", "另一个单位"
	result = decodeResponse[map[string]string](t, callImplementation(mux, http.MethodPost, endpoint, body), 400)
	if result["code"] != "invalid_filing" {
		t.Fatalf("备案单位不匹配应拒绝：%+v", result)
	}
	filing["organizationName"] = ""
	decodeResponse[map[string]string](t, callImplementation(mux,
		http.MethodPost, endpoint, body), 400)
}
