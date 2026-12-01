package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"grade-business/internal/access"
	"grade-business/internal/app"
	"grade-business/internal/cases"
	"grade-business/internal/precheck"
)

const (
	smokeTestReport = "17989dfd-7aaa-4906-b9a3-2bd40463d001"
	smokeTestFile   = "17989dfd-7aaa-4906-b9a3-2bd40463d002"
)

// TestSmokeRequiresAuthorizedReportAndOriginal 验证探针登录后核对报告及原件分片。
// 参数 t 为使用合成报告的测试上下文。
// 返回值 无，状态码、页面、会话或原件校验不足时失败。
func TestSmokeRequiresAuthorizedReportAndOriginal(t *testing.T) {
	for _, test := range []struct {
		name string
		back bool
	}{
		{name: "real chain"},
		{name: "missing range support", back: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			endpoint := "/api/v1/reports/" + smokeTestReport
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/login" {
					w.Header().Set("Content-Type", "text/html; charset=utf-8")
					fmt.Fprint(w, `<!doctype html><html><div id="app"></div></html>`)
					return
				}
				if r.URL.Path == "/api/v1/auth/login" {
					if r.Method != http.MethodPost {
						t.Error("登录必须使用 POST")
					}
					http.SetCookie(w, &http.Cookie{Name: "grade_business_session", Value: "synthetic", Path: "/", Secure: true})
					w.Header().Set("Content-Type", "application/json")
					fmt.Fprint(w, `{"roleCode":"ROLE_REGULATOR","areaCode":"331002","mustChangePassword":false}`)
					return
				}
				if _, err := r.Cookie("grade_business_session"); err != nil {
					w.WriteHeader(http.StatusUnauthorized)
					return
				}
				w.Header().Set("Content-Type", "application/json")
				switch r.URL.Path {
				case "/api/v1/auth/session":
					fmt.Fprint(w, `{"roleCode":"ROLE_REGULATOR","areaCode":"331002","mustChangePassword":false}`)
				case endpoint:
					fmt.Fprintf(w, `{"id":%q}`, smokeTestReport)
				case endpoint + "/attachments":
					fmt.Fprintf(w, `{"items":[{"id":%q,"kind":"report_file","size":15}]}`, smokeTestFile)
				case endpoint + "/attachments/" + smokeTestFile:
					if r.Header.Get("Range") != "bytes=0-0" {
						t.Error("探针必须只读取一个字节")
					}
					if !test.back {
						w.Header().Set("Content-Range", "bytes 0-0/15")
						w.WriteHeader(http.StatusPartialContent)
					}
					fmt.Fprint(w, "%")
				case "/review/":
					w.Header().Set("Content-Type", "text/html; charset=utf-8")
					fmt.Fprint(w, `<html><body data-page="platform-review"></body></html>`)
				case "/api/v1/auth/logout":
					w.WriteHeader(http.StatusNoContent)
				default:
					w.WriteHeader(http.StatusNotFound)
				}
			}))
			defer server.Close()
			base, err := url.Parse(server.URL)
			if err != nil {
				t.Fatal(err)
			}
			cfg := smokeConfig{base: base, username: "test-regulator", password: "synthetic", area: "331002",
				report: smokeTestReport, attachment: smokeTestFile, checkReview: true}
			err = runSmoke(t.Context(), cfg, server.Client())
			if test.back && (err == nil || !strings.Contains(err.Error(), "报告附件分片")) {
				t.Fatalf("缺少分片必须阻止发布，实际错误：%v", err)
			}
			if !test.back && err != nil {
				t.Fatal(err)
			}
		})
	}
}

// TestSmokeConfigRejectsUnprotectedPublicOrigin 验证公网探针拒绝明文和失效标识。
// 参数 t 为本地环境配置测试上下文。
// 返回值 无，弱化公网探针目标约束时失败。
func TestSmokeConfigRejectsUnprotectedPublicOrigin(t *testing.T) {
	t.Setenv("GRADE_SMOKE_BASE_URL", "http://example.invalid")
	t.Setenv("GRADE_SMOKE_USERNAME", "test-regulator")
	t.Setenv("GRADE_SMOKE_PASSWORD", "synthetic")
	t.Setenv("GRADE_SMOKE_REPORT_ID", smokeTestReport)
	t.Setenv("GRADE_SMOKE_ATTACHMENT_ID", smokeTestFile)
	if _, err := loadSmokeConfig(); err == nil {
		t.Fatal("接受了公网明文探针地址")
	}
	t.Setenv("GRADE_SMOKE_BASE_URL", "https://example.invalid")
	if _, err := loadSmokeConfig(); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GRADE_SMOKE_ATTACHMENT_ID", "../../invalid")
	if _, err := loadSmokeConfig(); err == nil {
		t.Fatal("接受了无效附件标识")
	}
}

