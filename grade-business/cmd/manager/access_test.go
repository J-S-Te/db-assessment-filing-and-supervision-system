package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"grade-business/internal/access"
	"grade-business/internal/app"
	"grade-business/internal/cases"
	"grade-business/internal/precheck"
	"grade-business/migrations"
)

// testPassword 按字符类别拼装测试专用口令，源代码中不出现凭据形态的字面量。
// 参数 role 区分初始与更新口令，upper、digit 提供复杂度所需的大写和数字类别。
// 返回值 满足口令复杂度校验的测试口令。
func testPassword(role, upper, digit string) string {
	return "local-test-" + role + "-" + upper + digit
}

var (
	testInitialPassword = testPassword("initial", "PQ", "7")
	testUpdatedPassword = testPassword("updated", "JK", "4")
)

// TestRoleAccessOnIsolatedDB 验证实际路由、身份会话、归属和拒绝留痕。
// 参数 t 只在显式指定隔离数据库时建立测试账号与业务记录。
// 返回值 无。
func TestRoleAccessOnIsolatedDB(t *testing.T) {
	dsn := os.Getenv("GRADE_ACCESS_TEST_DSN")
	if dsn == "" {
		t.Skip("需要单独隔离的 GRADE_ACCESS_TEST_DSN")
	}
	db := accessTestSchema(t, dsn)
	if err := migrations.Apply(t.Context(), db); err != nil {
		t.Fatal(err)
	}
	unitID, otherUnit, orgID, otherOrg := accessSubjects(t, db)
	own := accessFiling(t, db, "Access-A", "权限单位甲", "权限机构甲", unitID, orgID)
	other := accessFiling(t, db, "Access-B", "权限单位乙", "权限机构乙", otherUnit, otherOrg)
	records, err := cases.New(db, t.TempDir(), "权限测试")
	if err != nil {
		t.Fatal(err)
	}
	cfg := settings{address: "127.0.0.1:18549", reviewWindows: app.ReviewWindows{FilingDays: 3, FilingFinalDays: 5}}
	handler := routes(cfg, db, records,
		precheck.New(db, materialSource(records)), http.NotFoundHandler())

	credential := func(username, name string, role access.Role) access.AccountInput {
		return access.AccountInput{Username: username, Name: name, Role: role, Password: testInitialPassword}
	}
	admin := credential("access-admin", "系统管理员", access.SystemAdmin)
	admin.PersonKey = "access-operator-1"
	regulator := credential("access-area", "椒江监管员", access.Regulator)
	regulator.PersonKey, regulator.AreaCode = "access-operator-2", "331002"
	institution := credential("access-org", "机构负责人", access.OrgAdmin)
	institution.SubjectID = orgID
	operator := credential("access-unit", "单位负责人", access.Operator)
	operator.SubjectID = unitID
	for _, account := range []access.AccountInput{admin, regulator, institution, operator} {
		if _, err := access.Provision(t.Context(), db, account); err != nil {
			t.Fatal(err)
		}
	}
	operator.Username = "access-unit-duplicate"
	if _, err := access.Provision(t.Context(), db, operator); err == nil {
		t.Fatal("同一单位绑定了第二个账号")
	}
	regulator.Username, regulator.PersonKey = "access-person-duplicate", admin.PersonKey
	if _, err := access.Provision(t.Context(), db, regulator); err == nil {
		t.Fatal("同一人员同时获得系统管理员和监管员账号")
	}

	hit := accessRequest(t, handler)
	hit(nil, "GET", "/api/v1/filings", nil, 401)
	sys := accessLogin(t, hit, admin.Username)
	area := accessLogin(t, hit, "access-area", regulator.AreaCode)
	org := accessLogin(t, hit, institution.Username)
	unit := accessLogin(t, hit, "access-unit")
	snapshot := hit(area, "GET", "/api/v1/filings", nil, 200).Body.String()
	if !strings.Contains(snapshot, own) || strings.Contains(snapshot, other) {
		t.Fatalf("辖区备案列表超出范围: %s", snapshot)
	}
	hit(area, "GET", "/api/v1/filings/"+own+"/review-history", nil, 200)
	hit(area, "GET", "/api/v1/filings/"+other, nil, 404)
	hit(area, "POST", "/api/v1/knowledge", map[string]string{}, 403)
	hit(area, "GET", "/api/v1/knowledge", nil, 200)
	hit(area, "GET", "/api/v1/archives/units", nil, 403)
	hit(sys, "GET", "/api/v1/filings/"+other, nil, 200)
	t.Run("结束本辖区预审", func(t *testing.T) {
		otherPath := "/api/v1/filings/" + other + "/prechecks"
		var unrelated, owned precheck.Job
		if err := json.NewDecoder(hit(sys, "POST", otherPath, nil, 202).Body).Decode(&unrelated); err != nil {
			t.Fatal(err)
		}
		hit(area, "POST", otherPath+"/"+unrelated.ID+"/cancel", nil, 404)
		ownPath := "/api/v1/filings/" + own + "/prechecks"
		if err := json.NewDecoder(hit(area, "POST", ownPath, nil, 202).Body).Decode(&owned); err != nil {
			t.Fatal(err)
		}
		endpoint := ownPath + "/" + owned.ID + "/cancel"
		hit(nil, "POST", endpoint, nil, 401)
		for _, actor := range []*http.Cookie{org, unit} {
			hit(actor, "POST", endpoint, nil, 403)
		}
		if err := json.NewDecoder(hit(area, "POST", endpoint, nil, 200).Body).Decode(&owned); err != nil {
			t.Fatal(err)
		}
		if owned.Status != "cancelled" {
			t.Fatalf("辖区预审未结束：%s", owned.Status)
		}
		if err := json.NewDecoder(hit(sys, "GET", otherPath+"/"+unrelated.ID, nil, 200).Body).Decode(&unrelated); err != nil {
			t.Fatal(err)
		}
		if unrelated.Status != "queued" {
			t.Fatalf("另一辖区的预审状态发生变化：%s", unrelated.Status)
		}
	})
	for _, path := range []string{"/api/v1/reports/import-matches", "/api/v1/reports/import-drafts"} {
		hit(nil, "POST", path, nil, 401)
		for _, actor := range []*http.Cookie{area, org, unit} {
			hit(actor, "POST", path, nil, 403)
		}
	}
	hit(sys, "POST", "/api/v1/reports/import-matches", map[string][]string{"fileNames": {"权限单位甲+权限系统.pdf"}}, 200)
	hit(sys, "GET", "/api/v1/institution/filings", nil, 403)
	hit(org, "GET", "/api/v1/institution/filings/"+own, nil, 200)
	hit(org, "GET", "/api/v1/institution/filings/"+other, nil, 404)
	hit(org, "POST", "/api/v1/institution/filings/"+own+"/review-actions", map[string]string{}, 400)
	hit(unit, "GET", "/api/v1/operator/filings/"+own, nil, 200)
	hit(unit, "GET", "/api/v1/operator/filings/"+other, nil, 404)
	assertInstitutionDraftScope(t, db, hit, org, unit)
	hit(unit, "GET", "/api/v1/operator/filings?organization=其他单位", nil, 403)
	hit(unit, "GET", "/api/v1/dashboard/statistics", nil, 403)
	for _, actor := range []*http.Cookie{area, org, unit} {
		hit(actor, "GET", "/api/v1/audit/export", nil, 403)
	}
	hit(nil, "GET", "/api/v1/audit/export", nil, 401)
	export := hit(sys, "GET", "/api/v1/audit/export", nil, 200)
	if !strings.HasPrefix(export.Header().Get("Content-Type"), "text/csv") {
		t.Fatal("系统管理员审计导出未返回 CSV")
	}

	hit(area, "GET", "/api/v1/filings/"+other+"/attachments", nil, 404)
	hit(area, "GET", "/api/v1/filings/"+own+"/attachments", nil, 200)
	if _, err := db.Exec(t.Context(), `UPDATE business_cases
		SET status='pending_initial', operator_origin=true, submitted_at=clock_timestamp()
		WHERE id IN ($1,$2)`, own, other); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(t.Context(), `INSERT INTO case_attachments(case_id,kind,file_name,file_key,size_bytes)
		VALUES ($1,'filing_form','form.pdf','fixture-form',16),
		       ($1,'classification_report','report.pdf','fixture-report',16)`, own); err != nil {
		t.Fatal(err)
	}
	review := map[string]any{"decision": "approve", "expectedVersion": 1}
	hit(area, "POST", "/api/v1/filings/"+other+"/review-actions", review, 404)
	reviewPath := "/api/v1/filings/" + own + "/review-actions"
	initial := decodeWorkflow(t, hit(area, "POST", reviewPath, review, 200), "pending_final")
	hit(area, "POST", reviewPath, review, 409)
	review["expectedVersion"] = initial.Version
	decodeWorkflow(t, hit(area, "POST", reviewPath, review, 200), "approved")
	var recordedStages int
	err = db.QueryRow(t.Context(), `SELECT count(DISTINCT e.from_status)
		FROM case_review_events e JOIN access_accounts a ON a.id=e.operator_id
		WHERE e.case_id=$1 AND a.username=$2 AND e.operator_role='ROLE_REGULATOR' AND e.action='approve'
		AND ((e.from_status='pending_initial' AND e.to_status='pending_final')
			OR (e.from_status='pending_final' AND e.to_status='approved'))`, own, "access-area").
		Scan(&recordedStages)
	if err != nil || recordedStages != 2 {
		t.Fatalf("同一监管账号的两阶段审核未分别留痕: %d %v", recordedStages, err)
	}
	t.Run("运营者首报由管理端终审编号", func(t *testing.T) {
		assertOperatorFilingWorkflow(t, handler, sys, area, org, unit)
	})
	t.Run("运营者首报可不填测评机构", func(t *testing.T) {
		assertOperatorFilingWithoutInstitution(t, handler, sys, area, org, unit)
	})
	t.Run("测评机构选填仅适用于自主备案", func(t *testing.T) {
		managed := accessFiling(t, db, "BA-ACCESS-MANAGED", "权限单位甲", "权限机构甲", unitID, orgID)
		assertOperatorFilingInstitutionEdit(t, handler, unit, managed)
	})
	t.Run("未指定机构的首报可撤回并重提", func(t *testing.T) {
		assertUnassignedFilingWithdrawal(t, handler, area, unit)
	})

	if _, err := db.Exec(t.Context(), "UPDATE directory_parties SET valid_until=current_date-2 WHERE id=$1", orgID); err != nil {
		t.Fatal(err)
	}
	hit(org, "GET", "/api/v1/institution/filings", nil, 401)
	if _, err := db.Exec(t.Context(), "UPDATE directory_parties SET valid_until=current_date+30 WHERE id=$1", orgID); err != nil {
		t.Fatal(err)
	}
	hit(org, "GET", "/api/v1/institution/filings", nil, 200)
	hit(unit, "POST", "/api/v1/auth/logout", nil, 204)
	hit(unit, "GET", "/api/v1/auth/session", nil, 401)
	var denied int
	if err := db.QueryRow(t.Context(), "SELECT count(*) FROM access_events WHERE event='denied' AND operator_id IS NOT NULL").Scan(&denied); err != nil || denied < 10 {
		t.Fatalf("未逐笔登记拒绝事件: count=%d error=%v", denied, err)
	}
}

