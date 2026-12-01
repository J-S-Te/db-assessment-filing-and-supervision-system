package cases

import (
	"net/http"
	"net/url"
	"slices"
	"testing"

	"grade-business/internal/filingpolicy"
	"grade-business/migrations"
)

// TestInstitutionFilingUploadReplacesSameCategory 用途为验证每个机构备案材料类别只使用最新上传。
// 参数 t 为隔离 PostgreSQL 和附件目录的测试上下文。
// 返回值 无。
func TestInstitutionFilingUploadReplacesSameCategory(t *testing.T) {
	service, handler := fixtureService(t)
	item := createFiling(t, handler, "QA-机构材料替换")
	admin := filingsURL + "/" + item.ID + "/attachments"
	institution := institutionBase + "/filings/" + item.ID + "/attachments"
	scope := firstSubmissionScope(sampleFiling(item.ID).AssessmentOrg)
	zip := string(buildFilingPackage(t,
		filingPackageFixtureMember{"备案表.pdf", filingPackagePDF},
		filingPackageFixtureMember{"定级报告.pdf", filingPackagePDF},
	))
	first := map[string]Attachment{}
	latest := map[string]Attachment{}
	for _, category := range []string{"filing_form", "classification_report", "supporting", "filing_package"} {
		extension, content := ".pdf", testPDF
		invalidCode := "attachment_type"
		if category == "filing_package" {
			extension, content = ".zip", zip
			invalidCode = "filing_package"
		}
		first[category] = readResponse[Attachment](t, materialRecoveryUpload(
			handler, institution+scope, category, "原件"+extension, content, ""), 201)
		assertError(t, materialRecoveryUpload(handler, institution+scope, category, "无效"+extension, "无效", ""),
			400, invalidCode)
		old := requestJSON(handler, http.MethodGet, institution+"/"+first[category].ID+scope, nil)
		if old.Code != http.StatusOK || old.Body.String() != content {
			t.Fatalf("%s 上传失败后原件不可用：%d", category, old.Code)
		}
		latest[category] = readResponse[Attachment](t, materialRecoveryUpload(
			handler, institution+scope, category, "更新"+extension, content, ""), 201)
		retry := readResponse[Attachment](t, materialRecoveryUpload(
			handler, institution+scope, category, "更新"+extension, content, ""), 201)
		if retry.ID != latest[category].ID || retry.ID == first[category].ID {
			t.Fatalf("%s 替换或重试使用了错误的附件：%+v", category, retry)
		}
	}
	assertActiveFilingMaterials(t, handler, institution+scope, latest)
	assertActiveFilingMaterials(t, handler, admin, latest)
	for _, previous := range first {
		assertError(t, requestJSON(handler, http.MethodGet, institution+"/"+previous.ID+scope, nil), 404, "not_found")
	}
	snapshot, err := service.FilingMaterials(t.Context(), item.ID)
	if err != nil || len(snapshot.Attachments) != len(latest) || snapshot.Revision != 8 {
		t.Fatalf("预审材料快照未同步或重试错误推进版本：%+v %v", snapshot, err)
	}
	assertSupersededFilingMaterialCannotSatisfyPolicy(t, handler, institutionBase+"/filings/"+item.ID, scope)
}

// TestFilingMaterialReplacementMigration 用途为核对机构存量草稿的同类替换和已送审文件的保留。
// 参数 t 为隔离 PostgreSQL 的测试上下文。
// 返回值 无。
func TestFilingMaterialReplacementMigration(t *testing.T) {
	service, handler := fixtureService(t)
	edit := createFiling(t, handler, "QA-存量机构草稿")
	review := createFiling(t, handler, "QA-存量已送审")
	// 此专用模式中模拟尚未安装替换字段的存量数据。
	_, err := service.db.Exec(t.Context(), `
		ALTER TABLE case_attachments DROP COLUMN superseded_at;
		DELETE FROM schema_migrations WHERE name='096_filing_material_replacement.sql';
		UPDATE business_cases SET status='pending_initial' WHERE number='QA-存量已送审';
		INSERT INTO case_attachments(case_id,kind,file_name,file_key,size_bytes,upload_digest,uploaded_at)
		SELECT c.id,'filing_form',name,gen_random_uuid()::text,1,repeat('a',64),at
		FROM business_cases c CROSS JOIN (VALUES
			('旧备案表.pdf', TIMESTAMPTZ '2026-01-01 00:00:00+08'),
			('新备案表.pdf', TIMESTAMPTZ '2026-01-02 00:00:00+08')
		) AS fixture(name,at)`)
	if err != nil {
		t.Fatal(err)
	}
	if err := migrations.Apply(t.Context(), service.db); err != nil {
		t.Fatal(err)
	}
	updated, err := service.FilingMaterials(t.Context(), edit.ID)
	if err != nil || updated.Revision != 1 || len(updated.Attachments) != 1 ||
		updated.Attachments[0].FileName != "新备案表.pdf" {
		t.Fatalf("存量草稿的当前材料未迁移：%+v %v", updated, err)
	}
	preserved, err := service.FilingMaterials(t.Context(), review.ID)
	if err != nil || preserved.Revision != 0 || len(preserved.Attachments) != 2 {
		t.Fatalf("已送审材料被迁移改动：%+v %v", preserved, err)
	}
}

