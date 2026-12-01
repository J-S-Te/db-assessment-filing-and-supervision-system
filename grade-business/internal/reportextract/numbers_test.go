package reportextract

import (
	"bytes"
	"crypto/rand"
	"crypto/rsa"
	"net/http"
	"strings"
	"testing"

	"grade-business/internal/privacy"
)

// TestExtractionProtectsStoredNumbers 验证提取和校对保护数据库中的个人号码并保留授权者可读证据。
// 参数 t 为启用测试密钥的隔离数据库和路由上下文。
// 返回值 无。
func TestExtractionProtectsStoredNumbers(t *testing.T) {
	pool, handler, service := extractionTestService(t)
	private, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	protector, err := privacy.NewProtector(private, bytes.Repeat([]byte{15}, 32))
	if err != nil {
		t.Fatal(err)
	}
	ctx := privacy.WithProtector(t.Context(), protector)
	if err := privacy.EncryptStoredNumbers(ctx, pool, protector); err != nil {
		t.Fatal(err)
	}
	router := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		handler.ServeHTTP(w, r.WithContext(privacy.WithProtector(r.Context(), protector)))
	})
	report, other := pdfTestReportPaths(t, pool)
	const phone = "联系电话 13800138000"
	const identity = "核对证件 11010519491231002X"
	source := docx(t, `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>`+
		`<w:p><w:r><w:t>漏洞详情：`+phone+`</w:t></w:r></w:p>`+
		`<w:p><w:r><w:t>风险等级：中风险</w:t></w:r></w:p></w:body></w:document>`)
	suffix := uploadExtractionSource(t, router, report, "report_file", "protected.docx", source)
	path, attachment := report+suffix, strings.Split(suffix, "/")[2]
	pdfRequest(t, router, http.MethodPost, path, nil, http.StatusAccepted)
	if err := service.runOne(ctx); err != nil {
		t.Fatal(err)
	}
	var saved string
	if err := pool.QueryRow(ctx, `SELECT fields::text FROM report_extractions WHERE attachment_id=$1`, attachment).
		Scan(&saved); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(saved, "13800138000") || !strings.Contains(saved, "中风险") {
		t.Fatal("提取初稿未按字段保护个人号码和普通文本")
	}
	draft := pdfRequest(t, router, http.MethodGet, path, nil, http.StatusOK)
	assertEvidence(t, draft, pdfEvidence{Key: "findings", Original: phone, Start: 1, End: 1}, 1)
	pdfRequest(t, router, http.MethodGet, other+suffix, nil, http.StatusNotFound)
	assertProtectedCorrection(t, router, path, phone, identity)
	var fields, change string
	if err := pool.QueryRow(ctx, `SELECT e.fields::text,r.changes#>>'{0,value}' FROM report_extractions e
		JOIN report_extraction_reviews r ON r.attachment_id=e.attachment_id AND r.version=e.version
		WHERE e.attachment_id=$1`, attachment).Scan(&fields, &change); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(fields, "13800138000") || strings.Contains(fields, "11010519491231002X") ||
		strings.Contains(change, "11010519491231002X") {
		t.Fatal("数据库校对结果或修改记录包含个人号码明文")
	}
	storedChange, err := privacy.OpenText(ctx, "report_extraction_reviews.changes.value", change)
	if err != nil || storedChange != identity {
		t.Fatal("未能从审计变更的独立字段域恢复原始校对内容")
	}
	reset := strings.NewReader(`{"expectedVersion":2,"changes":[{"key":"findings","value":"` + phone + `"}]}`)
	response := pdfRequest(t, router, http.MethodPatch, path, reset, http.StatusOK)
	assertEvidence(t, response, pdfEvidence{Key: "findings", Original: phone, Start: 1, End: 1}, 3)
}

// assertProtectedCorrection 核对校对接口即时返回、重复提取和读接口保持公开的文本和定位。
// 参数 t 为测试上下文，router 和 path 为实际接口，original 和 value 为两种公开号码片段。
// 返回值 无。
func assertProtectedCorrection(t *testing.T, router http.Handler, path, original, value string) {
	t.Helper()
	correction := strings.NewReader(`{"expectedVersion":1,"changes":[{"key":"findings","value":"` + value + `"}]}`)
	reviewed := pdfRequest(t, router, http.MethodPatch, path, correction, http.StatusOK)
	assertEvidence(t, reviewed, pdfEvidence{
		Key: "findings", Original: original, Value: value, Start: 1, End: 1,
	}, 2)
	for _, method := range []string{http.MethodGet, http.MethodPost} {
		if current := pdfRequest(t, router, method, path, nil, http.StatusOK); !bytes.Equal(reviewed, current) {
			t.Fatal("校对结果的实时响应与已保存证据不一致")
		}
	}
}