// assertOperatorFilingWithoutInstitution 用途 验证无机构首报、补正及后续变更和注销。
// 参数 t、handler 为隔离测试与实际路由，四个 Cookie 为已完成登录的业务角色。
// 返回值 无，任一步未进入预期状态或发生机构串读时测试失败。
func assertOperatorFilingWithoutInstitution(t *testing.T, handler http.Handler,
	admin, regulator, institution, operator *http.Cookie,
) {
	t.Helper()
	hit := accessRequest(t, handler)
	const collection = "/api/v1/operator/filings"
	form := map[string]any{"systemName": "未指定机构的首报", "level": "2"}
	var draft struct {
		ID      string
		Version int64
	}
	body := hit(operator, "POST", collection, form, 201).Body.Bytes()
	if err := json.Unmarshal(body, &draft); err != nil || draft.ID == "" {
		t.Fatalf("未保存无机构备案草稿：%s", body)
	}
	local, review := collection+"/"+draft.ID, "/api/v1/filings/"+draft.ID+"/review-actions"
	uploadWorkflowMaterial(t, handler, operator, local+"/attachments", "filing_form")
	uploadWorkflowMaterial(t, handler, operator, local+"/attachments", "classification_report")
	submit := map[string]any{"expectedVersion": draft.Version + 2}
	hit(operator, "POST", local+"/submit", submit, 200)
	hit(institution, "GET", "/api/v1/institution/filings/"+draft.ID, nil, 404)
	decision := map[string]any{"decision": "return_for_correction",
		"comment": "补正业务说明", "expectedVersion": draft.Version + 3}
	hit(regulator, "POST", review, decision, 200)
	form["assessmentOrg"], form["expectedVersion"] = "", draft.Version+4
	hit(operator, "PATCH", local, form, 200)
	submit["expectedVersion"] = draft.Version + 5
	hit(operator, "POST", local+"/submit", submit, 200)
	decision["decision"], decision["expectedVersion"] = "approve", draft.Version+6
	delete(decision, "comment")
	hit(regulator, "POST", review, decision, 200)
	decision["expectedVersion"] = draft.Version + 7
	decision["filingIndustry"] = "其他"
	hit(regulator, "POST", review, decision, 200)
	var detail struct {
		Number, Status, AssessmentOrg string
		AssessmentOrgOptional         bool
	}
	body = hit(operator, "GET", local, nil, 200).Body.Bytes()
	if err := json.Unmarshal(body, &detail); err != nil || len(detail.Number) != 17 ||
		!strings.HasPrefix(detail.Number, "33080099") ||
		detail.Status != "approved" || detail.AssessmentOrg != "" || !detail.AssessmentOrgOptional {
		t.Fatalf("无测评机构的首报终审结果错误：%s", body)
	}
	w := isolatedWorkflow{hit: hit, handler: handler, admin: admin,
		regulator: regulator, institution: institution, operator: operator}
	assertUnassignedFilingApplications(t, w, draft.ID)
}