// TestReleaseSmokeWithIsolatedDB 联合验证显式迁移、真实监管会话及报告原件验收。
// 参数 t 提供隔离数据库配置、合成账号及附件，未设置专用 DSN 时跳过。
// 返回值 无，缺失迁移、权限链路或分片失败时测试失败。
func TestReleaseSmokeWithIsolatedDB(t *testing.T) {
	dsn := os.Getenv("GRADE_ACCESS_TEST_DSN")
	if dsn == "" {
		t.Skip("需要单独隔离的 GRADE_ACCESS_TEST_DSN")
	}
	db := accessTestSchema(t, dsn)
	if err := prepareSchema(t.Context(), db, true); err == nil {
		t.Fatal("显式迁移模式接受了空数据库")
	}
	if err := prepareSchema(t.Context(), db, false); err != nil {
		t.Fatal(err)
	}
	if err := prepareSchema(t.Context(), db, true); err != nil {
		t.Fatal(err)
	}
	directory := t.TempDir()
	attachments := t.TempDir()
	writeSmokeFixture(t, directory, attachments)
	records, err := cases.New(db, attachments, "隔离发布探针测试")
	if err != nil {
		t.Fatal(err)
	}
	unit, _, org, _ := accessSubjects(t, db)
	filing := accessFiling(t, db, "RELEASE-SMOKE", "权限单位甲", "权限机构甲", unit, org)
	const account = "release-smoke-test"
	if _, err := access.Provision(t.Context(), db, access.AccountInput{
		Username: account, Name: "合成探针账号", Role: access.Regulator, AreaCode: "331002",
		PersonKey: account, Password: testInitialPassword,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(t.Context(), `INSERT INTO business_cases
		(id, kind, number, system_name, organization_name, assessment_org, filing_id, status, risk, submitted_at)
		VALUES ($1, 'report', 'RELEASE-SMOKE-REPORT', '合成测评系统', '权限单位甲', '权限机构甲', $2,
		        'pending_initial', 'low', now())`, smokeTestReport, filing); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(t.Context(), `INSERT INTO case_attachments (id, case_id, kind, file_name, file_key, size_bytes)
		VALUES ($1,$2,'report_file','synthetic.pdf',$3,7)`, smokeTestFile, smokeTestReport, strings.Repeat("a", 48)); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewUnstartedServer(nil)
	pages, err := app.Frontend(os.DirFS(directory))
	if err != nil {
		t.Fatal(err)
	}
	cfg := settings{address: server.Listener.Addr().String(), assets: directory,
		accessOptions: access.Options{SecureCookies: true}}
	handler := routes(cfg, db, records, precheck.New(db, materialSource(records)), pages)
	seed := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Host = cfg.address
		handler.ServeHTTP(w, r)
	})
	accessLogin(t, accessRequest(t, seed), account, "331002")
	server.Config.Handler = handler
	server.StartTLS()
	defer server.Close()
	base, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	probe := smokeConfig{base: base, username: account, password: testUpdatedPassword, area: "331002",
		report: smokeTestReport, attachment: smokeTestFile, checkReview: true}
	if err := runSmoke(t.Context(), probe, server.Client()); err != nil {
		t.Fatal(err)
	}
}

// writeSmokeFixture 组装隔离验收所需的两个页面和有实际字节的合成报告。
// 参数 t 为测试，directory 为静态资源位置，attachments 为临时原件目录。
// 返回值 无，合成资源写入失败则停止测试。
func writeSmokeFixture(t *testing.T, directory, attachments string) {
	t.Helper()
	if err := os.Mkdir(filepath.Join(directory, "review"), 0700); err != nil {
		t.Fatal(err)
	}
	for path, body := range map[string]string{
		filepath.Join(directory, "index.html"):              `<html><div id="app"></div></html>`,
		filepath.Join(directory, "review/integrated.html"):  `<html><body data-page="platform-review"></body></html>`,
		filepath.Join(attachments, strings.Repeat("a", 48)): "%PDF-1\n",
	} {
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
}
