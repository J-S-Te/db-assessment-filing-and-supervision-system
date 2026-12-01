package implementations

import (
	"net/http"
	"testing"
)

// TestInstitutionManualFiling 用途 验证机构可用三项信息匹配全部已通过备案并提交报备。
// 参数 t 为隔离 PostgreSQL 和真实业务路由的测试上下文。
// 返回值 无。
func TestInstitutionManualFiling(t *testing.T) {
	pool := isolatedImplementationPool(t)
	mux := implementationTestMux(t, pool)
	filingID := implementationTestFiling(t, pool, "MANUAL-BA-01", approved)
	foreign := implementationTestFiling(t, pool, "MANUAL-BA-02", approved)
	implementationTestFiling(t, pool, "MANUAL-BA-03", initial)
	unassigned := implementationTestFiling(t, pool, "MANUAL-BA-04", approved)
	cancelled := implementationTestFiling(t, pool, "MANUAL-BA-05", approved)
	setImplementationFilingInstitution(t, pool, foreign, "另一家机构")
	setOperatorFilingField(t, pool, "UPDATE business_cases SET assessment_org='',operator_origin=true WHERE id=$1", unassigned)
	setOperatorFilingField(t, pool, "UPDATE business_cases SET cancelled_at=now() WHERE id=$1", cancelled)
	endpoint := firstImplementationPath + firstImplementationScope()
	body := map[string]any{
		"type": routine, "reporter": "测试人员", "plannedStart": "2027-01-04",
		"plannedEnd": "2027-01-07", "plan": "系统迁移及影响范围。",
	}
	for _, filing := range []struct{ id, number, stored, institution string }{
		{filingID, " manual-ba-01 ", "MANUAL-BA-01", firstImplementationInstitution},
		{foreign, "MANUAL-BA-02", "MANUAL-BA-02", "另一家机构"},
		{unassigned, "MANUAL-BA-04", "MANUAL-BA-04", ""},
	} {
		body["filing"] = map[string]string{
			"number": filing.number, "systemName": " 测试系统 ", "organizationName": " 测试单位 ",
		}
		created := decodeResponse[mutation](t, callImplementation(mux, http.MethodPost, endpoint, body), 201)
		result := decodeResponse[detail](t, callImplementation(mux, http.MethodGet,
			firstImplementationPath+"/"+created.ID+firstImplementationScope(), nil), 200)
		if result.FilingID != filing.id || result.FilingNumber != filing.stored ||
			result.SystemName != "测试系统" || result.OrganizationName != "测试单位" ||
			result.AssessmentOrg != firstImplementationInstitution || result.Contact != "" {
			t.Fatalf("手填备案报备回读不符：%+v", result)
		}
		readQuota := firstImplementationPath + "/quota" + firstImplementationScope() + "&filingId=" + filing.id
		decodeResponse[quota](t, callImplementation(mux, http.MethodGet, readQuota, nil), 200)
		if sent := institutionImplementationAction(t, mux, created, "submit", 200); sent.Status != submitted {
			t.Fatalf("有效备案的提交状态 = %+v", sent)
		}
		var institution string
		err := pool.QueryRow(t.Context(), "SELECT assessment_org FROM business_cases WHERE id=$1", filing.id).Scan(&institution)
		if err != nil || institution != filing.institution {
			t.Fatalf("备案机构应保留原值，实际 %q，查询错误 %v", institution, err)
		}
	}
	assertManualFilingRejected(t, mux, endpoint, body)
}

// assertManualFilingRejected 用途 核对未通过、注销、不存在和填报信息不符的备案均被拒绝。
// 参数 t、mux 为测试与业务路由，endpoint 为机构路径，body 为刚使用过的测试输入。
// 返回值 无。
func assertManualFilingRejected(t *testing.T, mux *http.ServeMux, endpoint string, body map[string]any) {
	t.Helper()
	filing := body["filing"].(map[string]string)
	for _, number := range []string{"MANUAL-BA-03", "MANUAL-BA-05", "MANUAL-BA-不存在"} {
		filing["number"] = number
		result := decodeResponse[map[string]string](t, callImplementation(mux,
			http.MethodPost, endpoint, body), 400)
		if result["code"] != "invalid_filing" {
			t.Fatalf("无效备案应统一拒绝：%+v", result)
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