// assertOperatorFilingInstitutionEdit 验证运营者只有在自主备案中才能显式清空机构。
// 参数 t、handler、operator 为隔离测试、实际路由与已登录运营者，managed 为管理端备案。
// 返回值 无，字段契约或原有机构归属被破坏时测试失败。
func assertOperatorFilingInstitutionEdit(t *testing.T, handler http.Handler, operator *http.Cookie, managed string) {
	t.Helper()
	hit := accessRequest(t, handler)
	const collection = "/api/v1/operator/filings"
	form := map[string]any{"systemName": "权限校验首报", "assessmentOrg": "权限机构甲", "level": "2"}
	draft := decodeWorkflow(t, hit(operator, "POST", collection, form, 201), "draft")
	form["expectedVersion"] = draft.Version
	path := collection + "/" + draft.ID
	delete(form, "assessmentOrg")
	hit(operator, "PATCH", path, form, 400)
	form["assessmentOrg"] = nil
	hit(operator, "PATCH", path, form, 400)
	form["assessmentOrg"] = ""
	hit(operator, "PATCH", collection+"/"+managed, form, 400)
	body := hit(operator, "GET", collection+"/"+managed, nil, 200).Body.String()
	if strings.Contains(body, `"assessmentOrgOptional":true`) ||
		!strings.Contains(body, `"assessmentOrg":"权限机构甲"`) {
		t.Fatalf("管理端草稿未保留必填机构：%s", body)
	}
	hit(operator, "PATCH", path, form, 200)
}

