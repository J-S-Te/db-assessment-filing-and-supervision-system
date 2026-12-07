package main

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"grade-business/internal/access"
	"grade-business/internal/cases"
	"grade-business/internal/filingaudit"
	"grade-business/internal/filingpolicy"
	"grade-business/internal/precheck"
	"grade-business/migrations"
)

// TestFilingMaterialReviewScope 验证备案材料逐项复核的辖区、版本与持久化。
// 参数 t 提供隔离数据库及真实管理端路由的验证上下文。
// 返回值 无。
func TestFilingMaterialReviewScope(t *testing.T) {
	dsn := os.Getenv("GRADE_ACCESS_TEST_DSN")
	if dsn == "" {
		t.Skip("需要单独隔离的 GRADE_ACCESS_TEST_DSN")
	}
	db := accessTestSchema(t, dsn)
	if err := migrations.Apply(t.Context(), db); err != nil {
		t.Fatal(err)
	}
	first, second, org, _ := accessSubjects(t, db)
	if _, err := db.Exec(t.Context(), `UPDATE directory_parties SET district=CASE id
		WHEN $1 THEN '330802' ELSE '衢江区' END WHERE id IN ($1,$2)`, first, second); err != nil {
		t.Fatal(err)
	}
	own := accessFiling(t, db, "MATERIAL-OWN", "权限单位甲", "权限机构甲", first, org)
	other := accessFiling(t, db, "MATERIAL-OTHER", "权限单位乙", "权限机构甲", second, org)
	hit := filingReviewRoutes(t, db, own)
	var countyReviewer string
	for _, code := range []string{"330802", "330800"} {
		reviewer, err := access.Provision(t.Context(), db, access.AccountInput{
			Username: "audit-" + code, Name: "测试监管员", Role: access.Regulator,
			AreaCode: code, PersonKey: "audit-" + code, Password: testInitialPassword,
		})
		if err != nil {
			t.Fatal(err)
		}
		if code == "330802" {
			countyReviewer = reviewer
		}
	}
	county := accessLogin(t, hit, "audit-330802", "330802")
	city := accessLogin(t, hit, "audit-330800", "330800")
	assertSplitIdentityMaterialReviews(t, db, hit, county, own, countyReviewer)
	assertFilingMaterialReview(t, hit, county, city, own, other)
	assertFilingContentPrecheck(t, db, hit, county, own, other, countyReviewer)
	assertFilingWordLayout(t, db, hit, county, city, own)
	if _, err := db.Exec(t.Context(), "UPDATE business_cases SET material_revision=material_revision+1 WHERE id=$1", own); err != nil {
		t.Fatal(err)
	}
	if result := hit(county, "GET", "/api/v1/filings/"+own+"/prechecks/review", nil, 200); strings.Contains(result.Body.String(), "请补充盖章后的材料") ||
		strings.Contains(result.Body.String(), "legacyIdentityReview") {
		t.Fatal("新版材料沿用了旧版人工意见")
	}
}

