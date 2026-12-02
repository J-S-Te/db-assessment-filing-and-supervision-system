package cases

import (
	"bytes"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"grade-business/internal/filingpolicy"
)

type filingSubmissionTestPart struct {
	field   string
	name    string
	content string
}

// TestFilingPairRequestShape 用途 验证两端双件请求拒绝缺件、重复和多余内容。
// 参数 t 为无需数据库的 HTTP 路由测试上下文。
// 返回值 无。
func TestFilingPairRequestShape(t *testing.T) {
	service := &Service{}
	handler := http.NewServeMux()
	service.Register(handler)
	service.RegisterOperatorFilingRoutes(handler)
	form := filingSubmissionTestPart{"filingForm", "原件甲.pdf", testPDF}
	report := filingSubmissionTestPart{"classificationReport", "原件乙.pdf", testPDF}
	legacy := filingSubmissionTestPart{"file", "备案原件.pdf", testPDF}
	for _, test := range []struct {
		name        string
		institution bool
		extra       map[string]string
		parts       []filingSubmissionTestPart
	}{
		{"运营者缺定级报告", false, nil, []filingSubmissionTestPart{form}},
		{"运营者混用单件协议", false, nil, []filingSubmissionTestPart{form, report, legacy}},
		{"运营者重复备案表", false, nil, []filingSubmissionTestPart{form, report, form}},
		{"运营者额外字段", false, map[string]string{"organizationName": "伪造单位"}, nil},
		{"机构不接受单件协议", true, map[string]string{"organizationName": "测试单位"}, []filingSubmissionTestPart{legacy}},
		{"机构缺运营单位", true, nil, []filingSubmissionTestPart{form, report}},
		{"机构伪造测评机构", true, map[string]string{"organizationName": "测试单位", "assessmentOrg": "其他机构"}, nil},
	} {
		t.Run(test.name, func(t *testing.T) {
			path := operatorFilingsURL + "/submissions" + operatorFilingQuery("测试单位")
			if test.institution {
				path = institutionBase + "/filings/submissions" + firstSubmissionScope("隔离测评机构")
			}
			assertError(t, requestFilingPair(t, handler, path, test.extra, test.parts), 400, "invalid_input")
		})
	}
}

// TestFilingPairSubmission 用途 验证两端双件原子送审、范围绑定、旧数据隔离和精确重放。
// 参数 t 为隔离数据库、附件目录和 HTTP 路由测试上下文。
// 返回值 无。
func TestFilingPairSubmission(t *testing.T) {
	for _, portal := range []string{"operator", "institution"} {
		t.Run(portal, func(t *testing.T) {
			service, handler := operatorFilingFixture(t)
			collection, scope := operatorFilingsURL, operatorFilingQuery("测试运营单位")
			var fields map[string]string
			if portal == "institution" {
				collection, scope = institutionBase+"/filings", firstSubmissionScope("隔离测评机构")
				fields = map[string]string{"organizationName": "机构代报单位"}
			}
			path := collection + "/submissions" + scope
			form := filingSubmissionTestPart{"filingForm", "中性文件甲.pdf", testPDF}
			report := filingSubmissionTestPart{
				"classificationReport", "中性文件乙.pdf", strings.Replace(testPDF, "%%EOF", "% 乙\n%%EOF", 1),
			}
			invalid := filingSubmissionTestPart{report.field, report.name, "损坏内容"}
			assertError(t, requestFilingPair(t, handler, path, fields, []filingSubmissionTestPart{form, invalid}), 400, "attachment_type")
			assertFileCount(t, service, 0)
			assertError(t, requestJSON(handler, http.MethodGet, collection+"/"+filingPairRequestID+scope, nil), 404, "not_found")

			parts := []filingSubmissionTestPart{report, form}
			first := readResponse[mutation](t, requestFilingPair(t, handler, path, fields, parts), 201)
			replay := readResponse[mutation](t, requestFilingPair(t, handler, path, fields, parts), 201)
			if first.ID != filingPairRequestID || first != replay || first.Status != pendingInitial || first.Version != 4 {
				t.Fatalf("双件送审和重放不一致：%+v / %+v", first, replay)
			}
			assertFilingPairMaterials(t, handler, collection+"/"+first.ID, scope, form, report)
			assertFilingPairConflicts(t, handler, path, fields, form, report, portal)
			assertFileCount(t, service, 2)
			snapshot, err := service.FilingMaterials(t.Context(), first.ID)
			if err != nil || snapshot.Revision != 2 {
				t.Fatalf("两件真实原件应分别推进材料版本：%+v，%v", snapshot, err)
			}
			var eventCount int
			if err := service.db.QueryRow(t.Context(), `SELECT count(*) FROM case_review_events
				WHERE case_id=$1 AND action='submit'`, first.ID).Scan(&eventCount); err != nil || eventCount != 1 {
				t.Fatalf("同请求只应产生一条送审留痕：%d，%v", eventCount, err)
			}
		})
	}
}

