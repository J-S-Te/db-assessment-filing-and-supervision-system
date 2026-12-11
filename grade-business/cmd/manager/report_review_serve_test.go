package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"grade-business/internal/access"
	"grade-business/internal/aireview"
	"grade-business/internal/cases"
	"grade-business/migrations"
)

// TestIndependentReportReviewRoutes 用途：核对独立服务的真实会话、只读边界及静态资源。
// 参数：t 为测试环境，PostgreSQL 必须来自明确指定的隔离实例。
// 返回值：无；平台写接口或未授权报告可经审核服务访问时失败。
func TestIndependentReportReviewRoutes(t *testing.T) {
	dsn := os.Getenv("GRADE_ACCESS_TEST_DSN")
	if dsn == "" {
		t.Skip("需要单独隔离的 GRADE_ACCESS_TEST_DSN")
	}
	db := accessTestSchema(t, dsn)
	if err := migrations.Apply(t.Context(), db); err != nil {
		t.Fatal(err)
	}
	if err := aireview.VerifySchema(t.Context(), db); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	records, err := cases.New(db, filepath.Join(root, "materials"), "合成审核")
	if err != nil {
		t.Fatal(err)
	}
	engine := &reportTestEngine{}
	service, err := aireview.New(db, records, engine, filepath.Join(root, "artifacts"))
	if err != nil {
		t.Fatal(err)
	}
	assets := filepath.Join(root, "assets")
	for _, dir := range []string{"review", "assets"} {
		if err := os.MkdirAll(filepath.Join(assets, dir), 0700); err != nil {
			t.Fatal(err)
		}
	}
	for name, content := range map[string]string{
		"index.html":                 "report-review-vue",
		"review/integrated.html":     "<body data-page=\"platform-review\"></body>",
		"review/review-platform.mjs": "export const review = true;",
		"assets/report.js":           "export const page = true;",
	} {
		if err := os.WriteFile(filepath.Join(assets, name), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	review, err := reportReviewRoutes(settings{}, db, records, service, os.DirFS(assets))
	if err != nil {
		t.Fatal(err)
	}
	platformHandler := access.New(db).Protect(http.NewServeMux())
	platform := accessRequest(t, platformHandler)
	platformHTTP := httptest.NewServer(platformHandler)
	defer platformHTTP.Close()
	if _, err := access.Provision(t.Context(), db, access.AccountInput{
		Username: "independent-review", Name: "合成审核管理员", PersonKey: "independent-review",
		Role: access.SystemAdmin, Password: testInitialPassword,
	}); err != nil {
		t.Fatal(err)
	}
	cookie := accessLogin(t, platform, "independent-review")
	hit := accessRequest(t, review)
	hit(nil, "GET", "/review/", nil, 303)
	hit(nil, "GET", "/api/v1/ai-review/context", nil, 401)
	hit(nil, "GET", reviewReadPath+"/reports", nil, 401)
	hit(cookie, "GET", "/api/v1/ai-review/context", nil, 200)
	hit(cookie, "GET", reviewReadPath+"/reports", nil, 200)
	hit(cookie, "GET", reviewReadPath+"/knowledge", nil, 200)
	hit(cookie, "POST", reviewReadPath+"/reports", map[string]string{}, 405)
	hit(cookie, "GET", reviewReadPath+"/auth/session", nil, 404)
	hit(cookie, "GET", "/api/v1/reports", nil, 403)
	hit(cookie, "GET", "/filings", nil, 404)
	hit(cookie, "GET", "/reports/review-upload", nil, 200)
	hit(cookie, "GET", reviewAssetPath+"/assets/report.js", nil, 200)
	hit(cookie, "GET", "/assets/report.js", nil, 404)
	page := hit(cookie, "GET", "/review/", nil, 200).Body.String()
	if !strings.Contains(page, "data-review-read-api") || !strings.Contains(page, reviewReadPath) {
		t.Fatal("工作台未使用独立服务的资料读取路径")
	}
	standbyService, err := aireview.New(db, records, nil, filepath.Join(root, "artifacts"))
	if err != nil {
		t.Fatal(err)
	}
	standby, err := reportReviewRoutes(settings{reportReviewStandby: true}, db, records, standbyService, os.DirFS(assets))
	if err != nil {
		t.Fatal(err)
	}
	standbyHit := accessRequest(t, standby)
	standbyHit(cookie, "GET", "/review/", nil, 200)
	caps := standbyHit(cookie, "GET", "/api/v1/ai-review/capabilities", nil, 200).Body.String()
	if !strings.Contains(caps, `"enabled":false`) {
		t.Fatal("交接期只读实例不得开放审核")
	}
	standbyHit(cookie, "POST", "/api/v1/ai-review/uploads", nil, 503)

	// 使用独立服务处理真实入队，执行器仅在合成测试内保持任务运行。
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	part, err := form.CreateFormFile("file", "synthetic.pdf")
	if err != nil {
		t.Fatal(err)
	}
	pdf, err := os.ReadFile("../../internal/reportextract/testdata/text.pdf")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(part, bytes.NewReader(pdf)); err != nil {
		t.Fatal(err)
	}
	if err := form.Close(); err != nil {
		t.Fatal(err)
	}
	const uploadKey = "e362b69b-3b9b-4c35-a3d5-a51b34081db2"
	upload := httptest.NewRequest(http.MethodPost, "/api/v1/ai-review/uploads?requestId="+uploadKey, &body)
	upload.Header.Set("Content-Type", form.FormDataContentType())
	upload.AddCookie(cookie)
	response := httptest.NewRecorder()
	review.ServeHTTP(response, upload)
	var attachment cases.Attachment
	if response.Code != http.StatusCreated || json.Unmarshal(response.Body.Bytes(), &attachment) != nil {
		t.Fatalf("独立审核的合成上传失败：HTTP %d", response.Code)
	}
	input := aireview.StartInput{
		AttachmentID: attachment.ID, ExpectedProfile: engine.Profile(), ExpectedRevision: 0,
		Pages: "1", Mode: "DETERMINISTIC", IdempotencyKey: uploadKey, Authorized: true,
	}
	runs := "/api/v1/reports/" + attachment.ID + "/ai-review/runs"
	hit(cookie, "POST", runs, input, http.StatusAccepted)
	engine.hold.Store(true)
	ctx, stop := context.WithCancel(t.Context())
	stopped := make(chan struct{})
	go func() { defer close(stopped); service.Run(ctx) }()
	defer func() { stop(); <-stopped }()
	deadline := time.Now().Add(5 * time.Second)
	for engine.calls.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if engine.calls.Load() != 1 {
		t.Fatal("独立进程没有认领合成审核任务")
	}
	platformHTTP.Close()
	engine.hold.Store(false)
	deadline = time.Now().Add(5 * time.Second)
	for {
		current := hit(cookie, "GET", runs+"/latest", nil, 200).Body.String()
		if strings.Contains(current, "COMPLETED_WITH_GAPS") {
			break
		}
		if time.Now().After(deadline) || strings.Contains(current, "INTERRUPTED") || strings.Contains(current, "FAILED") {
			t.Fatalf("平台停止后独立审核未正常完成：%s", current)
		}
		time.Sleep(20 * time.Millisecond)
	}
	platform(cookie, "POST", "/api/v1/auth/logout", nil, http.StatusNoContent)
	hit(cookie, "GET", "/api/v1/ai-review/context", nil, 401)
}