// assertSupersededFilingMaterialCannotSatisfyPolicy 用途为验证必传规则只匹配当前有效文件。
// 参数 t、handler 为测试上下文及真实路由，path、scope 为机构办理地址及范围。
// 返回值 无。
func assertSupersededFilingMaterialCannotSatisfyPolicy(t *testing.T, handler http.Handler, path, scope string) {
	t.Helper()
	const policyPath = "/api/v1/filing-material-policy"
	policy := readResponse[filingpolicy.Policy](t, requestJSON(handler, "GET", policyPath, nil), 200)
	readResponse[filingpolicy.Policy](t, requestJSON(handler, "PUT", policyPath, map[string]any{
		"expectedVersion": policy.Version,
		"rules": []filingpolicy.Rule{{
			Stage: filingpolicy.Initial, Kind: "supporting", Label: "需要旧文件名", FilenameContains: "原件",
		}},
	}), 200)
	current := readResponse[recordDetail](t, requestJSON(handler, "GET", path+scope, nil), 200)
	assertError(t, requestJSON(handler, "POST", path+"/submit"+scope, versionInput{current.Version}),
		400, "configured_material_required")
}

// assertActiveFilingMaterials 用途为核对材料列表的类别数及每类有效文件。
// 参数 t、handler 为测试上下文及真实路由，path 为列表地址，latest 为应显示的附件。
// 返回值 无。
func assertActiveFilingMaterials(t *testing.T, handler http.Handler, path string, latest map[string]Attachment) {
	t.Helper()
	result := readResponse[MaterialSnapshot](t, requestJSON(handler, http.MethodGet, path, nil), 200)
	required := []string{"filing_form", "classification_report"}
	if !slices.Equal(result.RequiredMaterials, required) {
		t.Fatalf("备案列表未返回基础必传类别：%v", result.RequiredMaterials)
	}
	if len(result.Attachments) != len(latest) {
		t.Fatalf("有效材料数量为 %d，期望 %d：%+v", len(result.Attachments), len(latest), result.Attachments)
	}
	for _, file := range result.Attachments {
		if file.ID != latest[file.Kind].ID {
			t.Fatalf("列表仍显示非当前材料：%+v", file)
		}
		if file.Kind == "filing_package" && (!slices.Equal(file.CoversKinds, required) ||
			!slices.Equal(latest[file.Kind].CoversKinds, required)) {
			t.Fatalf("上传响应或列表未返回备案包覆盖类别：%+v", file)
		}
	}
}

// TestInstitutionFilingCorrection 验证机构接续退回备案并在重提时真实推进状态。
// 参数 t 为隔离 PostgreSQL 测试上下文。
// 返回值 无。
func TestInstitutionFilingCorrection(t *testing.T) {
	service, handler := fixtureService(t)
	filing := createFiling(t, handler, "QA-机构备案")
	path := filingsURL + "/" + filing.ID
	postMaterial(t, handler, path, "filing_form")
	postMaterial(t, handler, path, "classification_report")
	started := readResponse[mutation](t, requestJSON(handler, "POST", path+"/submit", versionInput{3}), 200)
	readResponse[mutation](t, reviewRequest(handler, path, returnForFix, "机构需补传文件", started.Version), 200)
	source := sampleFiling("QA-机构备案")
	scope := "?institution=" + url.QueryEscape(source.AssessmentOrg)
	other := "?institution=" + url.QueryEscape("其他测试机构")
	base := "/api/v1/institution/filings/" + filing.ID
	assertError(t, requestJSON(handler, "GET", base+other, nil), 404, "not_found")
	current := readResponse[recordDetail](t, requestJSON(handler, "GET", base+scope, nil), 200)
	if current.Status != returned || len(current.AllowedActions) != 2 {
		t.Fatalf("机构未取得补正办理动作: %+v", current)
	}
	postMaterialAt(t, handler, base+"/attachments"+scope, "supporting")
	current = readResponse[recordDetail](t, requestJSON(handler, "GET", base+scope, nil), 200)
	assertError(t, requestJSON(handler, "POST", base+"/submit"+other, versionInput{current.Version}), 404, "not_found")
	readResponse[mutation](t, requestJSON(handler, "POST", base+"/submit"+scope, versionInput{current.Version}), 200)
	updated := readResponse[recordDetail](t, requestJSON(handler, "GET", path, nil), 200)
	if updated.Status != pendingInitial {
		t.Fatalf("机构重提后状态不正确: %+v", updated)
	}
	checkFilingNotice(t, service, filing.ID, "filings", source.AssessmentOrg)
}

// checkFilingNotice 核对实际送达记录属于该业务的登记机构。
// 参数 t 为测试上下文，s 为隔离业务服务，id、resource、recipient 为期望范围。
// 返回值 无。
func checkFilingNotice(t *testing.T, s *Service, id, resource, recipient string) {
	t.Helper()
	var sent int
	err := s.db.QueryRow(t.Context(), `SELECT count(*) FROM review_notices
		WHERE resource=$1 AND resource_id=$2 AND recipient=$3 AND state='returned'`, resource, id, recipient).Scan(&sent)
	if err != nil || sent != 1 {
		t.Fatalf("退回未正确投递: %d %v", sent, err)
	}
}