// assertUnassignedFilingWithdrawal 验证无机构首报经监管确认撤回后由原运营者再次提交。
// 参数 t、handler、regulator、operator 为隔离测试、实际路由与已登录监管和运营者。
// 返回值 无，撤回、再次提交或留痕不符时测试失败。
func assertUnassignedFilingWithdrawal(t *testing.T, handler http.Handler, regulator, operator *http.Cookie) {
	t.Helper()
	const collection = "/api/v1/operator/filings"
	hit := accessRequest(t, handler)
	draft := decodeWorkflow(t, hit(operator, "POST", collection, map[string]string{
		"systemName": "未指定测评机构的撤回首报", "level": "2",
	}, 201), "draft")
	local := collection + "/" + draft.ID
	uploadWorkflowMaterial(t, handler, operator, local+"/attachments", "filing_form")
	uploadWorkflowMaterial(t, handler, operator, local+"/attachments", "classification_report")
	sent := decodeWorkflow(t, hit(operator, "POST", local+"/submit",
		map[string]int64{"expectedVersion": draft.Version + 2}, 200), "pending_initial")
	body := hit(operator, "POST", local+"/withdrawal", map[string]any{
		"expectedVersion": sent.Version, "reason": "补充备案材料后再提交",
	}, 200).Body.Bytes()
	var pending struct {
		Request struct {
			ID, Status  string
			CaseVersion int64
		}
	}
	if err := json.Unmarshal(body, &pending); err != nil ||
		pending.Request.ID == "" || pending.Request.Status != "pending" {
		t.Fatalf("无机构备案撤回未进入待确认：%s", body)
	}
	hit(regulator, "POST", "/api/v1/filings/"+draft.ID+"/withdrawal/decision", map[string]any{
		"withdrawalId": pending.Request.ID, "expectedVersion": pending.Request.CaseVersion,
		"decision": "approve", "comment": "同意撤回",
	}, 200)
	withdrawn := decodeWorkflow(t, hit(operator, "GET", local, nil, 200), "withdrawn")
	assertOperatorFilingNotice(t, hit, operator, draft.ID, "withdrawal_approved")
	reposted := decodeWorkflow(t, hit(operator, "POST", local+"/submit",
		map[string]int64{"expectedVersion": withdrawn.Version}, 200), "pending_initial")
	if reposted.ID != draft.ID {
		t.Fatal("重报应继续使用原备案记录")
	}
	history := hit(operator, "GET", local+"/review-history", nil, 200).Body.String()
	if !strings.Contains(history, `"action":"submit","fromStatus":"withdrawn","toStatus":"pending_initial"`) {
		t.Fatalf("运营者重报未记录撤回前态: %s", history)
	}
}

