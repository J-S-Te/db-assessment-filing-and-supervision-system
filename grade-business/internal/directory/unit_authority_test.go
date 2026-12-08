package directory

import (
	"net/http"
	"testing"
)

// TestUnitAuthorityFieldsRoundTrip 用途 核验管理端可维护单位隶属和主管部门，清空后留作未知。
// 参数 t 为实际名录路由及隔离 PostgreSQL 模式的测试上下文。
// 返回值 无。
func TestUnitAuthorityFieldsRoundTrip(t *testing.T) {
	pool := directoryTestPool(t)
	mux := http.NewServeMux()
	Register(mux, pool)
	const collection = "/api/v1/directory/units"
	created := testJSON[entry](t, testRequest(t, mux, http.MethodPost, collection, map[string]any{
		"name": "权威测试单位", "code": "91330802MA1000001W", "district": "柯城区",
		"affiliation": "县", "superiorDepartment": "测试行业主管部门",
	}, http.StatusCreated))
	location := collection + "/" + created.ID
	got := testJSON[entry](t, testRequest(t, mux, http.MethodGet, location, nil, http.StatusOK))
	if got.Affiliation != "县" || got.SuperiorDepartment != "测试行业主管部门" {
		t.Fatalf("已核定属性应能从单位名录读取，实际 %+v", got)
	}

	updated := testJSON[entry](t, testRequest(t, mux, http.MethodPatch, location, map[string]any{
		"expectedVersion": got.Version, "name": "权威单位更名",
	}, http.StatusOK))
	if updated.Affiliation != got.Affiliation || updated.SuperiorDepartment != got.SuperiorDepartment {
		t.Fatal("旧客户端修改其他值时须保留已核定属性")
	}
	testRequest(t, mux, http.MethodPatch, location, map[string]any{
		"expectedVersion": updated.Version, "affiliation": "", "superiorDepartment": "无",
	}, http.StatusOK)
	var affiliationUnknown bool
	var department string
	if err := pool.QueryRow(t.Context(), `SELECT affiliation IS NULL, superior_department
		FROM directory_parties WHERE id=$1`, created.ID).Scan(&affiliationUnknown, &department); err != nil ||
		!affiliationUnknown || department != "无" {
		t.Fatalf("未知和核定无主管部门必须可区分，实际 unknown=%v，department=%q，错误 %v",
			affiliationUnknown, department, err)
	}
}

// TestUnitAuthorityFieldsRequireRegistryScope 用途 防止机构侧自报数据进入受信单位档案字段。
// 参数 t 为不需要调用数据库的范围校验上下文。
// 返回值 无。
func TestUnitAuthorityFieldsRequireRegistryScope(t *testing.T) {
	mux := http.NewServeMux()
	Register(mux, nil)
	testRequest(t, mux, http.MethodPost, scopedDirectory("units", "", "测试机构"), map[string]any{
		"name": "机构报送单位", "code": "91330802MA1000001W", "affiliation": "县",
	}, http.StatusBadRequest)
}
