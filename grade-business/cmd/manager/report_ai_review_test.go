package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"grade-business/internal/access"
	"grade-business/internal/aireview"
	"grade-business/internal/app"
	"grade-business/internal/cases"
	"grade-business/internal/precheck"
	"grade-business/migrations"
)

// TestStandaloneReportUpload 用途：验证独立原件、审核任务及结果的端到端隔离。
// 参数：t 为 Go 测试上下文，数据库由隔离的 GRADE_ACCESS_TEST_DSN 提供。
// 返回值：无。使用合成 PDF 与执行器，覆盖重复提交、源文件预览和账号越权。
func TestStandaloneReportUpload(t *testing.T) {
	dsn := os.Getenv("GRADE_ACCESS_TEST_DSN")
	if dsn == "" {
		t.Skip("需要隔离的 GRADE_ACCESS_TEST_DSN")
	}
	db := accessTestSchema(t, dsn)
	if err := migrations.Apply(t.Context(), db); err != nil {
		t.Fatal(err)
	}
	records, err := cases.New(db, t.TempDir(), "合成上传测试")
	if err != nil {
		t.Fatal(err)
	}
	engine := &reportTestEngine{}
	jobs, err := aireview.New(db, records, engine, filepath.Join(t.TempDir(), "review"))
	if err != nil {
		t.Fatal(err)
	}
	handler := routes(settings{address: "127.0.0.1:18549"}, db, records, precheck.New(db, materialSource(records)),
		http.NotFoundHandler(), runtimeServices{reportReview: jobs})
	hit := accessRequest(t, handler)
	for _, name := range []string{"upload-owner", "upload-other"} {
		_, err := access.Provision(t.Context(), db, access.AccountInput{
			Username: name, Name: "上传集成测试", PersonKey: name, Role: access.SystemAdmin, Password: testInitialPassword,
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	owner := accessLogin(t, hit, "upload-owner")
	other := accessLogin(t, hit, "upload-other")
	pdf, err := os.ReadFile("../../internal/reportextract/testdata/text.pdf")
	if err != nil {
		t.Fatal(err)
	}
	digest := fmt.Sprintf("%x", sha256.Sum256(pdf))
	const endpoint = "/api/v1/ai-review/uploads"
	const uploadKey = "00000000-0000-0000-0000-000000000010"
	upload := func(cookie *http.Cookie, name string, content []byte, want int) cases.Attachment {
		t.Helper()
		var body bytes.Buffer
		form := multipart.NewWriter(&body)
		part, err := form.CreateFormFile("file", name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := part.Write(content); err != nil {
			t.Fatal(err)
		}
		if err := form.Close(); err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequest("POST", "http://127.0.0.1:18549"+endpoint+"?requestId="+uploadKey, &body)
		r.Header.Set("Content-Type", form.FormDataContentType())
		if cookie != nil {
			r.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("上传 HTTP %d，期望 %d：%s", w.Code, want, w.Body.String())
		}
		var attachment cases.Attachment
		if want == 201 && json.Unmarshal(w.Body.Bytes(), &attachment) != nil {
			t.Fatal("上传未返回合法材料")
		}
		return attachment
	}
	upload(nil, "独立报告.pdf", pdf, 401)
	upload(owner, "独立报告.docx", pdf, 400)
	upload(owner, "独立报告.pdf", []byte("不是 PDF"), 400)
	upload(owner, "独立报告.pdf", nil, 413)
	saved := upload(owner, "独立报告.pdf", pdf, 201)
	if saved.ID == "" || upload(owner, "独立报告.pdf", pdf, 201).ID != saved.ID {
		t.Fatal("同一上传请求应只生成一份原件")
	}
	upload(owner, "另一份报告.pdf", pdf, 409)
	otherSaved := upload(other, "独立报告.pdf", pdf, 201)
	if otherSaved.ID == "" || otherSaved.ID == saved.ID {
		t.Fatal("上传请求的幂等范围必须按账号隔离")
	}
	metadata := endpoint + "/" + saved.ID
	original := metadata + "/pdf"
	hit(nil, "GET", endpoint, nil, 401)
	if listed := hit(owner, "GET", endpoint, nil, 200).Body.String(); !strings.Contains(listed, saved.ID) || strings.Contains(listed, otherSaved.ID) {
		t.Fatalf("独立上传列表必须按账号隔离：%s", listed)
	}
	if listed := hit(other, "GET", endpoint, nil, 200).Body.String(); !strings.Contains(listed, otherSaved.ID) || strings.Contains(listed, saved.ID) {
		t.Fatalf("另一账号的独立上传列表发生越权混入：%s", listed)
	}
	hit(owner, "GET", metadata, nil, 200)
	hit(other, "GET", metadata, nil, 404)
	hit(other, "GET", original, nil, 404)
	if got := hit(owner, "HEAD", original, nil, 200).Header().Get("X-Report-SHA256"); got != digest {
		t.Fatalf("独立原件摘要 = %s，期望 %s", got, digest)
	}
	r := httptest.NewRequest("GET", "http://127.0.0.1:18549"+original, nil)
	r.AddCookie(owner)
	r.Header.Set("Range", "bytes=0-15")
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	if w.Code != 206 || !bytes.Equal(w.Body.Bytes(), pdf[:16]) {
		t.Fatalf("独立原件 Range 读取失败，HTTP %d", w.Code)
	}
	hit(owner, "GET", "/api/v1/reports/"+saved.ID, nil, 404)
	var casesCount int
	if err = db.QueryRow(t.Context(), "SELECT count(*) FROM business_cases").Scan(&casesCount); err != nil || casesCount != 0 {
		t.Fatalf("独立上传不应登记为业务报告，实际 %d：%v", casesCount, err)
	}

	path := "/api/v1/reports/" + saved.ID + "/ai-review/runs"
	input := aireview.StartInput{AttachmentID: saved.ID, ExpectedProfile: engine.Profile(), ExpectedRevision: 0,
		Pages: "all", Mode: "DETERMINISTIC", IdempotencyKey: uploadKey, Authorized: true}
	hit(other, "POST", path, input, 404)
	result := hit(owner, "POST", path, input, 202)
	var job aireview.Job
	if err = json.Unmarshal(result.Body.Bytes(), &job); err != nil || job.ID == "" ||
		job.ReportID != saved.ID || job.SourceSHA256 != digest || job.Pages == "all" {
		t.Fatalf("未从独立原件冻结整报任务：%+v %v", job, err)
	}
	if retry := hit(owner, "POST", path, input, 202).Body.String(); !strings.Contains(retry, job.ID) {
		t.Fatal("审核任务重试生成了新批次")
	}
	ctx, stop := context.WithCancel(t.Context())
	stopped := make(chan struct{})
	go func() { defer close(stopped); jobs.Run(ctx) }()
	defer func() { stop(); <-stopped }()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		result = hit(owner, "GET", path+"/latest", nil, 200)
		body := result.Body.String()
		if strings.Contains(body, `"status":"FAILED"`) {
			t.Fatal(body)
		}
		if strings.Contains(body, `"status":"COMPLETED_WITH_GAPS"`) {
			if !strings.Contains(body, `"primary_page":1`) || !strings.Contains(body, digest) {
				t.Fatal("独立审核未返回原件来源", body)
			}
			if listed := hit(owner, "GET", endpoint, nil, 200).Body.String(); !strings.Contains(listed, saved.ID) || !strings.Contains(listed, `"latestRunStatus":"COMPLETED_WITH_GAPS"`) {
				t.Fatalf("独立上传列表未同步最新审核状态：%s", listed)
			}
			if strings.Contains(body, `"human_decision"`) {
				t.Fatal("未操作的发现应保留机器结果，默认显示由页面处理")
			}
			hit(other, "GET", path+"/latest", nil, 404)
			frozen := hit(owner, "GET", path+"/"+job.ID+"/original", nil, 200)
			if !bytes.Equal(frozen.Body.Bytes(), pdf) {
				t.Fatal("审核归档与上传原件字节不同")
			}
			decisions := path + "/" + job.ID + "/decisions"
			pass := map[string]string{"item_id": "finding:f-1", "decision": "DISMISSED", "comment": "人工核实属于误报"}
			hit(nil, "POST", decisions, pass, 401)
			hit(other, "POST", decisions, pass, 404)
			hit(owner, "POST", decisions, map[string]string{"item_id": "finding:unknown", "decision": "DISMISSED"}, 404)
			hit(owner, "POST", decisions, map[string]string{"item_id": "finding:f-1", "decision": "NEEDS_CHECK"}, 400)
			receipt := hit(owner, "POST", decisions, pass, 200).Body.String()
			if !strings.Contains(receipt, `"decision":"DISMISSED"`) || !strings.Contains(receipt, "decided_at") {
				t.Fatal("缺少通过的保存回执", receipt)
			}
			if again := hit(owner, "POST", decisions, pass, 200).Body.String(); again != receipt {
				t.Fatal("重试应返回相同保存回执", again)
			}
			if refreshed := hit(owner, "GET", path+"/latest", nil, 200).Body.String(); !strings.Contains(refreshed, `"human_decision":{"decision":"DISMISSED"`) {
				t.Fatal("重新打开批次后未读到通过", refreshed)
			}
			hit(owner, "POST", decisions, map[string]string{"item_id": "finding:f-1", "decision": "CONFIRMED"}, 200)
			if refreshed := hit(owner, "GET", path+"/latest", nil, 200).Body.String(); !strings.Contains(refreshed, `"human_decision":{"decision":"CONFIRMED"`) {
				t.Fatal("重新打开批次后未读到不通过", refreshed)
			}
			var records int
			var machineUnchanged bool
			err = db.QueryRow(t.Context(), `SELECT
				(SELECT count(*) FROM report_ai_review_decisions WHERE run_id=$1),
				result->'findings' @> '[{"finding_id":"f-1"}]' AND NOT (result->'findings'->0 ? 'human_decision')
				FROM report_ai_review_runs WHERE id=$1`, job.ID).Scan(&records, &machineUnchanged)
			if err != nil || records != 2 || !machineUnchanged {
				t.Fatalf("判定应追加两条历史，机器发现应保留：%d %v %v", records, machineUnchanged, err)
			}
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("独立审核未到达完成状态")
}

type reportTestEngine struct {
	calls      atomic.Int64
	hold       atomic.Bool
	finishHold atomic.Bool
	bad        atomic.Bool
}

// Profile 用途：标记本地合成执行器。
// 参数：无。
// 返回值：固定合成依赖身份，不表示真实模型配置。
func (e *reportTestEngine) Profile() string { return "synthetic-report-engine-v1" }

// Capabilities 用途：提供集成测试所需的合成能力。
// 参数：无。
// 返回值：不含真实外部服务的测试能力。
func (e *reportTestEngine) Capabilities() aireview.Capabilities {
	return aireview.Capabilities{Profile: e.Profile(), Enabled: true, Modes: []string{"DETERMINISTIC", "SEMANTIC", "AI"}, MaxPages: 100, ParserCalls: 2, ReviewCalls: 2, MaxTokens: 10000, ProcessingNotice: "仅本地合成集成测试，无真实出站调用"}
}

// Execute 用途：在临时原件上生成明确标记的合成结果，模拟任务阶段和取消。
// 参数：ctx 控制测试；input 为隔离任务；stage 持久化各阶段。
// 返回值：合成最终结果或取消错误，不调用真实模型。
func (e *reportTestEngine) Execute(ctx context.Context, input aireview.Input, stage func(string) error) (aireview.Output, error) {
	e.calls.Add(1)
	for e.hold.Load() {
		select {
		case <-ctx.Done():
			return aireview.Output{}, ctx.Err()
		case <-time.After(10 * time.Millisecond):
		}
	}
	for _, name := range []string{"PARSING", "REVIEWING", "VALIDATING"} {
		if err := stage(name); err != nil {
			return aireview.Output{}, err
		}
	}
	for e.finishHold.Load() {
		select {
		case <-ctx.Done():
			return aireview.Output{}, ctx.Err()
		case <-time.After(10 * time.Millisecond):
		}
	}
	source := input.Job.SourceSHA256
	if e.bad.Load() {
		source = strings.Repeat("f", 64)
	}
	scope := "report/" + input.Job.ReportID + "/source/" + input.Job.SourceSHA256
	mode := "OFFLINE_DETERMINISTIC"
	if input.Job.Mode == "AI" || input.Job.Mode == "SEMANTIC" {
		mode = "AUTHORIZED_REAL_MODEL_REVIEW"
	}
	publication := strings.Repeat("c", 64)
	raw, _ := json.Marshal(map[string]any{
		"schema_version": "lp-final-review-result-1", "fixture_kind": "SYNTHETIC", "run_id": "synthetic-" + input.Job.ID, "status": "COMPLETED_WITH_GAPS",
		"identity":        map[string]any{"tenant_id": "grade-business", "source_sha256": source, "report_id": source, "publication_sha256": publication},
		"intake_identity": map[string]any{"publication_contract": "dbdp-parsed-report-29", "source_sha256": source, "publication_sha256": publication, "tenant_id": "grade-business", "access_scope": scope},
		"evidence_index":  map[string]any{"access_scope": scope, "anchors": []any{map[string]any{"id": "source/1", "source_kind": "REPORT_OBSERVATION", "source_sha256": source, "page_no_1based": 1, "quote": "合成原文 <img src=x>", "localization": "PAGE", "revision": "synthetic"}}},
		"checks":          []any{map[string]any{"instance_id": "i-1", "run_id": "synthetic-" + input.Job.ID, "rule_id": "SYNTHETIC-RULE", "result": "FINDING", "source_refs": []string{"source/1"}, "finding_ids": []string{"f-1"}, "counter_evidence_refs": []string{}}},
		"findings":        []any{map[string]any{"finding_id": "f-1", "run_id": "synthetic-" + input.Job.ID, "instance_id": "i-1", "title": "合成问题", "priority": "P1", "kind": "REPORT_QUALITY", "source_refs": []string{"source/1"}, "counter_evidence_refs": []string{}}},
		"metrics":         map[string]any{"execution_mode": mode, "actual_network_calls": 0, "result_counts": map[string]int{"FINDING": 1}},
		"coverage":        map[string]int{"planned_checks": 1, "terminal_checks": 1}, "versions": map[string]string{"code_revision": "synthetic"}, "limitations": []string{"仅合成接口测试"},
	})
	return aireview.Output{Result: raw, PublicationSHA256: publication}, nil
}

// TestReportAIReviewLifecycle 用途：用原登录和真实隔离 PostgreSQL 验证任务、结果及证据全链路。
// 参数：t 为测试上下文；数据库必须由 GRADE_ACCESS_TEST_DSN 显式指定。
// 返回值：无；无数据库时跳过，权限、原件、幂等和任务状态偏差时失败。
func TestReportAIReviewLifecycle(t *testing.T) {
	dsn := os.Getenv("GRADE_ACCESS_TEST_DSN")
	if dsn == "" {
		t.Skip("需要隔离的 GRADE_ACCESS_TEST_DSN")
	}
	db := accessTestSchema(t, dsn)
	if err := migrations.Apply(t.Context(), db); err != nil {
		t.Fatal(err)
	}
	unit, otherUnit, org, otherOrg := accessSubjects(t, db)
	ownF := accessFiling(t, db, "M8-SRC-A", "权限单位甲", "权限机构甲", unit, org)
	otherF := accessFiling(t, db, "M8-SRC-B", "权限单位乙", "权限机构乙", otherUnit, otherOrg)
	makeReport := func(filing, num string) string {
		var id string
		err := db.QueryRow(t.Context(), `INSERT INTO business_cases(kind,number,system_name,organization_name,assessment_org,filing_id,risk,status,submitted_at)
      SELECT 'report',$2,system_name,organization_name,assessment_org,id,'low','pending_initial',now() FROM business_cases WHERE id=$1 RETURNING id::text`, filing, num).Scan(&id)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	report, other := makeReport(ownF, "M8-REPORT-A"), makeReport(otherF, "M8-REPORT-B")
	files := t.TempDir()
	pdf, err := os.ReadFile("../../internal/reportextract/testdata/text.pdf")
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(pdf)
	digest := hex.EncodeToString(sum[:])
	key := strings.Repeat("a", 48)
	if err = os.WriteFile(filepath.Join(files, key), pdf, 0600); err != nil {
		t.Fatal(err)
	}
	var attachment string
	if err = db.QueryRow(t.Context(), `INSERT INTO case_attachments(case_id,kind,file_name,file_key,size_bytes,upload_digest) VALUES($1,'report_file','合成测评报告.pdf',$2,$3,$4) RETURNING id::text`, report, key, len(pdf), digest).Scan(&attachment); err != nil {
		t.Fatal(err)
	}
	records, err := cases.New(db, files, "M8合成测试")
	if err != nil {
		t.Fatal(err)
	}
	engine := &reportTestEngine{}
	jobs, err := aireview.New(db, records, engine, filepath.Join(t.TempDir(), "private"))
	if err != nil {
		t.Fatal(err)
	}
	cfg := settings{address: "127.0.0.1:18549", reviewWindows: app.ReviewWindows{}}
	handler := routes(cfg, db, records, precheck.New(db, materialSource(records)), http.NotFoundHandler(), runtimeServices{reportReview: jobs})
	hit := accessRequest(t, handler)
	for _, account := range []access.AccountInput{
		{Username: "m8-run-admin", Name: "合成管理员", PersonKey: "m8-run-person-a", Role: access.SystemAdmin, Password: testInitialPassword},
		{Username: "m8-run-area", Name: "合成监管员", PersonKey: "m8-run-person-b", Role: access.Regulator, AreaCode: "331002", Password: testInitialPassword},
		{Username: "m8-run-org", Name: "合成机构", Role: access.OrgAdmin, SubjectID: org, Password: testInitialPassword},
		{Username: "m8-run-unit", Name: "合成单位", Role: access.Operator, SubjectID: unit, Password: testInitialPassword},
	} {
		if _, err = access.Provision(t.Context(), db, account); err != nil {
			t.Fatal(err)
		}
	}
	admin := accessLogin(t, hit, "m8-run-admin")
	area := accessLogin(t, hit, "m8-run-area", "331002")
	institution := accessLogin(t, hit, "m8-run-org")
	operator := accessLogin(t, hit, "m8-run-unit")
	path := "/api/v1/reports/" + report + "/ai-review/runs"
	hit(nil, "GET", path, nil, 401)
	hit(area, "GET", path+"/latest", nil, 204)
	for _, cookie := range []*http.Cookie{institution, operator} {
		hit(cookie, "GET", path, nil, 403)
		hit(cookie, "POST", path, map[string]any{}, 403)
	}
	hit(area, "GET", "/api/v1/reports/"+other+"/ai-review/runs", nil, 404)
	revision := func() int64 {
		var v int64
		if err := db.QueryRow(t.Context(), "SELECT material_revision FROM business_cases WHERE id=$1", report).Scan(&v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	input := func(key string) map[string]any {
		return map[string]any{"attachmentId": attachment, "expectedProfile": engine.Profile(), "expectedRevision": revision(), "pages": "1", "mode": "DETERMINISTIC", "idempotencyKey": key, "authorizeExternalProcessing": true}
	}
	decode := func(body []byte) aireview.Job {
		var j aireview.Job
		if err := json.Unmarshal(body, &j); err != nil || j.ID == "" {
			t.Fatalf("无效任务 %s %v", body, err)
		}
		return j
	}
	request := input("00000000-0000-0000-0000-000000000001")
	denied := input("00000000-0000-0000-0000-000000000002")
	denied["authorizeExternalProcessing"] = false
	hit(area, "POST", path, denied, 400)
	wrongProfile := input("00000000-0000-0000-0000-000000000011")
	wrongProfile["expectedProfile"] = "old-profile"
	hit(area, "POST", path, wrongProfile, 409)
	wrongRevision := input("00000000-0000-0000-0000-000000000012")
	wrongRevision["expectedRevision"] = int64(-1)
	hit(area, "POST", path, wrongRevision, 409)
	wrongSource := input("00000000-0000-0000-0000-000000000013")
	wrongSource["attachmentId"] = "00000000-0000-0000-0000-000000000099"
	hit(area, "POST", path, wrongSource, 404)
	wrongParent := input("00000000-0000-0000-0000-000000000014")
	wrongParent["parentRunId"] = "00000000-0000-0000-0000-000000000098"
	hit(area, "POST", path, wrongParent, 409)

	var actorID string
	if err = db.QueryRow(t.Context(), "SELECT id::text FROM access_accounts WHERE username='m8-run-area'").Scan(&actorID); err != nil {
		t.Fatal(err)
	}
	actorContext, err := access.New(db).ReviewTaskContext(t.Context(), actorID)
	if err != nil {
		t.Fatal(err)
	}
	type outcome struct {
		job aireview.Job
		err error
	}
	outcomes := make(chan outcome, 2)
	gate := make(chan struct{})
	for range 2 {
		go func() {
			<-gate
			j, e := jobs.Start(actorContext, report, aireview.StartInput{AttachmentID: attachment, ExpectedProfile: engine.Profile(), ExpectedRevision: request["expectedRevision"].(int64), Pages: "1", Mode: "DETERMINISTIC", IdempotencyKey: request["idempotencyKey"].(string), Authorized: true})
			outcomes <- outcome{j, e}
		}()
	}
	close(gate)
	first, secondStart := <-outcomes, <-outcomes
	if first.err != nil || secondStart.err != nil || first.job.ID != secondStart.job.ID {
		t.Fatalf("并发幂等失败 %v %v %s %s", first.err, secondStart.err, first.job.ID, secondStart.job.ID)
	}
	job := first.job
	same := decode(hit(area, "POST", path, request, 202).Body.Bytes())
	if same.ID != job.ID {
		t.Fatal("幂等请求创建重复任务")
	}
	changed := input("00000000-0000-0000-0000-000000000001")
	changed["pages"] = "1-2"
	hit(area, "POST", path, changed, 409)
	hit(area, "POST", path, input("00000000-0000-0000-0000-000000000003"), 409)
	ctx, stop := context.WithCancel(t.Context())
	stopped := make(chan struct{})
	go func() { defer close(stopped); jobs.Run(ctx) }()
	t.Cleanup(func() { stop(); <-stopped })
	wait := func(id, want string) aireview.Job {
		t.Helper()
		deadline := time.Now().Add(10 * time.Second)
		for time.Now().Before(deadline) {
			j := decode(hit(admin, "GET", path+"/"+id, nil, 200).Body.Bytes())
			if j.Status == want {
				return j
			}
			if j.Status == "FAILED" && want != "FAILED" {
				t.Fatalf("任务失败 %s", j.FailureCode)
			}
			time.Sleep(15 * time.Millisecond)
		}
		t.Fatalf("未到达 %s", want)
		return aireview.Job{}
	}
	waitForCalls := func(want int64) {
		t.Helper()
		deadline := time.Now().Add(10 * time.Second)
		for engine.calls.Load() < want && time.Now().Before(deadline) {
			time.Sleep(15 * time.Millisecond)
		}
		if got := engine.calls.Load(); got != want {
			t.Fatalf("执行器调用次数 = %d，期望 %d", got, want)
		}
	}
	wait(job.ID, "COMPLETED_WITH_GAPS")
	decisionPath := path + "/" + job.ID + "/decisions"
	pass := map[string]string{"item_id": "finding:f-1", "decision": "DISMISSED"}
	hit(institution, "POST", decisionPath, pass, 403)
	hit(area, "POST", decisionPath, pass, 200)
	if view := hit(admin, "GET", path+"/latest", nil, 200).Body.String(); !strings.Contains(view, `"human_decision":{"decision":"DISMISSED"`) {
		t.Fatal("辖区监管员的判定未在同一批次共享", view)
	}
	for _, target := range []string{path + "/latest", path + "/" + job.ID + "/page-view"} {
		view := hit(area, "GET", target, nil, 200).Body.String()
		if !strings.Contains(view, `"primary_page":1`) || !strings.Contains(view, "合成问题") ||
			!strings.Contains(view, job.ID) || !strings.Contains(view, digest) ||
			!strings.Contains(view, `"markdown_available":true`) ||
			strings.Contains(view, "仅合成接口测试") {
			t.Fatal("缺少同原件的页级结果", view)
		}
		var payload struct {
			Progress struct {
				Events []struct {
					Stage string
				}
				ObservedAt time.Time
			}
		}
		if err := json.Unmarshal([]byte(view), &payload); err != nil {
			t.Fatal(err)
		}
		seen := map[string]bool{}
		for _, event := range payload.Progress.Events {
			seen[event.Stage] = true
		}
		if payload.Progress.ObservedAt.IsZero() || !seen["PARSING"] || !seen["REVIEWING"] ||
			!seen["VALIDATING"] || !seen["COMPLETED_WITH_GAPS"] {
			t.Fatal("页级结果缺少真实阶段进度", payload.Progress)
		}
	}
	markdownPath := path + "/" + job.ID + "/markdown"
	download := hit(area, "GET", markdownPath, nil, 200)
	if download.Header().Get("Content-Type") != "text/markdown; charset=utf-8" ||
		!strings.Contains(download.Body.String(), "合成问题") ||
		!strings.Contains(download.Body.String(), "第 1 页原文** 合成原文") ||
		strings.Contains(download.Body.String(), "仅合成接口测试") {
		t.Fatalf("下载缺少正式问题证据或含有内部限制：%s", download.Body.String())
	}
	hit(nil, "GET", markdownPath, nil, 401)
	hit(institution, "GET", markdownPath, nil, 403)
	hit(area, "GET", "/api/v1/reports/"+other+"/ai-review/runs/"+job.ID+"/markdown", nil, 404)
	stages := hit(area, "GET", path+"/"+job.ID+"/events", nil, 200).Body.String()
	if !strings.Contains(stages, "COMPLETED_WITH_GAPS") || !strings.Contains(stages, "VALIDATING") {
		t.Fatal("缺少持久化终态事件", stages)
	}
	result := hit(area, "GET", path+"/"+job.ID+"/result", nil, 200).Body.String()
	if !strings.Contains(result, "SYNTHETIC") || strings.Contains(result, "original.pdf") {
		t.Fatal("结果身份或路径投影异常")
	}
	finding := hit(area, "GET", path+"/"+job.ID+"/findings?priority=P1", nil, 200).Body.String()
	if !strings.Contains(finding, "合成问题") {
		t.Fatal(finding)
	}
	hit(area, "GET", path+"/"+job.ID+"/findings?result=FINDING", nil, 400)
	hit(area, "GET", path+"/"+job.ID+"/checks?result=FINDING", nil, 200)
	hit(area, "GET", path+"/"+job.ID+"/gaps", nil, 200)
	hit(area, "GET", path+"/"+job.ID+"/evidence/missing", nil, 404)
	evidence := hit(area, "GET", path+"/"+job.ID+"/evidence/source%2F1", nil, 200).Body.String()
	if !strings.Contains(evidence, "#page=1") || !strings.Contains(evidence, "合成原文") {
		t.Fatal(evidence)
	}
	originalPath := path + "/" + job.ID + "/original"
	original := hit(area, "GET", originalPath, nil, 200).Body.Bytes()
	if string(original) != string(pdf) {
		t.Fatal("原件不是被冻结的原始字节")
	}
	head := hit(area, "HEAD", originalPath, nil, 200)
	if head.Header().Get("X-Report-SHA256") != digest || head.Body.Len() != 0 {
		t.Fatal("冻结原件 HEAD 未返回准确的摘要")
	}
	segment := httptest.NewRequest("GET", "http://127.0.0.1:18549"+originalPath, nil)
	segment.AddCookie(area)
	segment.Header.Set("Range", "bytes=0-31")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, segment)
	if response.Code != 206 || response.Header().Get("X-Report-SHA256") != digest ||
		response.Header().Get("Content-Range") != fmt.Sprintf("bytes 0-31/%d", len(pdf)) ||
		response.Body.String() != string(pdf[:32]) {
		t.Fatalf("冻结原件分片缺少绑定摘要或与原件字节不符，状态码 %d", response.Code)
	}
	hit(nil, "HEAD", originalPath, nil, 401)
	hit(area, "HEAD", "/api/v1/reports/"+other+"/ai-review/runs/"+job.ID+"/original", nil, 404)
	hit(area, "GET", "/api/v1/reports/"+other+"/ai-review/runs/"+job.ID+"/result", nil, 404)
	if _, err = db.Exec(t.Context(), "UPDATE business_cases SET material_revision=material_revision+1 WHERE id=$1", report); err != nil {
		t.Fatal(err)
	}
	if j := decode(hit(area, "GET", path+"/"+job.ID, nil, 200).Body.Bytes()); !j.Stale {
		t.Fatal("材料更新未标记旧结果")
	}
	hit(area, "GET", path+"/"+job.ID+"/original", nil, 200)
	engine.hold.Store(true)
	whole := input("00000000-0000-0000-0000-000000000004")
	whole["pages"] = "all"
	second := decode(hit(area, "POST", path, whole, 202).Body.Bytes())
	if second.Pages == "all" || !strings.HasPrefix(second.Pages, "1") {
		t.Fatal("未将整份报告冻结为实际物理页范围", second.Pages)
	}
	wait(second.ID, "PARSING")
	waitForCalls(2)
	list := hit(area, "GET", path, nil, 200).Body.String()
	if !strings.Contains(list, second.ID) || strings.Contains(list, job.ID) {
		t.Fatal("任务列表应只返回当前批次", list)
	}
	latest := hit(area, "GET", path+"/latest", nil, 200).Body.String()
	if !strings.Contains(latest, second.ID) || !strings.Contains(latest, `"status":"PARSING"`) ||
		strings.Contains(latest, "合成问题") || strings.Contains(latest, `"markdown_available"`) {
		t.Fatal("当前批次执行期间应显示进度", latest)
	}
	hit(area, "GET", path+"/"+job.ID+"/page-view", nil, 404)
	hit(area, "GET", markdownPath, nil, 404)
	hit(area, "GET", path+"/"+second.ID+"/markdown", nil, 409)
	var archiveRetained bool
	if err := db.QueryRow(t.Context(), `SELECT result->'findings' @> '[{"finding_id":"f-1"}]'
		AND result->'checks' @> '[{"instance_id":"i-1"}]' FROM report_ai_review_runs WHERE id=$1`,
		job.ID).Scan(&archiveRetained); err != nil || !archiveRetained {
		t.Fatalf("历史批次仍须保留原始问题和台账：%v %v", archiveRetained, err)
	}
	hit(area, "POST", path+"/"+second.ID+"/cancel", map[string]any{}, 200)
	wait(second.ID, "CANCELLED")
	hit(area, "GET", path+"/"+second.ID+"/result", nil, 409)
	engine.hold.Store(false)
	engine.bad.Store(true)
	bad := decode(hit(area, "POST", path, input("00000000-0000-0000-0000-000000000005"), 202).Body.Bytes())
	j := wait(bad.ID, "FAILED")
	if j.FailureCode != "RESULT_IDENTITY_INVALID" {
		t.Fatal("坏结果未按身份错误拒收")
	}
	latest = hit(area, "GET", path+"/latest", nil, 200).Body.String()
	if !strings.Contains(latest, bad.ID) || !strings.Contains(latest, `"status":"FAILED"`) ||
		strings.Contains(latest, "合成问题") {
		t.Fatal("当前批次失败后应显示该批次状态", latest)
	}
	hit(area, "GET", path+"/"+bad.ID+"/findings", nil, 409)
	engine.bad.Store(false)
	engine.hold.Store(true)
	revoked := decode(hit(area, "POST", path, input("00000000-0000-0000-0000-000000000007"), 202).Body.Bytes())
	wait(revoked.ID, "PARSING")
	waitForCalls(4)
	if _, err = db.Exec(t.Context(), "UPDATE access_accounts SET area_code='331003' WHERE username='m8-run-area'"); err != nil {
		t.Fatal(err)
	}
	if j := wait(revoked.ID, "FAILED"); j.FailureCode != "AUTHORIZATION_REVOKED" {
		t.Fatalf("执行中撤销辖区未停止 %s", j.FailureCode)
	}
	hit(area, "GET", path+"/"+job.ID+"/result", nil, 404)
	if _, err = db.Exec(t.Context(), "UPDATE access_accounts SET area_code='331002' WHERE username='m8-run-area'"); err != nil {
		t.Fatal(err)
	}
	interrupted := decode(hit(area, "POST", path, input("00000000-0000-0000-0000-000000000006"), 202).Body.Bytes())
	wait(interrupted.ID, "PARSING")
	waitForCalls(5)
	stop()
	<-stopped
	// cleanup 中的重复接收已关闭通道是安全的；中断不能自动重放。
	wait(interrupted.ID, "INTERRUPTED")
	// 失去 worker 的过期租约只能记中断，不能重放原任务。
	if _, err = db.Exec(t.Context(), "UPDATE report_ai_review_runs SET status='PARSING',lease_until=now()-interval '1 second' WHERE id=$1", interrupted.ID); err != nil {
		t.Fatal(err)
	}
	recovery, recoveryStop := context.WithCancel(t.Context())
	recovered := make(chan struct{})
	go func() { defer close(recovered); jobs.Run(recovery) }()
	wait(interrupted.ID, "INTERRUPTED")
	recoveryStop()
	<-recovered
	var n int
	if err = db.QueryRow(t.Context(), "SELECT count(*) FROM report_ai_review_runs WHERE report_id=$1", report).Scan(&n); err != nil || n != 5 {
		t.Fatalf("历史任务丢失 %d %v", n, err)
	}

	queued := decode(hit(area, "POST", path, input("00000000-0000-0000-0000-000000000009"), 202).Body.Bytes())
	hit(admin, "POST", path+"/"+queued.ID+"/cancel", map[string]any{}, 200)
	wait(queued.ID, "CANCELLED")
	if events := hit(area, "GET", path+"/"+queued.ID+"/events", nil, 200).Body.String(); !strings.Contains(events, "CANCELLED") {
		t.Fatal("排队取消缺少事件")
	}
	engine.hold.Store(false)
	modeWorker, stopModeWorker := context.WithCancel(t.Context())
	modeWorkerDone := make(chan struct{})
	go func() { defer close(modeWorkerDone); jobs.Run(modeWorker) }()
	t.Cleanup(func() { stopModeWorker(); <-modeWorkerDone })
	for index, mode := range []string{"SEMANTIC", "AI"} {
		next := input(fmt.Sprintf("00000000-0000-0000-0000-0000000000%02d", 10+index))
		next["mode"] = mode
		selected := decode(hit(area, "POST", path, next, 202).Body.Bytes())
		if selected.Mode != mode || wait(selected.ID, "COMPLETED_WITH_GAPS").Mode != mode {
			t.Fatalf("审核模式未保留 %s", mode)
		}
	}
	engine.finishHold.Store(true)
	expired := decode(hit(area, "POST", path, input("00000000-0000-0000-0000-000000000012"), 202).Body.Bytes())
	wait(expired.ID, "VALIDATING")
	if _, err = db.Exec(t.Context(), "UPDATE report_ai_review_runs SET lease_until=now()-interval '1 second' WHERE id=$1", expired.ID); err != nil {
		t.Fatal(err)
	}
	engine.finishHold.Store(false)
	wait(expired.ID, "INTERRUPTED")
	hit(area, "GET", path+"/"+expired.ID+"/result", nil, 409)
	stopModeWorker()
	<-modeWorkerDone
	// 正式模型封锁字段是跨任务停用依据；这里只注入明确的合成回执。
	if _, err = db.Exec(t.Context(), `UPDATE report_ai_review_runs SET result=jsonb_set(result,'{model_requests}','[{"profile_blocked":true}]') WHERE id=$1`, job.ID); err != nil {
		t.Fatal(err)
	}
	blocked := input("00000000-0000-0000-0000-000000000008")
	blocked["mode"] = "AI"
	hit(area, "POST", path, blocked, 503)
	blocked["mode"] = "SEMANTIC"
	hit(area, "POST", path, blocked, 503)
	caps := hit(area, "GET", "/api/v1/ai-review/capabilities", nil, 200).Body.String()
	if strings.Contains(caps, `"AI"`) || strings.Contains(caps, `"SEMANTIC"`) {
		t.Fatal("已封锁配置仍开放模型审核", caps)
	}
	if _, err = db.Exec(t.Context(), "UPDATE access_accounts SET enabled=false WHERE username='m8-run-area'"); err != nil {
		t.Fatal(err)
	}
	hit(area, "GET", path+"/"+job.ID+"/evidence/source%2F1", nil, 401)
	if engine.calls.Load() != 8 {
		t.Fatalf("执行次数异常 %d", engine.calls.Load())
	}
}