// assertUnassignedFilingApplications 验证无机构备案的变更、注销进入监管待办并完成两级审核。
// 参数 t、w 为隔离测试与已登录角色联测环境，filingID 为无机构已审批备案。
// 返回值 无，监管待办不可见、机构串读或业务审核失败时测试失败。
func assertUnassignedFilingApplications(t *testing.T, w isolatedWorkflow, filingID string) {
	t.Helper()
	const base = "/api/v1/operator/filing-applications"
	form := map[string]any{"filingId": filingID, "type": "change", "reason": "更新备案系统名称",
		"changes": map[string]string{"systemName": "无测评机构的变更备案"}}
	item := decodeWorkflow(t, w.hit(w.operator, "POST", base, form, 201), "draft")
	local := base + "/" + item.ID
	uploadWorkflowMaterial(t, w.handler, w.operator, local+"/attachments", "change_statement")
	sent := decodeWorkflow(t, w.hit(w.operator, "POST", local+"/submit",
		map[string]int64{"expectedVersion": item.Version + 1}, 200), "pending_initial")
	tasks := w.hit(w.admin, "GET", "/api/v1/workbench/overview", nil, 200).Body.String()
	if !strings.Contains(tasks, item.ID) {
		t.Fatalf("无机构备案申请未出现在监管待办：%s", tasks)
	}
	deadline := w.hit(w.operator, "GET", "/api/v1/operator/workbench/deadlines/filing-applications/"+item.ID, nil, 200).Body.String()
	if !strings.Contains(deadline, `"waitingFor":"regulator"`) {
		t.Fatalf("无机构备案申请的办理时限没有指向监管初审：%s", deadline)
	}
	w.hit(w.institution, "GET", "/api/v1/institution/filing-applications/"+item.ID, nil, 404)
	path := "/api/v1/filing-applications/" + item.ID + "/review-actions"
	first := w.review(t, w.regulator, path, sent.Version, "approve", "pending_final", nil)
	w.review(t, w.admin, path, first.Version, "approve", "approved", nil)
	assertOperatorFilingNotice(t, w.hit, w.operator, item.ID, "approved")
	w.cancelFiling(t, filingID)
}

// assertOperatorFilingNotice 确认指定备案或申请的状态通知已送达运营者。
// 参数 t、hit、operator 为测试、实际路由与已登录会话，id、state 为业务标识和通知状态。
// 返回值 无，收件箱无法读取或缺少目标通知时测试失败。
func assertOperatorFilingNotice(t *testing.T, hit requestAccess, operator *http.Cookie, id, state string) {
	t.Helper()
	var page struct {
		Items []struct{ ResourceID, State string }
	}
	body := hit(operator, "GET", "/api/v1/operator/feedback", nil, 200).Body.Bytes()
	if err := json.Unmarshal(body, &page); err != nil {
		t.Fatalf("读取运营者通知失败：%v", err)
	}
	for _, item := range page.Items {
		if item.ResourceID == id && item.State == state {
			return
		}
	}
	t.Fatalf("运营者未收到单据 %s 的 %s 通知", id, state)
}

