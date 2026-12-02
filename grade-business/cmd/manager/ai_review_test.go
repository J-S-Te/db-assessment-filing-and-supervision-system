package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"grade-business/internal/access"
	"grade-business/internal/app"
	"grade-business/internal/cases"
	"grade-business/internal/precheck"
	"grade-business/migrations"
)

// TestAIReviewOnIsolatedDB 用途：通过原平台登录验证 M8 会话、角色、辖区和撤权。
// 参数：t 为测试环境，数据库来自显式隔离配置。
// 返回值：无；没有数据库配置时明确跳过，其余偏差失败。
func TestAIReviewOnIsolatedDB(t *testing.T) {
	dsn := os.Getenv("GRADE_ACCESS_TEST_DSN")
	if dsn == "" {
		t.Skip("需要单独隔离的 GRADE_ACCESS_TEST_DSN")
	}
	db := accessTestSchema(t, dsn)
	if err := migrations.Apply(t.Context(), db); err != nil {
		t.Fatal(err)
	}
	unit, otherUnit, org, otherOrg := accessSubjects(t, db)
	ownF := accessFiling(t, db, "AI-OWN", "权限单位甲", "权限机构甲", unit, org)
	otherF := accessFiling(t, db, "AI-OTHER", "权限单位乙", "权限机构乙", otherUnit, otherOrg)
	var quzhouUnit string
	if err := db.QueryRow(t.Context(), `
		INSERT INTO directory_parties (kind,scope_name,name,code,district)
		VALUES ('unit','权限单位丙','权限单位丙','913308020000000001','柯城区')
		RETURNING id::text`).Scan(&quzhouUnit); err != nil {
		t.Fatal(err)
	}
	quzhouF := accessFiling(t, db, "AI-QUZHOU", "权限单位丙", "权限机构甲", quzhouUnit, org)
	makeReport := func(filing, num, status string) string {
		var id string
		err := db.QueryRow(t.Context(), `
			INSERT INTO business_cases (kind,number,system_name,organization_name,
				assessment_org,filing_id,risk,status,submitted_at)
			SELECT 'report',$2,system_name,organization_name,assessment_org,id,'low',$3,
				CASE WHEN $3<>'draft' THEN clock_timestamp() END
			FROM business_cases WHERE id=$1 RETURNING id::text`, filing, num, status).Scan(&id)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	own := makeReport(ownF, "AI-REPORT-OWN", "pending_initial")
	other := makeReport(otherF, "AI-REPORT-OTHER", "approved")
	quzhou := makeReport(quzhouF, "AI-REPORT-QUZHOU", "pending_final")
	draft := makeReport(ownF, "AI-REPORT-DRAFT", "draft")
	draftKey := strings.Repeat("a", 48)
	var materialID string
	err := db.QueryRow(t.Context(), `
		INSERT INTO case_attachments (case_id,kind,file_name,file_key,size_bytes)
		VALUES ($1,'report_file','synthetic.pdf',$2,1) RETURNING id::text`,
		draft, draftKey).Scan(&materialID)
	if err != nil {
		t.Fatal(err)
	}
	assets := t.TempDir()
	if err := os.Mkdir(filepath.Join(assets, "review"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(assets, "review/integrated.html"), []byte("real-ai-review-entry"), 0600); err != nil {
		t.Fatal(err)
	}
	attachments := t.TempDir()
	if err := os.WriteFile(filepath.Join(attachments, draftKey), []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	pdf, err := os.ReadFile("../../internal/reportextract/testdata/text.pdf")
	if err != nil {
		t.Fatal(err)
	}
	addPDF := func(reportID, key string) string {
		t.Helper()
		if err := os.WriteFile(filepath.Join(attachments, key), pdf, 0600); err != nil {
			t.Fatal(err)
		}
		var id string
		err := db.QueryRow(t.Context(), `INSERT INTO case_attachments
		  (case_id,kind,file_name,file_key,size_bytes)
		  VALUES ($1,'report_file','report.pdf',$2,$3) RETURNING id::text`,
			reportID, key, len(pdf)).Scan(&id)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	ownPDF := addPDF(own, strings.Repeat("b", 48))
	otherPDF := addPDF(other, strings.Repeat("c", 48))
	records, err := cases.New(db, attachments, "M8测试")
	if err != nil {
		t.Fatal(err)
	}
	h := routes(settings{address: "127.0.0.1:18549", assets: assets, reviewWindows: app.ReviewWindows{}}, db, records, precheck.New(db, materialSource(records)), http.NotFoundHandler())
	hit := accessRequest(t, h)
	accounts := []access.AccountInput{
		{Username: "ai-admin", Name: "合成管理员", Role: access.SystemAdmin},
		{Username: "ai-area", Name: "合成区县监管员", Role: access.Regulator, AreaCode: "331002"},
		{Username: "ai-city", Name: "合成市级监管员", Role: access.Regulator, AreaCode: "331000"},
		{Username: "ai-org", Name: "合成机构", Role: access.OrgAdmin, SubjectID: org},
		{Username: "ai-unit", Name: "合成运营者", Role: access.Operator, SubjectID: unit},
	}
	for _, a := range accounts {
		a.Password = testInitialPassword
		if a.SubjectID == "" {
			a.PersonKey = a.Username
		}
		if _, err = access.Provision(t.Context(), db, a); err != nil {
			t.Fatal(err)
		}
	}
	hit(nil, "GET", "/review/", nil, 303)
	hit(nil, "GET", "/api/v1/ai-review/context", nil, 401)
	first := hit(nil, "POST", "/api/v1/auth/login", map[string]string{"username": "ai-admin", "password": testInitialPassword}, 200).Result().Cookies()[0]
	redirect := hit(first, "GET", "/review/", nil, 303).Header().Get("Location")
	if redirect != "/account/password?redirect=%2Freview%2F" {
		t.Fatalf("审核入口首登改密丢失返回地址：%q", redirect)
	}
	hit(first, "GET", "/api/v1/ai-review/context", nil, 403)
	hit(nil, "POST", "/api/v1/auth/login", map[string]string{
		"username": "ai-area", "password": testInitialPassword, "areaCode": "331003",
	}, 401)
	admin := accessLogin(t, hit, "ai-admin")
	area := accessLogin(t, hit, "ai-area", "331002")
	city := accessLogin(t, hit, "ai-city", "331000")
	institution := accessLogin(t, hit, "ai-org")
	operator := accessLogin(t, hit, "ai-unit")
	for _, cookie := range []*http.Cookie{admin, area, city} {
		hit(cookie, "GET", "/review/", nil, 200)
		res := hit(cookie, "GET", "/api/v1/ai-review/context", nil, 200)
		platform := hit(cookie, "GET", "/api/v1/auth/session", nil, 200)
		if !bytes.Equal(res.Body.Bytes(), platform.Body.Bytes()) ||
			!strings.Contains(res.Body.String(), "admin.grade.report.audit") {
			t.Fatal("审核入口与主系统会话权限不一致")
		}
	}
	for _, cookie := range []*http.Cookie{institution, operator} {
		hit(cookie, "GET", "/review/", nil, 403)
		hit(cookie, "GET", "/api/v1/ai-review/context", nil, 403)
	}
	for _, scenario := range []struct {
		name   string
		cookie *http.Cookie
		ids    []string
	}{
		{"区县监管员", area, []string{own}},
		{"市级监管员", city, []string{own, other}},
		{"系统管理员", admin, []string{own, other, quzhou, draft}},
	} {
		var response struct{ Items []struct{ ID string } }
		body := hit(scenario.cookie, "GET", "/api/v1/reports", nil, 200).Body.Bytes()
		if err := json.Unmarshal(body, &response); err != nil {
			t.Fatal(err)
		}
		if len(response.Items) != len(scenario.ids) {
			t.Fatalf("%s读取了错误数量的报告：%d", scenario.name, len(response.Items))
		}
		for _, item := range response.Items {
			if !slices.Contains(scenario.ids, item.ID) {
				t.Fatalf("%s读取了范围外的报告", scenario.name)
			}
		}
	}
	stream := "/api/v1/reports/" + own + "/attachments/" + ownPDF + "/pdf-stream"
	hit(nil, "GET", stream, nil, 401)
	hit(institution, "GET", stream, nil, 403)
	hit(area, "GET", "/api/v1/reports/"+other+"/attachments/"+otherPDF+"/pdf-stream", nil, 404)
	ranged := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:18549"+stream, nil)
	ranged.AddCookie(area)
	ranged.Header.Set("Range", "bytes=0-31")
	result := httptest.NewRecorder()
	h.ServeHTTP(result, ranged)
	if result.Code != http.StatusPartialContent || !bytes.Equal(result.Body.Bytes(), pdf[:32]) ||
		result.Header().Get("Content-Type") != "application/pdf" ||
		result.Header().Get("Content-Disposition") != "inline" {
		t.Fatalf("原件分片响应不符：状态 %d，长度 %d", result.Code, result.Body.Len())
	}
	head := hit(area, "HEAD", stream, nil, 200)
	if head.Header().Get("X-Report-SHA256") != fmt.Sprintf("%x", sha256.Sum256(pdf)) || head.Body.Len() != 0 {
		t.Fatal("HEAD 未返回实际附件摘要或意外返回了正文")
	}
	hit(area, "GET", "/api/v1/reports/"+own, nil, 200)
	hit(area, "GET", "/api/v1/reports/"+own+"/review-history", nil, 200)
	hit(area, "GET", "/api/v1/reports/"+other, nil, 404)
	hit(area, "GET", "/api/v1/reports/"+other+"/attachments", nil, 404)
	hit(area, "GET", "/api/v1/reports/"+other+"/review-history", nil, 404)
	hit(area, "GET", "/api/v1/reports/"+draft, nil, 404)
	hit(area, "GET", "/api/v1/reports/"+draft+"/attachments", nil, 404)
	hit(area, "GET", "/api/v1/reports/"+draft+"/attachments/"+materialID, nil, 404)
	hit(area, "GET", "/api/v1/reports/"+draft+"/review-history", nil, 404)
	hit(city, "GET", "/api/v1/reports/"+other, nil, 200)
	hit(city, "GET", "/api/v1/reports/"+quzhou, nil, 404)
	hit(admin, "GET", "/api/v1/reports/"+other, nil, 200)
	hit(admin, "GET", "/api/v1/reports/"+quzhou, nil, 200)
	hit(admin, "GET", "/api/v1/reports/"+draft+"/attachments", nil, 200)
	hit(admin, "GET", "/api/v1/reports/"+draft+"/attachments/"+materialID, nil, 200)
	if _, err = db.Exec(t.Context(), `UPDATE access_accounts SET enabled=false WHERE username='ai-area'`); err != nil {
		t.Fatal(err)
	}
	hit(area, "GET", "/api/v1/ai-review/context", nil, 401)
	hit(area, "GET", "/review/", nil, 303)
	hit(admin, "POST", "/api/v1/auth/logout", nil, 204)
	hit(admin, "GET", "/review/", nil, 303)
}
