package reporthistory

import (
	"bytes"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"net/http"
	"slices"
	"testing"

	"grade-business/internal/privacy"
)

// TestComparisonRestoresProtectedEvidence 验证归档对比以已授权读取的真实文本判断两期证据相同。
// 参数 t 为启用测试密钥的隔离数据库和路由上下文。
// 返回值 无。
func TestComparisonRestoresProtectedEvidence(t *testing.T) {
	pool, handler := historyFixture(t)
	private, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	protector, err := privacy.NewProtector(private, bytes.Repeat([]byte{17}, 32))
	if err != nil {
		t.Fatal(err)
	}
	ctx := privacy.WithProtector(t.Context(), protector)
	router := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		handler.ServeHTTP(w, r.WithContext(privacy.WithProtector(r.Context(), protector)))
	})
	const common = "联系电话 13800138000"
	original, err := privacy.SealText(ctx, "report_extractions.fields.original", common)
	if err != nil {
		t.Fatal(err)
	}
	value, err := privacy.SealText(ctx, "report_extractions.fields.value", common)
	if err != nil {
		t.Fatal(err)
	}
	filing := insertHistoryFiling(t, pool, "BA-个人号码对比")
	older := insertHistoryReport(t, pool, filing, "BG-前期", "approved", "high", "2026-05-01")
	newer := insertHistoryReport(t, pool, filing, "BG-后期", "approved", "high", "2026-05-02")
	oldFile := insertHistoryFile(t, pool, older, "前期报告.docx", "report_file", "2026-05-01")
	newFile := insertHistoryFile(t, pool, newer, "后期报告.docx", "report_file", "2026-05-02")
	addHistoryExtraction(t, pool, oldFile, comparisonFields(t, storedField{
		Key: "findings", Original: original, Start: 4, End: 4,
	}), true)
	addHistoryExtraction(t, pool, newFile, comparisonFields(t, storedField{
		Key: "findings", Original: "待校对", Value: &value, Start: 5, End: 5,
	}), true)
	path := "/api/v1/reports/" + newer + historyComparisonPath + "?from=" + older + "&to=" + newer
	result := readHistoryTest[comparison](t, router, path, http.StatusOK)
	for _, field := range result.Fields {
		if field.Key == "findings" && field.State == stateSame && field.From != nil && field.To != nil &&
			field.From.Value == common && field.To.Value == common && field.From.Start == 4 && field.To.Start == 5 &&
			result.Findings != nil && slices.Equal(result.Findings.Common, []string{common}) {
			return
		}
	}
	t.Fatal("归档对比未将同一号码的原文和校对值识别为相同证据")
}

// comparisonFields 将一项归档证据转换为数据库列接受的提取数组。
// 参数 t 为测试上下文，field 为包含原文或校对值的记录。
// 返回值 提取字段 JSON 数组。
func comparisonFields(t *testing.T, field storedField) string {
	t.Helper()
	fields, err := json.Marshal([]storedField{field})
	if err != nil {
		t.Fatal(err)
	}
	return string(fields)
}