// assertOperatorFilingWorkflow 用途 通过三端会话验证首报、核实行业和正式回执。
// 参数 t、handler 为隔离测试会话和真实路由，admin、regulator、institution、operator 为四种角色会话。
// 返回值 终审通过的同一备案标识，供后续跨角色办理。
func assertOperatorFilingWorkflow(t *testing.T, handler http.Handler,
	admin, regulator, institution, operator *http.Cookie,
) string {
	t.Helper()
	hit := accessRequest(t, handler)
	const collection = "/api/v1/operator/filings"
	form := map[string]string{"systemName": "权限流程首报", "assessmentOrg": "权限机构甲", "level": "2"}
	var draft struct {
		ID      string
		Version int64
	}
	body := hit(operator, "POST", collection, form, 201).Body.Bytes()
	if err := json.Unmarshal(body, &draft); err != nil || draft.ID == "" {
		t.Fatalf("未保存首报草稿: %s", body)
	}
	local := collection + "/" + draft.ID
	review := "/api/v1/filings/" + draft.ID + "/review-actions"
	uploadWorkflowMaterial(t, handler, operator, local+"/attachments", "filing_form")
	uploadWorkflowMaterial(t, handler, operator, local+"/attachments", "classification_report")
	hit(operator, "POST", local+"/submit", map[string]int64{"expectedVersion": draft.Version + 2}, 200)
	deadline := hit(operator, "GET", "/api/v1/operator/workbench/deadlines/filings/"+draft.ID, nil, 200).Body.String()
	if !strings.Contains(deadline, `"waitingFor":"regulator"`) {
		t.Fatalf("提交后办理时限没有指向监管初审: %s", deadline)
	}
	receipt := hit(operator, "GET", local+"/receipt", nil, 200).Body.String()
	if !strings.Contains(receipt, "当前备案编号：待分配") {
		t.Fatalf("送审回执未显示待分配: %s", receipt)
	}
	number := checkFilingNumberReview(t, hit, review, draft.ID, draft.Version+3, admin, institution, operator)
	receipt = hit(operator, "GET", local+"/receipt", nil, 200).Body.String()
	if !strings.Contains(receipt, "审核通过回执") || !strings.Contains(receipt, "当前备案编号："+number) {
		t.Fatalf("最终回执未显示已分配编号: %s", receipt)
	}
	return draft.ID
}

// checkFilingNumberReview 用途 核对管理端行业核实、正式发号和审批后的运营者可见状态。
// 参数 t、hit 为测试与请求入口，path、id、version 为送审记录，各 Cookie 代表已登录角色。
// 返回值 终审分配的正式备案编号。
func checkFilingNumberReview(t *testing.T, hit requestAccess, path, id string, version int64,
	admin, institution, operator *http.Cookie,
) string {
	t.Helper()
	decision := map[string]any{"decision": "approve", "expectedVersion": version, "filingIndustry": "其他"}
	hit(operator, "POST", path, decision, 403)
	verifyInstitutionReviewAction(t, hit(institution, "GET", "/api/v1/institution/filings/"+id, nil, 200))
	hit(institution, "POST", "/api/v1/institution/filings/"+id+"/review-actions", decision, 400)
	delete(decision, "filingIndustry")
	hit(institution, "POST", "/api/v1/institution/filings/"+id+"/review-actions", decision, 200)
	decision["expectedVersion"] = version + 1
	hit(institution, "POST", "/api/v1/institution/filings/"+id+"/review-actions", decision, 409)
	missing := hit(admin, "POST", path, decision, 400).Body.String()
	if !strings.Contains(missing, "filing_industry_unverified") {
		t.Fatalf("终审缺少已核实行业的错误不符: %s", missing)
	}
	decision["filingIndustry"] = "其他"
	hit(admin, "POST", path, decision, 200)
	var detail struct{ Number, Status string }
	body := hit(operator, "GET", "/api/v1/operator/filings/"+id, nil, 200).Body.Bytes()
	if err := json.Unmarshal(body, &detail); err != nil || detail.Status != "approved" ||
		!strings.HasPrefix(detail.Number, "33080099") || len(detail.Number) != 17 {
		t.Fatalf("运营者详情未同步最终编号和审批状态: %s", body)
	}
	return detail.Number
}

// verifyInstitutionReviewAction 核对机构待初审详情向机构席位声明可执行的初审动作。
// 参数 t、response 为测试上下文及已认证机构的详情响应。
// 返回值 无。
func verifyInstitutionReviewAction(t *testing.T, response *httptest.ResponseRecorder) {
	t.Helper()
	var detail struct{ AllowedActions []string }
	if err := json.Unmarshal(response.Body.Bytes(), &detail); err != nil ||
		!slices.Equal(detail.AllowedActions, []string{"approve", "return_for_correction"}) {
		t.Fatalf("机构待初审详情动作不符：%v, %v", detail.AllowedActions, err)
	}
}

