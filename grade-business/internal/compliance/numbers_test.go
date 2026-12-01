package compliance

import (
	"bytes"
	"crypto/rand"
	"crypto/rsa"
	"net/http"
	"strings"
	"testing"

	"grade-business/internal/privacy"
)

// TestComplianceUsesProtectedEvidence 验证候选查找、登记和重复请求能读取受保护的提取证据。
// 参数 t 为启用测试密钥的隔离数据库和路由上下文。
// 返回值 无。
func TestComplianceUsesProtectedEvidence(t *testing.T) {
	pool, handler := complianceFixture(t)
	source := seedComplianceSources(t, pool)
	private, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	protector, err := privacy.NewProtector(private, bytes.Repeat([]byte{16}, 32))
	if err != nil {
		t.Fatal(err)
	}
	ctx := privacy.WithProtector(t.Context(), protector)
	router := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		handler.ServeHTTP(w, r.WithContext(privacy.WithProtector(r.Context(), protector)))
	})
	const original = "联系电话 13800138000，依据《固定条款》"
	const corrected = "核对证件 11010519491231002X，仍采用《固定条款》"
	dbOriginal, err := privacy.SealText(ctx, "report_extractions.fields.original", original)
	if err != nil {
		t.Fatal(err)
	}
	dbValue, err := privacy.SealText(ctx, "report_extractions.fields.value", corrected)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE report_extractions SET fields=jsonb_set(
		jsonb_set(fields,'{0,original}',to_jsonb($1::text)),'{0,value}',to_jsonb($2::text))
		WHERE attachment_id=$3`, dbOriginal, dbValue, source.attachmentID); err != nil {
		t.Fatal(err)
	}
	path := "/api/v1/reports/" + source.reportID + "/compliance"
	query := "/candidates?attachmentId=" + source.attachmentID + "&extractionVersion=2&fieldKey=risk"
	page := complianceRequest[candidatePageFixture](t, router, http.MethodGet, path+query, nil, 200)
	if len(page.Items) != 1 || !page.Items[0].InOriginal || !page.Items[0].InCorrected {
		t.Fatal("合规候选未读取原文和校对值中的引用")
	}
	record := assertProtectedRecord(t, router, path, source, original, corrected)
	var snapshot string
	if err := pool.QueryRow(ctx, `SELECT field::text FROM report_compliance_records WHERE id=$1`, record.ID).
		Scan(&snapshot); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(snapshot, "13800138000") || strings.Contains(snapshot, "11010519491231002X") {
		t.Fatal("合规快照重新写入了号码明文")
	}
}

// assertProtectedRecord 核对登记、幂等重放和历史列表都能恢复同一份公开证据。
// 参数 t 为测试上下文，router、path 和 source 为当前报告接口，original 和 corrected 为原文与校对值。
// 返回值 已保存记录，用于在隔离库中验证落盘证据。
func assertProtectedRecord(t *testing.T, router http.Handler, path string, source complianceSource,
	original, corrected string,
) auditFixture {
	t.Helper()
	input := map[string]any{"requestId": "d2be4fde-9d58-44ef-aa31-1db5cb799082",
		"expectedReportVersion": 3, "attachmentId": source.attachmentID, "extractionVersion": 2,
		"fieldKey": "risk", "knowledgeId": source.knowledgeID, "knowledgeVersion": 1,
		"decision": "needs_remediation", "comment": "核对证据引用。"}
	result := complianceRequest[auditFixture](t, router, http.MethodPost, path, input, 201)
	if result.ID == "" || result.Field.Original != original || result.Field.Value != corrected || result.Field.Start != 4 {
		t.Fatal("合规登记未恢复完整原文和已校对证据")
	}
	replayed := complianceRequest[auditFixture](t, router, http.MethodPost, path, input, 201)
	page := complianceRequest[struct{ Items []auditFixture }](t, router, http.MethodGet, path, nil, 200)
	if replayed != result || len(page.Items) != 1 || page.Items[0] != result {
		t.Fatal("合规登记重放或历史列表未恢复相同证据")
	}
	return result
}
