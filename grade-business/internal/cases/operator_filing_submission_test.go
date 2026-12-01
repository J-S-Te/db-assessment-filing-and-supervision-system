package cases

import (
	"bytes"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
)

// TestOperatorFilingDirectSubmission 用途 验证单份文档可直接送审、下载和幂等重试。
// 参数 t 为隔离数据库和临时附件目录的测试上下文。
// 返回值 无。
func TestOperatorFilingDirectSubmission(t *testing.T) {
	service, handler := operatorFilingFixture(t)
	own := operatorFilingQuery("本地备案单位")
	path := operatorFilingsURL + "/submissions" + own
	const id = "09abc5c5-d7af-4bf4-8ea9-708fbccb0640"
	const appName = "直接上传备案系统"

	assertError(t, postOperatorFilingDocument(t, handler, path, id, appName, "", testPDF), 400, "invalid_input")
	assertError(t, postOperatorFilingDocument(t, handler, path, id, appName, "2", "损坏的文件"), 400, "attachment_type")
	assertError(t, requestJSON(handler, "GET", operatorFilingsURL+"/"+id+own, nil), 404, "not_found")
	item := readResponse[mutation](t, postOperatorFilingDocument(t, handler, path, id, appName, "2", testPDF), 201)
	retried := readResponse[mutation](t, postOperatorFilingDocument(t, handler, path, id, appName, "2", testPDF), 201)
	if item.ID != id || item.Status != pendingInitial || item != retried {
		t.Fatalf("提交和重试结果不一致：%+v / %+v", item, retried)
	}
	assertError(t, postOperatorFilingDocument(t, handler, path, id, appName+"改名", "2", testPDF), 409, "conflict")

	operatorPath := operatorFilingsURL + "/" + item.ID
	detail := readResponse[recordDetail](t, requestJSON(handler, "GET", operatorPath+own, nil), 200)
	page := readResponse[MaterialSnapshot](t, requestJSON(handler, "GET", operatorPath+"/attachments"+own, nil), 200)
	if !slices.Equal(detail.RequiredMaterials, []string{"filing_document"}) ||
		!slices.Equal(page.RequiredMaterials, detail.RequiredMaterials) || len(page.Attachments) != 1 ||
		detail.ReceiptAvailable == nil || !*detail.ReceiptAvailable || detail.AssessmentOrg != "" {
		t.Fatalf("备案所需材料或送审回执不正确：%+v / %+v", detail, page)
	}
	admin := filingsURL + "/" + item.ID
	bindRegulatorFixtureUnit(t, service, item.ID)
	regulator, _ := regulatorFilingSession(t, service, handler.(*http.ServeMux))
	attachment := requestJSON(regulator, "GET", admin+"/attachments/"+page.Attachments[0].ID, nil)
	if attachment.Code != 200 || attachment.Body.String() != testPDF {
		t.Fatalf("监管端应能下载原件，HTTP %d", attachment.Code)
	}
	returnedItem := readResponse[mutation](t,
		reviewRequest(regulator, admin, returnForFix, "请更新备案文档", item.Version), 200)
	replacement := postMaterialAt(t, handler, operatorPath+"/attachments"+own, "filing_document")
	if replacement.ID == page.Attachments[0].ID {
		t.Fatal("补正上传必须登记新的备案文档")
	}
	resubmitted := readResponse[mutation](t,
		requestJSON(handler, "POST", operatorPath+"/submit"+own, versionInput{returnedItem.Version + 1}), 200)
	initial := readResponse[mutation](t, reviewRequest(regulator, admin, approve, "", resubmitted.Version), 200)
	setFilingNumberIndustry(t, service.db, item.ID, "其他")
	final := readResponse[mutation](t, requestJSON(regulator, "POST", admin+"/review-actions", reviewInput{
		versionInput: versionInput{initial.Version}, Decision: approve,
	}), 200)
	if final.Status != approved {
		t.Fatalf("单份文档应能完成终审：%+v", final)
	}
}

// postOperatorFilingDocument 用途 构造运营者直传备案的原始 multipart 请求。
// 参数 t、handler、path、id、system、level、content 为测试上下文、路由、请求地址、重试标识、系统名、拟定级和文件内容。
// 返回值 实际 HTTP 办理响应。
func postOperatorFilingDocument(t *testing.T, handler http.Handler, path, id, system, level, content string) *httptest.ResponseRecorder {
	t.Helper()
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	for key, value := range map[string]string{"requestId": id, "systemName": system, "level": level} {
		if err := form.WriteField(key, value); err != nil {
			t.Fatal(err)
		}
	}
	part, err := form.CreateFormFile("file", "备案材料.pdf")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write([]byte(content)); err != nil {
		t.Fatal(err)
	}
	if err := form.Close(); err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, path, &body)
	request.Header.Set("Content-Type", form.FormDataContentType())
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	return response
}