// assertInstitutionDraftScope 核对机构未核实代报草稿的归属与运营者正常权限。
// 参数 t、db、hit 为测试入口与隔离库，institution 和 operator 为已认证的两类业务会话。
// 返回值 无。
func assertInstitutionDraftScope(t *testing.T, db *pgxpool.Pool, hit requestAccess, institution, operator *http.Cookie) {
	t.Helper()
	const collection = "/api/v1/institution/filings"
	form := map[string]any{
		"number": "ACCESS-INSTITUTION-DRAFT", "systemName": "未核实草稿",
		"organizationName": "权限单位甲", "level": "2",
	}
	var draft struct{ ID string }
	body := hit(institution, "POST", collection, form, 201).Body.Bytes()
	if err := json.Unmarshal(body, &draft); err != nil || draft.ID == "" {
		t.Fatalf("无法读取机构草稿：%v", err)
	}
	hit(institution, "GET", collection+"/"+draft.ID, nil, 200)
	const operatorCollection = "/api/v1/operator/filings"
	if listing := hit(operator, "GET", operatorCollection, nil, 200).Body.String(); strings.Contains(listing, draft.ID) {
		t.Fatal("运营者看到了未核实归属的机构代报草稿")
	}
	path := operatorCollection + "/" + draft.ID
	for _, suffix := range []string{"", "/attachments", "/review-history", "/receipt"} {
		hit(operator, "GET", path+suffix, nil, 404)
	}
	hit(operator, "POST", path+"/submit", map[string]int{"expectedVersion": 1}, 404)
	assertLegacyDraftNoticeScope(t, db, hit, operator, draft.ID)
}

// assertLegacyDraftNoticeScope 验证旧版本投递的无可信归属意见不会进入运营者收件箱。
// 参数 t、db、hit 为隔离环境，operator、filingID 为运营者会话和无归属备案。
// 返回值 无。
func assertLegacyDraftNoticeScope(t *testing.T, db *pgxpool.Pool, hit requestAccess,
	operator *http.Cookie, filingID string,
) {
	t.Helper()
	var notice string
	if err := db.QueryRow(t.Context(), `INSERT INTO review_notices
		(audience,resource,resource_id,event_version,state,recipient,reference,subject,comment)
		VALUES('operator','filings',$1,1,'returned','权限单位甲','测试引用','未核实草稿','测试意见')
		RETURNING id::text`, filingID).Scan(&notice); err != nil {
		t.Fatal(err)
	}
	const inbox = "/api/v1/operator/feedback"
	if listing := hit(operator, "GET", inbox, nil, 200).Body.String(); strings.Contains(listing, notice) {
		t.Fatal("运营者收到了未核实归属的历史退回意见")
	}
	hit(operator, "POST", inbox+"/"+notice+"/acknowledge", nil, 404)
}

// uploadWorkflowMaterial 通过运营者会话上传首报所需的合成 PDF。
// 参数 t、handler 为测试与路由，operator 为已登录运营者，path、kind 为材料地址与类别。
// 返回值 无。
func uploadWorkflowMaterial(t *testing.T, handler http.Handler, operator *http.Cookie, path, kind string) {
	t.Helper()
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	if err := form.WriteField("kind", kind); err != nil {
		t.Fatal(err)
	}
	file, err := form.CreateFormFile("file", "测试材料.pdf")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(file, "%PDF-1.7\n% isolated role fixture\n%%EOF"); err != nil {
		t.Fatal(err)
	}
	if err := form.Close(); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest("POST", "http://127.0.0.1:18549"+path, &body)
	req.Header.Set("Content-Type", form.FormDataContentType())
	req.AddCookie(operator)
	res := httptest.NewRecorder()
	handler.ServeHTTP(res, req)
	if res.Code != http.StatusCreated {
		t.Fatalf("上传 %s 返回 %d: %s", kind, res.Code, res.Body.String())
	}
}

// accessTestSchema 在显式隔离的数据库中为本次运行建立独立模式。
// 参数 t 为测试环境，dsn 为调用方给出的测试连接。
// 返回值 只使用本次运行模式并由测试清理的连接池。
func accessTestSchema(t *testing.T, dsn string) *pgxpool.Pool {
	t.Helper()
	config, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	root, err := pgxpool.NewWithConfig(t.Context(), config.Copy())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(root.Close)
	name := fmt.Sprintf("access_role_test_%d", time.Now().UnixNano())
	quoted := pgx.Identifier{name}.Sanitize()
	if _, err := root.Exec(t.Context(), "CREATE SCHEMA "+quoted); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := root.Exec(context.Background(), "DROP SCHEMA "+quoted+" CASCADE"); err != nil {
			t.Error(err)
		}
	})
	config.ConnConfig.RuntimeParams["search_path"] = name
	pool, err := pgxpool.NewWithConfig(t.Context(), config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}

