package cases

import (
	"bytes"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
)

// TestInstitutionReportImportUsesLatestPlan 验证精确匹配、最新计划、草稿及幂等上传。
// 参数 t 为隔离 PostgreSQL 及临时材料目录的测试上下文。
// 返回值 无。
func TestInstitutionReportImportUsesLatestPlan(t *testing.T) {
	service, handler := fixtureService(t)
	filing := approvedFiling(t, handler, "BA-REPORT-IMPORT")
	old := seedReportImportPlan(t, service, filing.ID, "2026-11-26T09:00:00Z", approved)
	latest := seedReportImportPlan(t, service, filing.ID, "2026-11-28T09:00:00Z", pendingInitial)
	const name = "测试单位+监管系统.pdf"
	scope := firstSubmissionScope("测评中心")
	matches := institutionBase + "/reports/import-matches"
	query := map[string]any{"fileNames": []string{name, "测试单位+测试.pdf", "格式错误.pdf", name}}
	found := readResponse[struct {
		Items []struct{ State, ImplementationID string }
	}](t, requestJSON(handler, "POST", matches+scope, query), 200)
	if len(found.Items) != 4 || found.Items[0].ImplementationID != latest ||
		found.Items[0].State != "not_approved" || found.Items[1].State != "unmatched" ||
		found.Items[2].State != "invalid_name" || found.Items[3] != found.Items[0] {
		t.Fatalf("最新实施匹配结果不符：%+v", found)
	}
	create := institutionBase + "/reports/import-drafts" + scope
	const requestID = "00000000-0000-4000-8000-000000009505"
	assertError(t, importReportRequest(t, handler, create, requestID, old, name), 409, "implementation_changed")
	if _, err := service.db.Exec(t.Context(), `UPDATE implementation_reports SET status='approved' WHERE id=$1`, latest); err != nil {
		t.Fatal(err)
	}
	created := readResponse[mutation](t, importReportRequest(t, handler, create, requestID, latest, name), 201)
	replayed := readResponse[mutation](t, importReportRequest(t, handler, create, requestID, latest, name), 201)
	if created != replayed || created.Status != draft {
		t.Fatalf("报告导入重试结果不符：%+v / %+v", created, replayed)
	}
	resource := institutionBase + "/reports/" + created.ID
	detail := readResponse[institutionReport](t, requestJSON(handler, "GET", resource+scope, nil), 200)
	if detail.FilingID != filing.ID || detail.ImplementationID == nil || *detail.ImplementationID != latest ||
		detail.ImplementationPlan == nil || detail.ImplementationPlan.FilingNumber != "BA-REPORT-IMPORT" ||
		detail.Number != "" || detail.Risk != "" ||
		len(detail.Attachments) != 1 || detail.Attachments[0].FileName != name {
		t.Fatalf("报告草稿回读不符：%+v", detail)
	}
	sent := readResponse[mutation](t, requestJSON(handler, "POST", resource+"/submit"+scope, versionInput{created.Version}), 200)
	if sent.Status != pendingInitial {
		t.Fatalf("此前已匹配的草稿未进入初审：%+v", sent)
	}
}

