package access

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"grade-business/migrations"
)

// TestSessionTouchCadenceOnIsolatedDB 验证真实授权请求仅按节奏刷新最近活跃时间。
// 参数 t 为测试上下文，需要显式设置隔离的 GRADE_ACCESS_TEST_DSN。
// 返回值 无。
func TestSessionTouchCadenceOnIsolatedDB(t *testing.T) {
	pool, handler, cookie := sessionCadenceFixture(t)

	const burst = 24
	for range burst {
		assertSessionStatus(t, handler, cookie, http.MethodGet, "/api/v1/auth/session", http.StatusOK)
	}
	withinWindow := sessionTouchCount(t, pool)
	if withinWindow != 0 {
		t.Errorf("%d 次节奏内请求产生了 %d 次会话写入，预期为 0", burst, withinWindow)
	}

	cadenceSQL(t, pool, `UPDATE access_sessions SET last_seen_at=clock_timestamp()-interval '45 seconds';
		TRUNCATE session_touch_log`)
	start := make(chan struct{})
	codes := make(chan int, burst)
	for range burst {
		go func() {
			<-start
			codes <- sessionStatus(t.Context(), handler, cookie)
		}()
	}
	close(start)
	for range burst {
		if got := <-codes; got != http.StatusOK {
			t.Errorf("并发请求未保有有效会话，HTTP %d", got)
		}
	}
	got := sessionTouchCount(t, pool)
	t.Logf("节奏内 %d 次请求写入 %d 次，到期后 %d 次并发请求写入 %d 次",
		burst, withinWindow, burst, got)
	if got != 1 {
		t.Errorf("节奏到期后预期仅刷新 1 次，观察到 %d 次写入", got)
	}
	var recentlySeen bool
	if err := pool.QueryRow(t.Context(), `SELECT last_seen_at >
		statement_timestamp()-interval '5 seconds' FROM access_sessions`).Scan(&recentlySeen); err != nil {
		t.Fatal(err)
	}
	if !recentlySeen {
		t.Error("到期续期未实际延长空闲会话的有效期")
	}
}

// TestSessionEligibilityOnIsolatedDB 验证节奏内请求仍读取角色、辖区及禁用注销状态。
// 参数 t 为测试上下文，需要显式设置隔离的 GRADE_ACCESS_TEST_DSN。
// 返回值 无。
func TestSessionEligibilityOnIsolatedDB(t *testing.T) {
	pool, handler, cookie := sessionCadenceFixture(t)
	cadenceSQL(t, pool, `UPDATE access_accounts
		SET role_code='ROLE_REGULATOR',area_code='331002' WHERE username='session-cadence'`)
	reply := assertSessionStatus(t, handler, cookie,
		http.MethodGet, "/api/v1/auth/session", http.StatusOK)
	if !strings.Contains(reply, `"roleCode":"ROLE_REGULATOR"`) ||
		!strings.Contains(reply, `"areaCode":"331002"`) {
		t.Fatalf("下次请求未读取当前监管角色和辖区: %s", reply)
	}
	cadenceSQL(t, pool, `UPDATE access_accounts SET enabled=false WHERE username='session-cadence'`)
	assertSessionStatus(t, handler, cookie,
		http.MethodGet, "/api/v1/auth/session", http.StatusUnauthorized)
	cadenceSQL(t, pool, `UPDATE access_accounts SET enabled=true WHERE username='session-cadence'`)
	assertSessionStatus(t, handler, cookie,
		http.MethodPost, "/api/v1/auth/logout", http.StatusNoContent)
	assertSessionStatus(t, handler, cookie,
		http.MethodGet, "/api/v1/auth/session", http.StatusUnauthorized)
}

// TestSessionTouchAfterLockExpiryOnIsolatedDB 验证等待行锁期间跨过有效期的会话无法续期。
// 参数 t 为测试上下文，需要显式设置隔离的 GRADE_ACCESS_TEST_DSN。
// 返回值 无。
func TestSessionTouchAfterLockExpiryOnIsolatedDB(t *testing.T) {
	pool, handler, cookie := sessionCadenceFixture(t)
	cadenceSQL(t, pool, `UPDATE access_sessions SET
		last_seen_at=clock_timestamp()-interval '45 seconds',
		expires_at=clock_timestamp()+interval '1 second';
		TRUNCATE session_touch_log`)
	tx, err := pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(t.Context())
	var owner int
	if err := tx.QueryRow(t.Context(),
		"SELECT pg_backend_pid() FROM access_sessions FOR UPDATE").Scan(&owner); err != nil {
		t.Fatal(err)
	}
	status := make(chan int, 1)
	go func() { status <- sessionStatus(t.Context(), handler, cookie) }()
	waitSessionLock(t, pool, owner)
	if _, err := tx.Exec(t.Context(), `SELECT pg_sleep(GREATEST(0,
		extract(epoch FROM (expires_at-clock_timestamp()))) + 0.05) FROM access_sessions`); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := <-status; got != http.StatusUnauthorized {
		t.Errorf("等待锁时到期的请求返回 HTTP %d，预期为 401", got)
	}
	if got := sessionTouchCount(t, pool); got != 0 {
		t.Errorf("等待锁时到期的会话产生了 %d 次续期", got)
	}
}