// accessSubjects 登记两区县的单位和有效期内的机构测试夹具。
// 参数 t 为测试，db 为专用隔离数据库。
// 返回值 两个单位及两个机构的稳定标识。
func accessSubjects(t *testing.T, db *pgxpool.Pool) (string, string, string, string) {
	t.Helper()
	var unit, otherUnit, org, otherOrg string
	for _, row := range []struct {
		name, code, district string
		id                   *string
	}{
		{"权限单位甲", "913310020000000001", "椒江区", &unit},
		{"权限单位乙", "913310030000000001", "黄岩区", &otherUnit},
	} {
		err := db.QueryRow(t.Context(), `INSERT INTO directory_parties(kind, scope_name, name, code, district)
			VALUES ('unit',$1,$1,$2,$3) RETURNING id::text`,
			row.name, row.code, row.district).Scan(row.id)
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, row := range []struct {
		name string
		id   *string
	}{{"权限机构甲", &org}, {"权限机构乙", &otherOrg}} {
		err := db.QueryRow(t.Context(), `INSERT INTO directory_parties(kind, scope_name, name, code, qualification, valid_until)
			VALUES ('institution',$1,$1,$1,'测试资质',current_date+30) RETURNING id::text`, row.name).Scan(row.id)
		if err != nil {
			t.Fatal(err)
		}
	}
	return unit, otherUnit, org, otherOrg
}

// accessFiling 创建由真实名录 ID 归属的隔离备案夹具。
// 参数 t、db 为测试环境，number、unit、org 和关联 ID 描述备案归属。
// 返回值 新测试备案标识。
func accessFiling(t *testing.T, db *pgxpool.Pool, number, unit, org, unitID, orgID string) string {
	t.Helper()
	var id string
	err := db.QueryRow(t.Context(), `INSERT INTO business_cases(kind, number, system_name, organization_name,
		assessment_org, level, directory_unit_id, directory_institution_id)
		VALUES ('filing',$1,$1,$2,$3,'2',$4,$5) RETURNING id::text`, number, unit, org, unitID, orgID).Scan(&id)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

type requestAccess func(*http.Cookie, string, string, any, int) *httptest.ResponseRecorder

// accessRequest 发送带可选会话的真实应用路由请求并校验 HTTP 状态。
// 参数 t 为测试，handler 为由 cmd/manager 装配的 HTTP 路由。
// 返回值 可执行指定请求与 HTTP 断言的函数。
func accessRequest(t *testing.T, handler http.Handler) requestAccess {
	return func(cookie *http.Cookie, method, path string, input any, status int) *httptest.ResponseRecorder {
		t.Helper()
		var body []byte
		if input != nil {
			body, _ = json.Marshal(input)
		}
		r := httptest.NewRequest(method, "http://127.0.0.1:18549"+path, bytes.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		if cookie != nil {
			r.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s %s 实际 %d，预期 %d: %s", method, path, w.Code, status, w.Body.String())
		}
		return w
	}
}

// accessLogin 执行首次登录、改密、旧会话撤销与正式重登。
// 参数 t 为测试，hit 为请求入口，username 为账号，area 为监管账号的可选绑定辖区。
// 返回值 已完成首登要求的新会话 Cookie。
func accessLogin(t *testing.T, hit requestAccess, username string, area ...string) *http.Cookie {
	t.Helper()
	credentials := map[string]string{"username": username, "password": testInitialPassword}
	if len(area) > 0 {
		credentials["areaCode"] = area[0]
	}
	first := hit(nil, "POST", "/api/v1/auth/login",
		credentials, 200).Result().Cookies()[0]
	if !first.HttpOnly || first.SameSite != http.SameSiteStrictMode {
		t.Fatal("会话 Cookie 缺少浏览器防护")
	}
	hit(first, "GET", "/api/v1/filings", nil, 403)
	hit(first, "POST", "/api/v1/auth/password",
		map[string]string{"currentPassword": testInitialPassword, "newPassword": testUpdatedPassword}, 204)
	hit(first, "GET", "/api/v1/auth/session", nil, 401)
	credentials["password"] = testUpdatedPassword
	return hit(nil, "POST", "/api/v1/auth/login",
		credentials, 200).Result().Cookies()[0]
}