// TestInstitutionReportImportPreservesSelectedPerson 验证单份导入保留机构选择的测评人员。
// 参数 t 为隔离 PostgreSQL 及临时材料目录的测试上下文。
// 返回值 无。
func TestInstitutionReportImportPreservesSelectedPerson(t *testing.T) {
	service, handler := fixtureService(t)
	person, replacement := reportDirectoryFixture(t, service)
	filing := approvedFiling(t, handler, "BA-REPORT-SINGLE")
	plan := seedReportImportPlan(t, service, filing.ID, "2026-11-28T09:00:00Z", approved)
	scope := firstSubmissionScope("测评中心")
	create := institutionBase + "/reports/import-drafts" + scope
	const requestID = "00000000-0000-4000-8000-000000009506"
	const name = "测试单位+监管系统.pdf"
	const unknown = "00000000-0000-4000-8000-000000009507"
	assertError(t, importReportRequest(t, handler, create, requestID, plan, name, unknown), 400, "directory_person_invalid")

	created := readResponse[mutation](t, importReportRequest(t, handler, create, requestID, plan, name, person), 201)
	replayed := readResponse[mutation](t, importReportRequest(t, handler, create, requestID, plan, name, person), 201)
	if created != replayed {
		t.Fatalf("单份报告重试产生不同回执：%+v / %+v", created, replayed)
	}
	assertError(t, importReportRequest(t, handler, create, requestID, plan, name, replacement), 409, "conflict")
	resource := institutionBase + "/reports/" + created.ID
	detail := readResponse[institutionReport](t, requestJSON(handler, "GET", resource+scope, nil), 200)
	if detail.AssessmentPersonID == nil || *detail.AssessmentPersonID != person || detail.DirectorySnapshot == nil ||
		detail.DirectorySnapshot.Person == nil || detail.DirectorySnapshot.Person.ID != person ||
		detail.Number != "" || detail.Risk != "" {
		t.Fatalf("单份报告草稿名录或补录字段不符：%+v", detail)
	}
	for _, material := range institutionReportMaterials[1:] {
		postMaterialAt(t, handler, resource+"/attachments"+scope, material)
	}
	detail = readResponse[institutionReport](t, requestJSON(handler, "GET", resource+scope, nil), 200)
	submitted := readResponse[mutation](t, requestJSON(handler, "POST", resource+"/submit"+scope,
		versionInput{detail.Version}), 200)
	if submitted.Status != pendingInitial {
		t.Fatalf("无编号及结论的报告应进入待初审：%+v", submitted)
	}
	admin := reportsURL + "/" + created.ID
	returned := readResponse[mutation](t, reviewRequest(handler, admin,
		returnForFix, "更新测评人员", submitted.Version), 200)
	edited := readResponse[mutation](t, requestJSON(handler, "PATCH", resource+scope, map[string]any{
		"expectedVersion": returned.Version, "filingId": filing.ID, "assessmentPersonId": replacement,
	}), 200)
	resubmitted := readResponse[mutation](t, requestJSON(handler, "POST", resource+"/submit"+scope,
		versionInput{edited.Version}), 200)
	initial := readResponse[mutation](t, reviewRequest(handler, admin, approve, "", resubmitted.Version), 200)
	final := readResponse[mutation](t, reviewRequest(handler, admin, approve, "", initial.Version), 200)
	if initial.Status != pendingFinal || final.Status != approved {
		t.Fatalf("无编号及结论的报告应能通过初审和终审：%+v / %+v", initial, final)
	}
}

// TestInstitutionReportImportSubmitsOriginal 验证报告原件和初审留痕原子入库，重复上传保持同一回执。
// 参数 t 为隔离数据库及临时材料目录的测试上下文。
// 返回值 无。
func TestInstitutionReportImportSubmitsOriginal(t *testing.T) {
	service, handler := fixtureService(t)
	filing := approvedFiling(t, handler, "BA-REPORT-DIRECT")
	plan := seedReportImportPlan(t, service, filing.ID, "2026-11-28T09:00:00Z", approved)
	reportDirectoryFixture(t, service)
	const name = "测试单位+监管系统.pdf"
	const requestID = "00000000-0000-4000-8000-000000009508"
	scope := firstSubmissionScope("测评中心")
	path := institutionBase + "/reports/import-submissions"
	assertError(t, importReportRequest(t, handler, path+firstSubmissionScope("其他机构"), requestID, plan, name), 409, "implementation_changed")
	if _, err := service.db.Exec(t.Context(), `ALTER TABLE case_review_events
		ADD CONSTRAINT qa_reject_import_submit CHECK (action <> 'submit') NOT VALID`); err != nil {
		t.Fatal(err)
	}
	assertError(t, importReportRequest(t, handler, path+scope, requestID, plan, name), 500, "internal_error")
	resource := institutionBase + "/reports/" + requestID
	assertError(t, requestJSON(handler, "GET", resource+scope, nil), 404, "not_found")
	if _, err := service.db.Exec(t.Context(), `ALTER TABLE case_review_events DROP CONSTRAINT qa_reject_import_submit`); err != nil {
		t.Fatal(err)
	}
	created := readResponse[mutation](t, importReportRequest(t, handler, path+scope, requestID, plan, name), 201)
	replay := readResponse[mutation](t, importReportRequest(t, handler, path+scope, requestID, plan, name), 201)
	if created != replay || created.Status != pendingInitial {
		t.Fatalf("直接送审及重试回执不符：%+v / %+v", created, replay)
	}
	detail := readResponse[institutionReport](t, requestJSON(handler, "GET", resource+scope, nil), 200)
	if detail.SubmittedAt == nil || detail.CanCorrect || detail.Number != "" || detail.Risk != "" ||
		detail.AssessmentPersonID != nil || !slices.Equal(detail.RequiredMaterials, []string{"report_file"}) ||
		len(detail.Attachments) != 1 || detail.Attachments[0].FileName != name {
		t.Fatalf("仅凭报告原件送审后的详情不符：%+v", detail)
	}
	assertImportedReportReview(t, handler, created)
}

