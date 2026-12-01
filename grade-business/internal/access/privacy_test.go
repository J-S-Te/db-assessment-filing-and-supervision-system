package access

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"grade-business/internal/privacy"
	"grade-business/migrations"
)

const privacyTestPassword = "Local-privacy-fixture-78"

// TestProtectedAccountIdentity 验证敏感登录名和人员标识的库内保护及真实登录。
// 参数 t 为隔离 PostgreSQL 与合成账号的测试上下文。
// 返回值 无。
func TestProtectedAccountIdentity(t *testing.T) {
	pool, ctx, handler := accessPrivacyFixture(t)
	input := AccountInput{Username: "11010120000101001X", PersonKey: "13800000001",
		Name: "测试管理员", Password: privacyTestPassword, Role: SystemAdmin}
	id, err := Provision(ctx, pool, input)
	if err != nil {
		t.Fatal(err)
	}
	var username, personKey string
	err = pool.QueryRow(ctx, `SELECT username,person_key FROM access_accounts WHERE id=$1`, id).
		Scan(&username, &personKey)
	if err != nil {
		t.Fatal(err)
	}
	if username == strings.ToLower(input.Username) || personKey == input.PersonKey {
		t.Fatal("账号或人员标识以明文写入数据库")
	}
	var usernameCiphertext, personKeyCiphertext string
	err = pool.QueryRow(ctx, `SELECT username_ciphertext,person_key_ciphertext FROM access_accounts WHERE id=$1`, id).
		Scan(&usernameCiphertext, &personKeyCiphertext)
	if err != nil || usernameCiphertext == "" || personKeyCiphertext == "" {
		t.Fatalf("缺少用于恢复账号或人员标识的密文，错误=%v", err)
	}
	login := fmt.Sprintf(`{"username":%q,"password":%q}`, input.Username, privacyTestPassword)
	result := accessPrivacyRequest(t, ctx, handler, nil, http.MethodPost, authRoot+"/login", login, http.StatusOK)
	if len(result.Result().Cookies()) != 1 || strings.Contains(result.Body.String(), username) {
		t.Fatal("登录响应应签发会话且不返回查询别名")
	}
	aliasLogin := fmt.Sprintf(`{"username":%q,"password":%q}`, username, privacyTestPassword)
	accessPrivacyRequest(t, ctx, handler, nil, http.MethodPost, authRoot+"/login", aliasLogin, http.StatusUnauthorized)
	duplicateName := input
	duplicateName.PersonKey = "another-person"
	if _, err := Provision(ctx, pool, duplicateName); !errors.Is(err, errProvision) {
		t.Fatalf("重复敏感账号应被唯一约束拒绝，错误=%v", err)
	}
	input.Username = "another-account"
	if _, err := Provision(ctx, pool, input); !errors.Is(err, errProvision) {
		t.Fatalf("重复人员标识应被唯一约束拒绝，错误=%v", err)
	}
}

// TestProtectedRegistrationLifecycle 验证真实申请、精确检索、审批和登录链路。
// 参数 t 为隔离 PostgreSQL 与合成注册资料的测试上下文。
// 返回值 无。
func TestProtectedRegistrationLifecycle(t *testing.T) {
	pool, ctx, handler := accessPrivacyFixture(t)
	admin := accessPrivacyAdmin(t, ctx, pool, handler)
	const username, phone = "11010120000101002X", "13800000002"
	id := accessPrivacySubmit(t, ctx, handler, "91331002MA1000001R", username, phone)
	var storedUsername, storedPhone string
	err := pool.QueryRow(ctx, `SELECT username,phone FROM operator_registrations WHERE id=$1`, id).
		Scan(&storedUsername, &storedPhone)
	if err != nil {
		t.Fatal(err)
	}
	if storedUsername == strings.ToLower(username) || storedPhone == phone {
		t.Fatal("注册账号或联系人手机号以明文写入数据库")
	}
	accessPrivacyRequest(t, ctx, handler, nil, http.MethodGet, registrationRoot, "", http.StatusUnauthorized)
	exact := registrationRoot + "?q=" + url.QueryEscape(username)
	list := accessPrivacyRequest(t, ctx, handler, admin, http.MethodGet, exact, "", http.StatusOK).Body.String()
	assertRegistrationPrivateValues(t, list, strings.ToLower(username), phone, storedUsername, storedPhone)
	for _, query := range []string{username[2:9], storedUsername[5:20]} {
		path := registrationRoot + "?q=" + url.QueryEscape(query)
		response := accessPrivacyRequest(t, ctx, handler, admin, http.MethodGet, path, "", http.StatusOK)
		if strings.Contains(response.Body.String(), id) {
			t.Fatal("子串搜索不可命中受保护的账号或其查询别名")
		}
	}
	const ordinaryName = "fixture-operator-plain"
	ordinaryID := accessPrivacySubmit(t, ctx, handler, "91331003MA10000018", ordinaryName, phone)
	plain := accessPrivacyRequest(t, ctx, handler, admin, http.MethodGet,
		registrationRoot+"?q=OPERATOR-PLAIN", "", http.StatusOK)
	if !strings.Contains(plain.Body.String(), ordinaryID) {
		t.Fatal("普通登录名仍应支持忽略大小写的子串检索")
	}
	accessPrivacyApprove(t, ctx, handler, admin, id, strings.ToLower(username), phone, storedUsername, storedPhone)
	var copied bool
	err = pool.QueryRow(ctx, `SELECT a.username_ciphertext=r.username_ciphertext AND r.username_ciphertext<>''
		FROM operator_registrations r JOIN access_accounts a ON a.id=r.account_id WHERE r.id=$1`, id).
		Scan(&copied)
	if err != nil || !copied {
		t.Fatalf("开户应保留注册时保存的可恢复账号密文，错误=%v", err)
	}
}