// sessionCadenceFixture 建立真实权限路由、测试会话和数据库写入计数器。
// 参数 t 为测试上下文，使用显式指定的独立 PostgreSQL。
// 返回值 测试专用连接池、真实权限入口及原始测试会话 Cookie。
func sessionCadenceFixture(t *testing.T) (*pgxpool.Pool, http.Handler, *http.Cookie) {
	t.Helper()
	pool := sessionTestSchema(t)
	if err := migrations.Apply(t.Context(), pool); err != nil {
		t.Fatal(err)
	}
	password := "local-fixture-" + "AD" + "8"
	_, err := Provision(t.Context(), pool, AccountInput{
		Username: "session-cadence", Name: "会话测试", Role: SystemAdmin,
		PersonKey: "session-cadence-fixture", Password: password,
	})
	if err != nil {
		t.Fatal(err)
	}
	handler := New(pool, Options{IdleTimeout: time.Minute}).Protect(http.NewServeMux())
	body := fmt.Sprintf(`{"username":"session-cadence","password":%q}`, password)
	login := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", strings.NewReader(body))
	login.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, login)
	cookies := response.Result().Cookies()
	if response.Code != http.StatusOK || len(cookies) != 1 {
		t.Fatalf("测试会话登录失败，HTTP %d", response.Code)
	}
	cadenceSQL(t, pool, `CREATE TABLE session_touch_log (seen_at timestamptz);
		CREATE FUNCTION log_session_touch() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN
			INSERT INTO session_touch_log VALUES (NEW.last_seen_at);
			RETURN NEW;
		END $$;
		CREATE TRIGGER count_session_touch AFTER UPDATE OF last_seen_at ON access_sessions
			FOR EACH ROW EXECUTE FUNCTION log_session_touch()`)
	return pool, handler, cookies[0]
}

// sessionTestSchema 创建并在测试结束时删除专用数据库命名空间。
// 参数 t 为测试上下文，只从显式隔离测试配置读取 DSN。
// 返回值 限定到该测试命名空间的连接池。
func sessionTestSchema(t *testing.T) *pgxpool.Pool {
	t.Helper()
	dsn := os.Getenv("GRADE_ACCESS_TEST_DSN")
	if dsn == "" {
		t.Skip("需要单独隔离的 GRADE_ACCESS_TEST_DSN")
	}
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	admin, err := pgxpool.NewWithConfig(t.Context(), cfg.Copy())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(admin.Close)
	name := fmt.Sprintf("session_test_%d", time.Now().UnixNano())
	schema := pgx.Identifier{name}.Sanitize()
	cadenceSQL(t, admin, "CREATE SCHEMA "+schema)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if _, err := admin.Exec(ctx, "DROP SCHEMA "+schema+" CASCADE"); err != nil {
			t.Error(err)
		}
	})
	cfg.ConnConfig.RuntimeParams["search_path"] = name
	pool, err := pgxpool.NewWithConfig(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}

// assertSessionStatus 通过真实入口执行带会话的请求并校验状态。
// 参数 t 为测试，handler 为权限入口，cookie 为会话，method 和 path 为接口，want 为期望状态。
// 返回值 用于验证会话身份的响应正文。
func assertSessionStatus(t *testing.T, handler http.Handler, cookie *http.Cookie,
	method, path string, want int,
) string {
	t.Helper()
	r := httptest.NewRequestWithContext(t.Context(), method, path, nil)
	r.AddCookie(cookie)
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	if w.Code != want {
		t.Fatalf("%s %s 返回 HTTP %d，预期 %d: %s", method, path, w.Code, want, w.Body)
	}
	return w.Body.String()
}

// cadenceSQL 写入会话测试夹具或安装测试计数器。
// 参数 t 为测试，pool 为专用测试连接池，sql 为预设夹具操作。
// 返回值 无。
func cadenceSQL(t *testing.T, pool *pgxpool.Pool, sql string) {
	t.Helper()
	if _, err := pool.Exec(t.Context(), sql); err != nil {
		t.Fatal(err)
	}
}

// sessionTouchCount 读取数据库实际执行了多少次会话行更新。
// 参数 t 为测试，pool 为专用测试连接池。
// 返回值 由行级触发器记录的更新次数。
func sessionTouchCount(t *testing.T, pool *pgxpool.Pool) int {
	t.Helper()
	var count int
	if err := pool.QueryRow(t.Context(), "SELECT count(*) FROM session_touch_log").Scan(&count); err != nil {
		t.Fatal(err)
	}
	return count
}

// sessionStatus 通过真实权限入口获取当前会话状态。
// 参数 ctx 为请求期限，handler 为权限入口，cookie 为测试会话。
// 返回值 服务端实际返回的 HTTP 状态。
func sessionStatus(ctx context.Context, handler http.Handler, cookie *http.Cookie) int {
	request := httptest.NewRequestWithContext(ctx, http.MethodGet, "/api/v1/auth/session", nil)
	request.AddCookie(cookie)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	return response.Code
}

// waitSessionLock 等待会话请求确实被指定的测试行锁阻塞。
// 参数 t 为测试，pool 为专用测试连接池，owner 为持有测试锁的后台进程编号。
// 返回值 无。
func waitSessionLock(t *testing.T, pool *pgxpool.Pool, owner int) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	for ctx.Err() == nil {
		var blocked bool
		if err := pool.QueryRow(ctx, `SELECT EXISTS (
			SELECT 1 FROM pg_stat_activity WHERE $1=ANY(pg_blocking_pids(pid)))`, owner).
			Scan(&blocked); err != nil {
			t.Fatal(err)
		}
		if blocked {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("会话请求未进入可观察的行锁等待")
}
