package cases

import (
	"net/http/httptest"
	"net/url"
	"testing"
)

// TestRegulatorReportImportMatchesActiveFilings 验证批量精确匹配有效备案及同名冲突。
// 参数 t 为隔离 PostgreSQL 与实际路由的测试上下文。
// 返回值 无。
func TestRegulatorReportImportMatchesActiveFilings(t *testing.T) {
	service, handler := fixtureService(t)
	one := approvedFiling(t, handler, "BA-REGULATOR-IMPORT")
	pending := createFiling(t, handler, "BA-REGULATOR-PENDING")
	cancelled := approvedFiling(t, handler, "BA-REGULATOR-CANCELLED")
	duplicate := approvedFiling(t, handler, "BA-REGULATOR-CONFLICT-1")
	other := approvedFiling(t, handler, "BA-REGULATOR-CONFLICT-2")
	if _, err := service.db.Exec(t.Context(), `UPDATE business_cases SET system_name=CASE id
		WHEN $1 THEN '未通过系统' WHEN $2 THEN '已注销系统' ELSE '同名系统' END,
		cancelled_at=CASE WHEN id=$2 THEN now() END WHERE id IN ($1,$2,$3,$4)`,
		pending.ID, cancelled.ID, duplicate.ID, other.ID); err != nil {
		t.Fatal(err)
	}
	response := requestJSON(handler, "POST", reportsURL+"/import-matches", map[string]any{"fileNames": []string{
		"测试单位+监管系统.pdf", "测试单位+监管.pdf", "测试单位+未通过系统.pdf",
		"测试单位+已注销系统.pdf", "测试单位+同名系统.docx", "测试单位＋监管系统.pdf", "测试单位+监管系统.pdf",
	}})
	page := readResponse[struct {
		Items []struct{ State, FilingID, FilingNumber string }
	}](t, response, 200)
	want := []string{"matched", "unmatched", "unmatched", "unmatched", "ambiguous", "invalid_name", "matched"}
	if len(page.Items) != len(want) {
		t.Fatalf("匹配结果数量不符：%+v", page.Items)
	}
	for i, state := range want {
		got := page.Items[i]
		if got.State != state || ((state == "matched") != (got.FilingID == one.ID)) {
			t.Fatalf("第 %d 项匹配结果不符：%+v", i+1, got)
		}
	}
}

// TestRegulatorReportImportRechecksAndSavesDraft 验证写入前复核、原件草稿及补齐登记信息后送审。
// 参数 t 为隔离 PostgreSQL 与实际路由的测试上下文。
// 返回值 无。
func TestRegulatorReportImportRechecksAndSavesDraft(t *testing.T) {
	service, handler := fixtureService(t)
	filing := approvedFiling(t, handler, "BA-REGULATOR-DIRECT")
	reportDirectoryFixture(t, service)
	if _, err := service.db.Exec(t.Context(), `UPDATE directory_parties SET valid_until='2020-01-01'
		WHERE kind='institution' AND scope_name='测评中心'`); err != nil {
		t.Fatal(err)
	}
	const name = "测试单位+监管系统.pdf"
	const requestID = "00000000-0000-4000-8000-000000009507"
	path := reportsURL + "/import-drafts"
	request := func() *httptest.ResponseRecorder {
		return reportImportRequestWithField(t, handler, path, requestID, "filingId", filing.ID, name)
	}
	if _, err := service.db.Exec(t.Context(), "UPDATE business_cases SET system_name='已改名系统' WHERE id=$1", filing.ID); err != nil {
		t.Fatal(err)
	}
	assertError(t, request(), 409, "report_filing_changed")
	if _, err := service.db.Exec(t.Context(), "UPDATE business_cases SET system_name='监管系统' WHERE id=$1", filing.ID); err != nil {
		t.Fatal(err)
	}
	created := readResponse[mutation](t, request(), 201)
	replay := readResponse[mutation](t, request(), 201)
	if created != replay || created.Status != draft {
		t.Fatalf("草稿或幂等重试不符：%+v / %+v", created, replay)
	}
	resource := reportsURL + "/" + created.ID
	detail := readResponse[recordDetail](t, requestJSON(handler, "GET", resource, nil), 200)
	if detail.FilingID != filing.ID || detail.ImplementationID != nil ||
		!detail.FilingAssociationLocked || detail.Number != "" || detail.Risk != "" {
		t.Fatalf("报告关联或待登记字段不符：%+v", detail)
	}
	send := func(version int64) *httptest.ResponseRecorder {
		return requestJSON(handler, "POST", resource+"/submit", map[string]any{"expectedVersion": version})
	}
	assertError(t, send(created.Version), 400, "report_import_metadata_required")
	other := approvedFiling(t, handler, "BA-REGULATOR-OTHER")
	fields := map[string]any{"expectedVersion": created.Version, "filingId": other.ID,
		"number": "REG-IMPORT-1", "risk": "medium", "assessmentOrg": "导入机构测试"}
	assertError(t, requestJSON(handler, "PATCH", resource, fields), 409, "report_import_filing_locked")
	fields["filingId"] = filing.ID
	updated := readResponse[mutation](t, requestJSON(handler, "PATCH", resource, fields), 200)
	var system, organization string
	if err := service.db.QueryRow(t.Context(), `SELECT system_name,organization_name FROM business_cases
		WHERE id=$1`, created.ID).Scan(&system, &organization); err != nil || system != "监管系统" || organization != "测试单位" {
		t.Fatalf("报告编辑后未保留匹配时的名称：%q / %q，%v", system, organization, err)
	}
	orgResource := "/api/v1/institution/reports/" + created.ID + "?institution=" + url.QueryEscape("导入机构测试")
	orgDetail := readResponse[institutionReport](t, requestJSON(handler, "GET", orgResource, nil), 200)
	if !orgDetail.FilingAssociationLocked || orgDetail.FilingID != filing.ID {
		t.Fatalf("机构详情未保留备案关联：%+v", orgDetail)
	}
	if _, err := service.db.Exec(t.Context(), "UPDATE business_cases SET cancelled_at=now() WHERE id=$1", filing.ID); err != nil {
		t.Fatal(err)
	}
	assertError(t, send(updated.Version), 409, "filing_inactive")
	if _, err := service.db.Exec(t.Context(), "UPDATE business_cases SET cancelled_at=NULL WHERE id=$1", filing.ID); err != nil {
		t.Fatal(err)
	}
	submitted := readResponse[mutation](t, send(updated.Version), 200)
	assertImportedReportReview(t, handler, submitted)
}