// accessPrivacyFixture 启动迁移后的权限路由并装载一次性合成加密密钥。
// 参数 t 为显式隔离 PostgreSQL 的测试上下文。
// 返回值 测试数据库、带保护器的请求上下文和真实权限路由。
func accessPrivacyFixture(t *testing.T) (*pgxpool.Pool, context.Context, http.Handler) {
	t.Helper()
	pool := sessionTestSchema(t)
	if err := migrations.Apply(t.Context(), pool); err != nil {
		t.Fatal(err)
	}
	private, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		t.Fatal(err)
	}
	protector, err := privacy.NewProtector(private, key)
	if err != nil {
		t.Fatal(err)
	}
	return pool, privacy.WithProtector(t.Context(), protector), New(pool).Protect(http.NewServeMux())
}

// accessPrivacyRequest 向真实权限路由发送请求并断言预期状态。
// 参数 t、ctx、handler 为测试上下文和路由，cookie 为可选会话，method、path、body 和 want 为请求及预期状态。
// 返回值 用于核对会话或脱敏展示字段的响应。
func accessPrivacyRequest(t *testing.T, ctx context.Context, handler http.Handler, cookie *http.Cookie,
	method, path, body string, want int,
) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequestWithContext(ctx, method, path, strings.NewReader(body))
	if body != "" {
		r.Header.Set("Content-Type", "application/json")
	}
	if cookie != nil {
		r.AddCookie(cookie)
	}
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	if w.Code != want {
		t.Fatalf("%s 返回 HTTP %d，预期 %d: %s", method, w.Code, want, w.Body)
	}
	return w
}

// accessPrivacyAdmin 通过真实登录获取可以审核申请的合成管理员会话。
// 参数 t、ctx、pool、handler 为隔离测试环境及权限路由。
// 返回值 供后续审批调用使用的会话 Cookie。
func accessPrivacyAdmin(t *testing.T, ctx context.Context, pool *pgxpool.Pool, handler http.Handler) *http.Cookie {
	t.Helper()
	const username = "privacy-fixture-admin"
	id, err := Provision(ctx, pool, AccountInput{Username: username, Name: "审批测试管理员",
		PersonKey: "privacy-fixture-admin", Password: privacyTestPassword, Role: SystemAdmin})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE access_accounts SET must_change_password=false WHERE id=$1`, id); err != nil {
		t.Fatal(err)
	}
	login := fmt.Sprintf(`{"username":%q,"password":%q}`, username, privacyTestPassword)
	w := accessPrivacyRequest(t, ctx, handler, nil, http.MethodPost, authRoot+"/login", login, http.StatusOK)
	return w.Result().Cookies()[0]
}

// accessPrivacySubmit 提交合成注册请求并核对回执不返回本人资料。
// 参数 t、ctx、handler 为测试环境，code、username、phone 为合成注册资料。
// 返回值 后续检索和审核使用的申请标识。
func accessPrivacySubmit(t *testing.T, ctx context.Context, handler http.Handler, code, username, phone string) string {
	t.Helper()
	body := fmt.Sprintf(`{"unitName":"注册加密测试单位","creditCode":%q,"contactName":"测试联系人",
		"areaCode":"330802","username":%q,"phone":%q,"password":%q}`, code, username, phone, privacyTestPassword)
	w := accessPrivacyRequest(t, ctx, handler, nil, http.MethodPost, authRoot+"/operator-registrations", body,
		http.StatusCreated)
	var receipt registrationReceipt
	if err := json.Unmarshal(w.Body.Bytes(), &receipt); err != nil || receipt.ID == "" || receipt.LookupCode == "" ||
		strings.Contains(w.Body.String(), phone) || strings.Contains(w.Body.String(), strings.ToLower(username)) {
		t.Fatalf("受理回执应只返回申请追踪资料，错误=%v", err)
	}
	return receipt.ID
}

// assertRegistrationPrivateValues 核对审核权限内的业务值和禁止下发的库内表示。
// 参数 t 为测试上下文，body 为响应，username、phone 为业务明文，alias、ciphertext 为存储值。
// 返回值 无。
func assertRegistrationPrivateValues(t *testing.T, body, username, phone, alias, ciphertext string) {
	t.Helper()
	if !strings.Contains(body, `"username":"`+username+`"`) || !strings.Contains(body, `"phone":"`+phone+`"`) ||
		strings.Contains(body, alias) || strings.Contains(body, ciphertext) {
		t.Fatal("审核响应必须展示原值且不暴露查询别名或密文")
	}
}

// accessPrivacyApprove 审批加密申请并从真实登录入口验证运营者账号。
// 参数 t、ctx、handler、admin 为测试环境及审核会话，id、username、phone、alias、ciphertext 为申请值。
// 返回值 无。
func accessPrivacyApprove(t *testing.T, ctx context.Context, handler http.Handler, admin *http.Cookie,
	id, username, phone, alias, ciphertext string,
) {
	t.Helper()
	w := accessPrivacyRequest(t, ctx, handler, admin, http.MethodPost, registrationRoot+"/"+id+"/review-actions",
		`{"decision":"approve","verified":true}`, http.StatusOK)
	assertRegistrationPrivateValues(t, w.Body.String(), username, phone, alias, ciphertext)
	login := fmt.Sprintf(`{"username":%q,"password":%q}`, strings.ToUpper(username), privacyTestPassword)
	w = accessPrivacyRequest(t, ctx, handler, nil, http.MethodPost, authRoot+"/login", login, http.StatusOK)
	if !strings.Contains(w.Body.String(), string(Operator)) || len(w.Result().Cookies()) != 1 {
		t.Fatal("审批后应可使用原凭据登录并获得运营者会话")
	}
}