// TestFilingPairHonorsConfiguredMaterials 用途 验证双件送审继续执行监管首报材料规则并整单回滚。
// 参数 t 为隔离的机构备案、数据库及附件测试上下文。
// 返回值 无。
func TestFilingPairHonorsConfiguredMaterials(t *testing.T) {
	service, handler := fixtureService(t)
	policy := map[string]any{"expectedVersion": 1, "rules": []filingpolicy.Rule{{
		Stage: filingpolicy.Initial, Kind: "filing_form", Label: "备案表须使用指定模板", FilenameContains: "指定模板",
	}}}
	readResponse[filingpolicy.Policy](t, requestJSON(handler, http.MethodPut,
		"/api/v1/filing-material-policy", policy), 200)
	scope := firstSubmissionScope("隔离测评机构")
	collection := institutionBase + "/filings"
	path := collection + "/submissions" + scope
	fields := map[string]string{"organizationName": "机构代报测试单位"}
	parts := []filingSubmissionTestPart{
		{"filingForm", "原件甲.pdf", testPDF}, {"classificationReport", "原件乙.pdf", testPDF},
	}
	assertError(t, requestFilingPair(t, handler, path, fields, parts), 400, "configured_material_required")
	assertFileCount(t, service, 0)
	assertError(t, requestJSON(handler, http.MethodGet, collection+"/"+filingPairRequestID+scope, nil), 404, "not_found")
	parts[0].name = "原件甲指定模板.pdf"
	item := readResponse[mutation](t, requestFilingPair(t, handler, path, fields, parts), 201)
	if item.Status != pendingInitial || item.ID != filingPairRequestID {
		t.Fatalf("更换符合规则的原件后应成功送审：%+v", item)
	}
	assertFileCount(t, service, 2)
}

// TestFilingPairRejectsReplayOfUnsubmittedDraft 用途 验证相同主件草稿不能复用送审回执。
// 参数 t 为隔离的机构备案、数据库及附件测试上下文。
// 返回值 无。
func TestFilingPairRejectsReplayOfUnsubmittedDraft(t *testing.T) {
	service, handler := fixtureService(t)
	collection := institutionBase + "/filings"
	scope := firstSubmissionScope("隔离测评机构")
	const organization = "机构代报测试单位"
	created := readResponse[mutation](t, requestJSON(handler, http.MethodPost, collection+scope, map[string]string{
		"organizationName": organization, "systemName": "双件合成系统", "level": "2",
	}), 201)
	detail := collection + "/" + created.ID
	parts := []filingSubmissionTestPart{
		{"filingForm", "原件甲.pdf", testPDF}, {"classificationReport", "原件乙.pdf", testPDF},
	}
	readResponse[Attachment](t, materialRecoveryUpload(handler,
		detail+"/attachments"+scope, "filing_form", parts[0].name, parts[0].content, ""), 201)
	readResponse[Attachment](t, materialRecoveryUpload(handler,
		detail+"/attachments"+scope, "classification_report", parts[1].name, parts[1].content, ""), 201)
	fields := map[string]string{"organizationName": organization, "requestId": created.ID}
	assertError(t, requestFilingPair(t, handler, collection+"/submissions"+scope, fields, parts), 409, "conflict")
	current := readResponse[recordDetail](t, requestJSON(handler, http.MethodGet, detail+scope, nil), 200)
	if current.Status != draft || current.Version != 3 {
		t.Fatalf("草稿保持可编辑且仅两次上传推进版本：%s/%d", current.Status, current.Version)
	}
	assertFileCount(t, service, 2)
}

// TestFilingPairReplaysAfterSupportingUpload 用途 验证退回后补传辅助材料不妨碍原双件迟到重放。
// 参数 t 为隔离的机构备案、数据库及附件测试上下文。
// 返回值 无。
func TestFilingPairReplaysAfterSupportingUpload(t *testing.T) {
	service, handler := fixtureService(t)
	collection := institutionBase + "/filings"
	scope := firstSubmissionScope("隔离测评机构")
	fields := map[string]string{"organizationName": "机构代报测试单位"}
	parts := []filingSubmissionTestPart{
		{"filingForm", "原件甲.pdf", testPDF}, {"classificationReport", "原件乙.pdf", testPDF},
	}
	path := collection + "/submissions" + scope
	first := readResponse[mutation](t, requestFilingPair(t, handler, path, fields, parts), 201)
	correcting := readResponse[mutation](t,
		reviewRequest(handler, filingsURL+"/"+first.ID, returnForFix, "请补充辅助材料", first.Version), 200)
	readResponse[Attachment](t, materialRecoveryUpload(handler,
		collection+"/"+first.ID+"/attachments"+scope, "supporting", "新补充件.pdf", testPDF, ""), 201)

	replayed := readResponse[mutation](t, requestFilingPair(t, handler, path, fields, parts), 201)
	if replayed.ID != first.ID || replayed.Status != returned || replayed.Version != correcting.Version+1 {
		t.Fatalf("迟到重放应继续返回原办件当前状态：%+v", replayed)
	}
	assertFileCount(t, service, 3)
}