// assertSplitIdentityMaterialReviews 用途 核对合并规则的历史人工意见和拆分后的独立审核。
// 参数 t、db、hit 分别为测试、隔离数据库和实际路由。
// 参数 county 为监管会话，filingID 为备案标识，reviewerID 为历史审核人员标识。
// 返回值 无。
func assertSplitIdentityMaterialReviews(t *testing.T, db *pgxpool.Pool, hit requestAccess,
	county *http.Cookie, filingID, reviewerID string,
) {
	t.Helper()
	const legacyRemark = "拆分前的原始审核意见"
	if _, err := db.Exec(t.Context(), `INSERT INTO filing_material_reviews
		(filing_id,material_revision,rule_id,version,status,remark,reviewer_id,reviewer_name)
		SELECT c.id,c.material_revision,'system_and_unit',1,'fail',$2,$3,'测试监管员'
		FROM business_cases c WHERE c.id=$1`, filingID, legacyRemark, reviewerID); err != nil {
		t.Fatal(err)
	}
	path := "/api/v1/filings/" + filingID + "/prechecks/review"
	type reviewSummary struct {
		RuleID string `json:"ruleId"`
		Status string `json:"status"`
		Remark string `json:"remark"`
	}
	var result struct {
		MaterialRevision int64 `json:"materialRevision"`
		Items            []struct {
			RuleID string         `json:"ruleId"`
			Review *reviewSummary `json:"review"`
		} `json:"items"`
		LegacyIdentityReview *reviewSummary `json:"legacyIdentityReview"`
	}
	if err := json.Unmarshal(hit(county, "GET", path, nil, 200).Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	legacy := result.LegacyIdentityReview
	if len(result.Items) != 12 || legacy == nil || legacy.RuleID != filingaudit.LegacyIdentityRuleID ||
		legacy.Status != "fail" || legacy.Remark != legacyRemark {
		t.Fatalf("旧意见应在独立历史字段中保留，并提供 12 条当前审核规则：%+v", result)
	}
	for _, item := range result.Items {
		if item.RuleID == filingaudit.LegacyIdentityRuleID || item.Review != nil {
			t.Fatalf("旧意见不得成为当前规则的审核状态：%+v", item)
		}
	}
	body := map[string]any{"status": "pass", "materialRevision": result.MaterialRevision, "expectedVersion": 0}
	hit(county, "PUT", path+"/"+filingaudit.LegacyIdentityRuleID, body, 400)
	hit(county, "PUT", path+"/"+filingaudit.SystemInformationRuleID, body, 200)
	body["status"] = "fail"
	hit(county, "PUT", path+"/"+filingaudit.UnitInformationRuleID, body, 200)
	result.Items = nil
	if err := json.Unmarshal(hit(county, "GET", path, nil, 200).Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	statuses := make(map[string]string, len(result.Items))
	for _, item := range result.Items {
		if item.Review != nil {
			statuses[item.RuleID] = item.Review.Status
		}
	}
	if statuses[filingaudit.SystemInformationRuleID] != "pass" || statuses[filingaudit.UnitInformationRuleID] != "fail" ||
		result.LegacyIdentityReview == nil || result.LegacyIdentityReview.Remark != legacyRemark {
		t.Fatalf("系统和单位意见应分别存储，历史意见继续可读：%+v", result)
	}
}

// assertFilingWordLayout 用途 核对版式接口沿用原件访问范围并返回相同的 DOCX。
// 参数 t、db、hit 为隔离验证上下文，county、city 为已登录监管员，filingID 为合成备案。
// 返回值 无。
func assertFilingWordLayout(t *testing.T, db *pgxpool.Pool, hit requestAccess,
	county, city *http.Cookie, filingID string,
) {
	t.Helper()
	var attachmentID string
	err := db.QueryRow(t.Context(), `SELECT id FROM case_attachments
		WHERE case_id=$1 AND kind='classification_report'`, filingID).Scan(&attachmentID)
	if err != nil {
		t.Fatal(err)
	}
	base := "/api/v1/filings/" + filingID + "/attachments/" + attachmentID
	path := base + "/text?layout=word"
	hit(nil, http.MethodGet, path, nil, http.StatusUnauthorized)
	original := hit(county, http.MethodGet, base, nil, http.StatusOK)
	for _, reviewer := range []*http.Cookie{county, city} {
		preview := hit(reviewer, http.MethodGet, path, nil, http.StatusOK)
		if !bytes.Equal(preview.Body.Bytes(), original.Body.Bytes()) ||
			preview.Header().Get("Cache-Control") != "no-store" {
			t.Fatal("版式预览应返回未经修改的备案附件")
		}
	}
}

// filingReviewRoutes 组装带本地正文读取和后台任务的实际备案路由。
// 参数 t、db、filingID 为测试、隔离库和合成原件所属备案。
// 返回值 可发起真实请求的端点。
func filingReviewRoutes(t *testing.T, db *pgxpool.Pool, filingID string) requestAccess {
	t.Helper()
	directory := t.TempDir()
	key := strings.Repeat("a", 48)
	payload := filingAuditWord(t, "盖章状态：未盖章", "承载数据：测试工单")
	if err := os.WriteFile(filepath.Join(directory, key), payload, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(t.Context(), `INSERT INTO case_attachments(case_id,kind,file_name,file_key,size_bytes)
		VALUES($1,'classification_report','定级报告.docx',$2,$3)`, filingID, key, len(payload)); err != nil {
		t.Fatal(err)
	}
	records, err := cases.New(db, directory, "辖区测试")
	if err != nil {
		t.Fatal(err)
	}
	checks := precheck.New(db, materialSource(records), materialContent(records, nil))
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); checks.Run(ctx) }()
	t.Cleanup(func() { cancel(); <-done })
	cfg := settings{address: "127.0.0.1:18549"}
	return accessRequest(t, routes(cfg, db, records, checks, http.NotFoundHandler()))
}

// filingAuditWord 生成带指定正文的最小合成 DOCX 原件。
// 参数 t 为测试，lines 为需要由真实解析器读出的段落。
// 返回值 关闭并完成写入的 DOCX 字节。
func filingAuditWord(t *testing.T, lines ...string) []byte {
	t.Helper()
	var content bytes.Buffer
	archive := zip.NewWriter(&content)
	entry, err := archive.Create("word/document.xml")
	if err != nil {
		t.Fatal(err)
	}
	var xmlDoc bytes.Buffer
	xmlDoc.WriteString(`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>`)
	for _, text := range lines {
		xmlDoc.WriteString("<w:p><w:r><w:t>")
		if err := xml.EscapeText(&xmlDoc, []byte(text)); err != nil {
			t.Fatal(err)
		}
		xmlDoc.WriteString("</w:t></w:r></w:p>")
	}
	xmlDoc.WriteString("</w:body></w:document>")
	if _, err := entry.Write(xmlDoc.Bytes()); err != nil {
		t.Fatal(err)
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	return content.Bytes()
}

// assertFilingContentPrecheck 用途 等待文档预审并检查当前规则和原件定位。
// 参数 t、db、hit、county 为测试、隔离数据库、路由和会话，own、other、reviewer 为备案和审核人。
// 返回值 无。
func assertFilingContentPrecheck(t *testing.T, db *pgxpool.Pool, hit requestAccess,
	county *http.Cookie, own, other, reviewer string,
) {
	t.Helper()
	base := "/api/v1/filings/"
	var job precheck.Job
	for range 25 {
		result := hit(county, "GET", base+own+"/prechecks/latest", nil, 200)
		if err := json.Unmarshal(result.Body.Bytes(), &job); err != nil {
			t.Fatal(err)
		}
		if job.Status == "succeeded" || job.Status == "failed" {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if job.Status != "succeeded" || len(job.Checks) != len(filingaudit.Rules()) || len(job.Findings) != 2 {
		t.Fatalf("预审未按原件完成全部规则和原有缺件检查：%s %d %d", job.Status, len(job.Checks), len(job.Findings))
	}
	index := slices.IndexFunc(job.Checks, func(check filingaudit.Result) bool { return check.RuleID == "seals" })
	if index < 0 {
		t.Fatal("预审未返回用章审核结果")
	}
	seal := job.Checks[index]
	if seal.Status != "fail" || len(seal.Evidence) != 1 || seal.Evidence[0].FileName != "定级报告.docx" ||
		seal.Evidence[0].Location != "第 1 段" || seal.Evidence[0].Quote != "盖章状态：未盖章" {
		t.Fatalf("真实正文未形成对应的用章异常及段落位置: %+v", seal)
	}
	hit(county, "GET", base+other+"/prechecks/"+job.ID, nil, 404)
	assertConsolidatedFilingIssueReview(t, db, hit, county, own, job.ID, reviewer)
	assertFilingIssueReviews(t, db, hit, county, own, other, job)
	assertArchivedReportDateReviewLocation(t, db, hit, county, own, job.ID)
	assertArchivedDOCXIssueReviewLocations(t, db, hit, county, own, job.ID)
}

// assertArchivedDOCXIssueReviewLocations 用途 验证已归档批次从同一份 DOCX 恢复段落导航。
// 参数 t、db、hit、county、filing、job 为隔离验证上下文、路由、会话和旧批次归属。
// 返回值 无。
func assertArchivedDOCXIssueReviewLocations(t *testing.T, db *pgxpool.Pool, hit requestAccess,
	county *http.Cookie, filing, job string,
) {
	t.Helper()
	var reportID string
	if err := db.QueryRow(t.Context(), `SELECT id FROM case_attachments
		WHERE case_id=$1 AND kind='classification_report'`, filing).Scan(&reportID); err != nil {
		t.Fatal(err)
	}
	issue := filingaudit.IdentifyIssue(filingaudit.Issue{
		RuleID: "protection_level", Kind: "pending", Status: "pending", Source: "summary",
		Message: "定级报告第1段写“盖章状态：未盖章”，第2段写“承载数据：测试工单”，第3段也写“承载数据：测试工单”。",
		ReviewLocations: []filingaudit.IssueReviewLocation{{Label: "查阅定级报告", Evidence: filingaudit.Evidence{
			AttachmentID: reportID, FileName: "定级报告.docx",
		}}},
	})
	if _, err := db.Exec(t.Context(), `UPDATE filing_precheck_history
		SET audit_issues=audit_issues || $2::jsonb WHERE id=$1`, job, []filingaudit.Issue{issue}); err != nil {
		t.Fatal(err)
	}
	path := "/api/v1/filings/" + filing + "/prechecks/" + job + "/issues"
	var page struct{ Items []filingaudit.Issue }
	if err := json.Unmarshal(hit(county, "GET", path, nil, 200).Body.Bytes(), &page); err != nil {
		t.Fatal(err)
	}
	for _, item := range page.Items {
		if item.ID == issue.ID {
			want := []string{"第 1 段", "第 2 段"}
			var actual []string
			for index, ref := range item.ReviewLocations {
				if ref.AttachmentID != reportID || ref.Quote != "" || ref.WordAnchor.Paragraph != index+1 {
					t.Fatalf("历史批注导航的原件或引文不正确：%+v", ref)
				}
				actual = append(actual, ref.Location)
			}
			if !slices.Equal(actual, want) || len(item.Evidence) != 0 {
				t.Fatalf("旧批次应仅恢复核验通过的 DOCX 位置：%+v", item)
			}
			return
		}
	}
	t.Fatal("待核摘要未从历史批次返回")
}

// assertArchivedReportDateReviewLocation 用途 验证旧批次待核项能打开缺少日期证据的一侧原件。
// 参数 t、db、hit、county、filing、job 为测试、隔离数据库、路由、会话、备案及已归档批次。
// 返回值 无。报告复核范围独立于原有备案表证据且继承历史问题标识。
func assertArchivedReportDateReviewLocation(t *testing.T, db *pgxpool.Pool, hit requestAccess,
	county *http.Cookie, filing, job string,
) {
	t.Helper()
	const formFile = "9f34e8b2-8847-4e4d-be93-04c1397687e1"
	var reportFile string
	err := db.QueryRow(t.Context(), `SELECT m->>'id'
		FROM filing_precheck_history j CROSS JOIN LATERAL jsonb_array_elements(j.materials) m
		WHERE j.id=$1 AND m->>'kind'='classification_report'`, job).Scan(&reportFile)
	if err != nil || reportFile == "" {
		t.Fatalf("历史批次测试报告未登记：%v", err)
	}
	issue := filingaudit.IdentifyIssue(filingaudit.Issue{
		RuleID: "classification_date", Field: "form_report_classification_date",
		Kind: "pending", Status: "pending", Source: "ai",
		Message: "定级报告缺少可与备案表比对的定级时间实填原文。",
		Evidence: []filingaudit.Evidence{{
			AttachmentID: formFile, FileName: "备案表.docx", Location: "第 2 段", Quote: "测试日期",
		}},
	})
	formSnapshot := []filingpolicy.Material{{ID: formFile, Kind: "filing_form", FileName: "备案表.docx"}}
	if _, err := db.Exec(t.Context(), `UPDATE filing_precheck_history
		SET audit_issues=audit_issues || $2::jsonb, materials=materials || $3::jsonb
		WHERE id=$1`, job, []filingaudit.Issue{issue}, formSnapshot); err != nil {
		t.Fatal(err)
	}
	var page struct {
		Items []struct {
			ID              string `json:"issueId"`
			Evidence        []filingaudit.Evidence
			ReviewLocations []struct {
				filingaudit.Evidence
				Label string
			}
		}
	}
	path := "/api/v1/filings/" + filing + "/prechecks/" + job + "/issues"
	if err := json.Unmarshal(hit(county, "GET", path, nil, 200).Body.Bytes(), &page); err != nil {
		t.Fatal(err)
	}
	for _, item := range page.Items {
		if item.ID != issue.ID {
			continue
		}
		if len(item.Evidence) != 1 || item.Evidence[0].AttachmentID != formFile ||
			len(item.ReviewLocations) != 1 || item.ReviewLocations[0].AttachmentID != reportFile ||
			item.ReviewLocations[0].Quote != "" || item.ReviewLocations[0].Label == "" {
			t.Fatalf("历史待核项应分开保留表侧原文和报告查阅入口：%+v", item)
		}
		return
	}
	t.Fatal("历史日期待核项未返回")
}

// assertFilingMaterialReview 检查真实接口保存、拒绝跨区和并发旧版本写入。
// 参数 t、hit 为测试环境，county、city 为会话，own、other 为不同辖区备案。
// 返回值 无。
func assertFilingMaterialReview(t *testing.T, hit requestAccess, county, city *http.Cookie, own, other string) {
	t.Helper()
	path := "/api/v1/filings/" + own + "/prechecks/review"
	outside := "/api/v1/filings/" + other + "/prechecks/review"
	hit(nil, "GET", path, nil, 401)
	hit(county, "GET", outside, nil, 404)
	hit(city, "GET", outside, nil, 200)
	result := hit(county, "GET", path, nil, 200)
	var review struct {
		MaterialRevision int64 `json:"materialRevision"`
		Items            []struct {
			RuleID string `json:"ruleId"`
		} `json:"items"`
	}
	if err := json.Unmarshal(result.Body.Bytes(), &review); err != nil || len(review.Items) != len(filingaudit.Rules()) {
		t.Fatalf("未返回完整审核目录：%v", err)
	}
	rule := "/seals"
	body := map[string]any{"status": "fail", "remark": "请补充盖章后的材料",
		"materialRevision": review.MaterialRevision, "expectedVersion": 0}
	hit(county, "PUT", outside+rule, body, 404)
	hit(county, "PUT", path+rule, body, 200)
	hit(city, "PUT", path+rule, body, 409)
	persisted := hit(city, "GET", path, nil, 200)
	if !strings.Contains(persisted.Body.String(), "请补充盖章后的材料") {
		t.Fatal("辖区内另一审核席位未读取到已保存的意见")
	}
	hit(county, "POST", "/api/v1/filings/"+own+"/prechecks", nil, 202)
	hit(county, "POST", "/api/v1/filings/"+other+"/prechecks", nil, 404)
}

// assertFilingIssueReviews 用途 验证同一备案的逐条复核及历史归档可从真实接口读取。
// 参数 t、db、hit、county、own、other、job 为测试、隔离数据库、路由、会话、两个备案及完成任务。
// 返回值 无。
func assertFilingIssueReviews(t *testing.T, db *pgxpool.Pool, hit requestAccess, county *http.Cookie, own, other string, job precheck.Job) {
	t.Helper()
	base := "/api/v1/filings/" + own + "/prechecks"
	path := base + "/" + job.ID + "/issues"
	var page struct {
		MaterialRevision int64 `json:"materialRevision"`
		Available        bool  `json:"available"`
		Items            []struct {
			ID, RuleID, Status string
			IssueID            string                 `json:"issueId"`
			Evidence           []filingaudit.Evidence `json:"evidence"`
		} `json:"items"`
	}
	result := hit(county, "GET", path, nil, 200)
	if err := json.Unmarshal(result.Body.Bytes(), &page); err != nil || !page.Available {
		t.Fatalf("逐条问题不可读取：%s，%v", result.Body.String(), err)
	}
	var issue, attachmentID string
	for _, item := range page.Items {
		if item.RuleID == "seals" && item.Status == "confirmed" && len(item.Evidence) > 0 {
			issue = item.IssueID
			attachmentID = item.Evidence[0].AttachmentID
			break
		}
	}
	if issue == "" || attachmentID == "" {
		t.Fatal("本地规则发现没有保存为可核验的问题")
	}
	hit(county, "GET", "/api/v1/filings/"+other+"/prechecks/"+job.ID+"/issues", nil, 404)
	decision := map[string]any{"materialRevision": page.MaterialRevision, "expectedVersion": 0,
		"decision": "confirmed", "remark": "逐条核实原件"}
	hit(county, "PUT", path+"/"+issue+"/review", decision, 200)
	hit(county, "PUT", path+"/"+issue+"/review", decision, 409)
	// 规则或档案指纹变化后，冻结批次仍可继续保存人工意见；材料版本未变。
	var frozenIssue string
	for _, item := range page.Items {
		if item.IssueID != issue && item.RuleID != "" && item.Status == "pending" {
			frozenIssue = item.IssueID
			break
		}
	}
	if frozenIssue == "" {
		t.Fatal("没有可复核的第二条机器问题")
	}
	var originalProfile string
	if err := db.QueryRow(t.Context(), `SELECT check_profile FROM filing_prechecks
		WHERE filing_id=$1 AND id=$2`, own, job.ID).Scan(&originalProfile); err != nil {
		t.Fatalf("读取批次档案指纹：%v", err)
	}
	if _, err := db.Exec(t.Context(), `UPDATE filing_prechecks SET check_profile='frozen-profile'
		WHERE filing_id=$1 AND id=$2`, own, job.ID); err != nil {
		t.Fatalf("模拟规则版本变化：%v", err)
	}
	frozen := map[string]any{"materialRevision": page.MaterialRevision, "expectedVersion": 0,
		"decision": "dismissed", "remark": "冻结批次复核"}
	hit(county, "PUT", path+"/"+frozenIssue+"/review", frozen, 200)
	if _, err := db.Exec(t.Context(), `UPDATE filing_prechecks SET check_profile=$3
		WHERE filing_id=$1 AND id=$2`, own, job.ID, originalProfile); err != nil {
		t.Fatalf("恢复批次档案指纹：%v", err)
	}
	manual := map[string]any{"materialRevision": page.MaterialRevision, "ruleId": "carried_data",
		"attachmentId": attachmentID, "location": "第 2 段", "message": "人工补录的数据口径异常"}
	hit(county, "POST", path, manual, 201)
	hit(county, "POST", base, nil, 202)
	history := hit(county, "GET", path, nil, 200).Body.String()
	if !strings.Contains(history, "人工补录的数据口径异常") || !strings.Contains(history, "逐条核实原件") ||
		!strings.Contains(history, "再次核实信用代码") || strings.Count(history, "91330000000000000B") != 1 {
		t.Fatalf("批次归档后须继续保留已有复核及唯一归并卡片：%s", history)
	}
	hit(county, "PUT", path+"/"+issue+"/review", decision, 409)
}

// assertConsolidatedFilingIssueReview 用途 验证已有意见的历史重复卡片读取和保存使用同一问题内容。
// 参数 t、db、hit、county 为测试、隔离数据库、路由和会话，filing、job、reviewer 为批次归属。
// 返回值 无。
func assertConsolidatedFilingIssueReview(t *testing.T, db *pgxpool.Pool, hit requestAccess,
	county *http.Cookie, filing, job, reviewer string,
) {
	t.Helper()
	local, summary := stageLegacyFilingCreditIssues(t, db, filing, job, reviewer)
	path := "/api/v1/filings/" + filing + "/prechecks/" + job + "/issues"
	type reviewedIssue struct {
		filingaudit.Issue
		Review struct {
			Version int64
			Remark  string
		}
	}
	var page struct {
		MaterialRevision int64
		Items            []reviewedIssue
	}
	if err := json.Unmarshal(hit(county, "GET", path, nil, 200).Body.Bytes(), &page); err != nil {
		t.Fatal(err)
	}
	var creditIssues []reviewedIssue
	for _, item := range page.Items {
		if strings.Contains(item.Message, "91330000000000000A") {
			creditIssues = append(creditIssues, item)
		}
	}
	if len(creditIssues) != 1 || creditIssues[0].ID != summary.ID || creditIssues[0].Field != local.Field ||
		len(creditIssues[0].Evidence) != 1 || creditIssues[0].Evidence[0].Location != "第 77 段" ||
		creditIssues[0].Review.Remark != "旧卡片原有意见" ||
		!strings.Contains(creditIssues[0].Message, "更正") {
		t.Fatalf("旧批次应仅返回一张继承已有意见的归并卡片：%+v", creditIssues)
	}
	decision := map[string]any{"materialRevision": page.MaterialRevision, "expectedVersion": 1,
		"decision": "confirmed", "remark": "再次核实信用代码"}
	result := hit(county, "PUT", path+"/"+summary.ID+"/review", decision, 200)
	var updated reviewedIssue
	if err := json.Unmarshal(result.Body.Bytes(), &updated); err != nil || updated.Review.Version != 2 ||
		updated.Message != creditIssues[0].Message || updated.Field != local.Field {
		t.Fatalf("复核应更新旧意见并保留归并卡片内容：%s，%v", result.Body.String(), err)
	}
	decision["expectedVersion"] = 0
	hit(county, "PUT", path+"/"+local.ID+"/review", decision, 409)
}

// stageLegacyFilingCreditIssues 用途 在隔离批次中构造部署前保存的重复发现和已有审阅意见。
// 参数 t、db 为测试及隔离数据库，filing、job、reviewer 为批次归属。
// 返回值 原结构化发现及已经复核的摘要发现。
func stageLegacyFilingCreditIssues(t *testing.T, db *pgxpool.Pool, filing, job, reviewer string) (filingaudit.Issue, filingaudit.Issue) {
	t.Helper()
	ref := filingaudit.Evidence{AttachmentID: "9f34e8b2-8847-4e4d-be93-04c1397687e0", ScopeID: "filing_form",
		FileName: "历史合成备案表.docx", Location: "第 77 段", Quote: "91330000000000000A"}
	local := filingaudit.IdentifyIssue(filingaudit.Issue{RuleID: filingaudit.UnitInformationRuleID,
		Kind: "defect", Status: "confirmed", Source: "local_rules", Field: "filing_unit_credit_code",
		Place: "表一 02 统一社会信用代码与名录", Evidence: []filingaudit.Evidence{ref},
		Message: "统一社会信用代码与名录不一致（备案表实填 91330000000000000A，名录 91330000000000000B）"})
	label := ref
	label.Location, label.Quote = "第 76 段", "单位统一社会信用代码"
	summary := filingaudit.IdentifyIssue(filingaudit.Issue{RuleID: filingaudit.UnitInformationRuleID,
		Kind: "defect", Status: "confirmed", Source: "summary", Evidence: []filingaudit.Evidence{label, ref},
		Message: "备案表统一社会信用代码 91330000000000000A 与名录的 91330000000000000B 不一致。"})
	if _, err := db.Exec(t.Context(), `UPDATE filing_prechecks SET audit_issues=audit_issues || $2::jsonb WHERE id=$1`,
		job, []filingaudit.Issue{local, summary}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(t.Context(), `INSERT INTO filing_precheck_issue_reviews
		(filing_id,job_id,issue_id,material_revision,version,decision,remark,reviewer_id,reviewer_name)
		SELECT filing_id,id,$3,revision,1,'confirmed','旧卡片原有意见',$4,'测试监管员'
		FROM filing_prechecks WHERE filing_id=$1 AND id=$2`, filing, job, summary.ID, reviewer); err != nil {
		t.Fatal(err)
	}
	return local, summary
}
