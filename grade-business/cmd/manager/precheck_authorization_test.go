package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"grade-business/internal/access"
	"grade-business/internal/cases"
	"grade-business/internal/precheck"
	"grade-business/migrations"
)

type precheckAuthorizationReceipt struct {
	ID           string     `json:"id"`
	AuthorizedBy string     `json:"authorizedBy,omitempty"`
	AuthorizedAt *time.Time `json:"authorizedAt,omitempty"`
}

// TestFilingPrecheckAuthorizationOnIsolatedDB 用途 核对真实会话授权、批次去重和历史归档。
// 参数 t 为测试上下文，仅连接明确设置的隔离测试库。
// 返回值 无；授权身份、时间或批次边界不符合预期时失败。
func TestFilingPrecheckAuthorizationOnIsolatedDB(t *testing.T) {
	dsn := os.Getenv("GRADE_BUSINESS_TEST_DSN")
	if dsn == "" {
		t.Skip("需要隔离的 GRADE_BUSINESS_TEST_DSN")
	}
	config, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal("备案预审集成测试连接配置无效")
	}
	if config.ConnConfig.Database != "grade_business_test" {
		t.Fatal("备案预审集成测试仅能使用 grade_business_test")
	}
	db := accessTestSchema(t, dsn)
	if err := migrations.Apply(t.Context(), db); err != nil {
		t.Fatal(err)
	}
	unit, _, org, _ := accessSubjects(t, db)
	filing := accessFiling(t, db, "Access-precheck", "权限单位甲", "权限机构甲", unit, org)
	records, err := cases.New(db, t.TempDir(), "备案授权测试")
	if err != nil {
		t.Fatal(err)
	}
	hit := accessRequest(t, routes(settings{address: "127.0.0.1:18549"}, db, records,
		precheck.New(db, materialSource(records)), http.NotFoundHandler()))
	admin := access.AccountInput{Username: "precheck-authorization-admin", Name: "预审管理员",
		Role: access.SystemAdmin, Password: testInitialPassword, PersonKey: "precheck-authorizer"}
	accountID, err := access.Provision(t.Context(), db, admin)
	if err != nil {
		t.Fatal(err)
	}
	session := accessLogin(t, hit, admin.Username)
	assertFilingPrecheckAuthorization(t, db, hit, session, filing, accountID)
}

// assertFilingPrecheckAuthorization 用途 检查授权回执只属于发起时确认的批次。
// 参数 t、db、hit 为测试、隔离数据库、应用路由，session、filing、accountID 为实际会话、备案及账号。
// 返回值 无；读取、重复请求或归档出现错误时失败。
func assertFilingPrecheckAuthorization(t *testing.T, db *pgxpool.Pool, hit requestAccess,
	session *http.Cookie, filing, accountID string,
) {
	t.Helper()
	endpoint := "/api/v1/filings/" + filing + "/prechecks"
	consent := map[string]bool{"authorizeExternalProcessing": true}
	hit(nil, http.MethodPost, endpoint, consent, http.StatusUnauthorized)
	confirmed := readPrecheckAuthorization(t, hit(session, http.MethodPost, endpoint, consent, http.StatusAccepted))
	if confirmed.ID == "" || confirmed.AuthorizedBy != accountID || confirmed.AuthorizedAt == nil {
		t.Fatalf("提交未返回会话授权回执：%+v", confirmed)
	}
	duplicate := readPrecheckAuthorization(t, hit(session, http.MethodPost, endpoint+"?force=true", nil, http.StatusAccepted))
	if duplicate.ID != confirmed.ID || duplicate.AuthorizedBy != accountID ||
		duplicate.AuthorizedAt == nil || !duplicate.AuthorizedAt.Equal(*confirmed.AuthorizedAt) {
		t.Fatalf("继续处理同批任务时授权回执发生变化：%+v", duplicate)
	}
	if _, err := db.Exec(t.Context(), `UPDATE filing_prechecks SET status='succeeded' WHERE id=$1`, confirmed.ID); err != nil {
		t.Fatal(err)
	}
	legacy := readPrecheckAuthorization(t, hit(session, http.MethodPost, endpoint, nil, http.StatusAccepted))
	if legacy.ID == "" || legacy.ID == confirmed.ID || legacy.AuthorizedBy != "" || legacy.AuthorizedAt != nil {
		t.Fatalf("旧请求未建立无授权记录的新批次：%+v", legacy)
	}
	if _, err := db.Exec(t.Context(), `UPDATE filing_prechecks SET status='running' WHERE id=$1`, legacy.ID); err != nil {
		t.Fatal(err)
	}
	active := readPrecheckAuthorization(t, hit(session, http.MethodPost, endpoint, consent, http.StatusAccepted))
	if active.ID != legacy.ID || active.AuthorizedBy != "" || active.AuthorizedAt != nil {
		t.Fatalf("已运行的批次不应补写授权回执：%+v", active)
	}
	archived := readPrecheckAuthorization(t, hit(session, http.MethodGet, endpoint+"/"+confirmed.ID, nil, http.StatusOK))
	if archived.ID != confirmed.ID || archived.AuthorizedBy != accountID ||
		archived.AuthorizedAt == nil || !archived.AuthorizedAt.Equal(*confirmed.AuthorizedAt) {
		t.Fatalf("归档批次授权回执未保留：%+v", archived)
	}
}

// readPrecheckAuthorization 用途 解析 HTTP 响应中的批次标识与授权回执。
// 参数 t 为测试上下文，response 为已校验状态的 HTTP 响应。
// 返回值 公开授权回执；响应无效时结束测试。
func readPrecheckAuthorization(t *testing.T, response *httptest.ResponseRecorder) precheckAuthorizationReceipt {
	t.Helper()
	var receipt precheckAuthorizationReceipt
	if err := json.Unmarshal(response.Body.Bytes(), &receipt); err != nil {
		t.Fatal(err)
	}
	return receipt
}