const filingPairRequestID = "30c32eb2-ab8b-4230-8900-c345294b43ba"

// requestFilingPair 用途 通过 HTTP 发送真实 multipart 表单，保留重复文件字段供测试。
// 参数 t、handler、path、extra、parts 为测试、路由、请求地址、额外字段及文件流。
// 返回值 完整 HTTP 响应。
func requestFilingPair(t *testing.T, handler http.Handler, path string, extra map[string]string,
	parts []filingSubmissionTestPart,
) *httptest.ResponseRecorder {
	t.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	values := map[string]string{"systemName": "双件合成系统", "level": "2", "requestId": filingPairRequestID}
	for key, value := range extra {
		values[key] = value
	}
	for key, value := range values {
		if err := writer.WriteField(key, value); err != nil {
			t.Fatal(err)
		}
	}
	for _, part := range parts {
		file, err := writer.CreateFormFile(part.field, part.name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := file.Write([]byte(part.content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, path, &body)
	request.Header.Set("Content-Type", writer.FormDataContentType())
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	return response
}

// assertFilingPairMaterials 用途 从业务 API 核对两件真实原件和类别。
// 参数 t、handler、path、scope、form、report 为测试、路由、详情地址、组织范围及预期原件。
// 返回值 无。
func assertFilingPairMaterials(t *testing.T, handler http.Handler, path, scope string,
	form, report filingSubmissionTestPart,
) {
	t.Helper()
	attachmentsURL := path + "/attachments"
	snapshot := readResponse[MaterialSnapshot](t, requestJSON(handler, http.MethodGet, attachmentsURL+scope, nil), 200)
	if len(snapshot.Attachments) != 2 {
		t.Fatalf("预期双件：%+v", snapshot)
	}
	want := map[string]filingSubmissionTestPart{"filing_form": form, "classification_report": report}
	for _, item := range snapshot.Attachments {
		expected, ok := want[item.Kind]
		response := requestJSON(handler, http.MethodGet, attachmentsURL+"/"+item.ID+scope, nil)
		if !ok || item.FileName != expected.name || response.Code != 200 || response.Body.String() != expected.content {
			t.Fatalf("业务类别或原件不正确：%+v，HTTP %d", item, response.Code)
		}
		delete(want, item.Kind)
	}
}

// assertFilingPairConflicts 用途 验证更换同名文件内容和跨角色、机构重放均不能复用请求。
// 参数 t、handler、path、fields、form、report、portal 为测试、路由、本次地址、表单、原件和角色。
// 返回值 无。
func assertFilingPairConflicts(t *testing.T, handler http.Handler, path string, fields map[string]string,
	form, report filingSubmissionTestPart, portal string,
) {
	t.Helper()
	changed := report
	changed.content = testPDF
	assertError(t, requestFilingPair(t, handler, path, fields, []filingSubmissionTestPart{form, changed}), 409, "conflict")
	const operator = operatorFilingsURL + "/submissions"
	const institution = institutionBase + "/filings/submissions"
	paths := map[string]map[string]string{
		operator + operatorFilingQuery("其他运营单位"):   nil,
		institution + firstSubmissionScope("其他机构"): {"organizationName": "机构代报单位"},
	}
	if portal == "operator" {
		paths[institution+firstSubmissionScope("隔离测评机构")] = map[string]string{"organizationName": "测试运营单位"}
	} else {
		paths[operator+operatorFilingQuery("机构代报单位")] = nil
	}
	for candidate, values := range paths {
		assertError(t, requestFilingPair(t, handler, candidate, values, []filingSubmissionTestPart{form, report}), 409, "conflict")
	}
}

// assertFileCount 用途 核对隔离附件目录不存在失败或重放生成的多余文件。
// 参数 t、service、expected 为测试、共享附件配置及应持久化的文件数。
// 返回值 无。
func assertFileCount(t *testing.T, service *Service, expected int) {
	t.Helper()
	entries, err := os.ReadDir(service.attachmentDir)
	if err != nil || len(entries) != expected {
		t.Fatalf("附件目录内容数量错误：%d，预期 %d，错误 %v", len(entries), expected, err)
	}
}