// assertImportedReportReview 验证直传报告可以由监管端读取原件并正常流转。
// 参数 t 为测试上下文，handler 为实际路由，item 为机构上传回执。
// 返回值 无。
func assertImportedReportReview(t *testing.T, handler http.Handler, item mutation) {
	t.Helper()
	path := reportsURL + "/" + item.ID
	files := readResponse[itemResponse[Attachment]](t, requestJSON(handler, "GET", path+"/attachments", nil), 200)
	if len(files.Items) != 1 {
		t.Fatalf("监管端报告原件数量不符：%+v", files)
	}
	response := requestJSON(handler, "GET", path+"/attachments/"+files.Items[0].ID, nil)
	if response.Code != 200 || response.Body.String() != testPDF {
		t.Fatalf("监管端未能下载报告原件：%d", response.Code)
	}
	items := readResponse[itemResponse[reviewEvent]](t, requestJSON(handler, "GET", path+"/review-history", nil), 200)
	if len(items.Items) != 1 || items.Items[0].Action != submit || items.Items[0].ToStatus != pendingInitial {
		t.Fatalf("上传重试后送审留痕不符：%+v", items)
	}
	initial := readResponse[mutation](t, reviewRequest(handler, path, approve, "", item.Version), 200)
	final := readResponse[mutation](t, reviewRequest(handler, path, approve, "", initial.Version), 200)
	if final.Status != approved {
		t.Fatalf("报告未能完成监管审核：%+v", final)
	}
}

// seedReportImportPlan 创建符合实施状态约束的报备样例。
// 参数 t 和 service 为测试环境，filingID、createdAt、status 为实例属性。
// 返回值 实施报备标识。
func seedReportImportPlan(t *testing.T, service *Service, filingID, createdAt, status string) string {
	t.Helper()
	var id string
	err := service.db.QueryRow(t.Context(), `INSERT INTO implementation_reports
		(filing_id,filing_number,system_name,organization_name,assessment_org,report_type,reporter,
		 planned_start,planned_end,plan,created_by,status,created_at,submitted_at,accepted_at)
		SELECT id,number,system_name,organization_name,assessment_org,'routine','示例测评员',
		 '2026-12-01','2026-12-05','实施计划','机构',$3,$2::text::timestamptz,now(),now()
		FROM business_cases WHERE id=$1 RETURNING id::text`, filingID, createdAt, status).Scan(&id)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// importReportRequest 用真实由界面提交的格式发送一个导入项。
// 参数 t 为测试环境，handler、path 为路由，其余参数为导入字段和可选测评人员。
// 返回值 HTTP 回执。
func importReportRequest(t *testing.T, handler http.Handler, path, requestID, implementationID, name string,
	person ...string,
) *httptest.ResponseRecorder {
	t.Helper()
	return reportImportRequestWithField(t, handler, path, requestID, "implementationId", implementationID, name, person...)
}

// reportImportRequestWithField 用途为发送两个办理端共用格式的报告原件。
// 参数 t、handler 为测试环境，path、requestID、field、selected、name 为上传位置和关联，person 为可选测评人员。
// 返回值 HTTP 回执。
func reportImportRequestWithField(t *testing.T, handler http.Handler, path, requestID, field, selected, name string,
	person ...string,
) *httptest.ResponseRecorder {
	t.Helper()
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	if err := form.WriteField("requestId", requestID); err != nil {
		t.Fatal(err)
	}
	if err := form.WriteField(field, selected); err != nil {
		t.Fatal(err)
	}
	if len(person) > 0 {
		if err := form.WriteField("assessmentPersonId", person[0]); err != nil {
			t.Fatal(err)
		}
	}
	file, err := form.CreateFormFile("file", name)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = file.Write([]byte(testPDF)); err != nil {
		t.Fatal(err)
	}
	if err = form.Close(); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest("POST", path, &body)
	req.Header.Set("Content-Type", form.FormDataContentType())
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, req)
	return response
}
