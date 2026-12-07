package precheck

import (
	"context"
	"testing"

	"grade-business/internal/filingaudit"
)

// TestRequiredFieldCoverageReadback 用途 验证缺栏位的模型批次保存独立字段状态，刷新后仍可复查。
// 参数 t 为隔离 PostgreSQL 与本地替代模型的测试上下文。
// 返回值 无。若字段记录未入库、失去原件定位或被模型通过掩盖则失败。
func TestRequiredFieldCoverageReadback(t *testing.T) {
	pool := isolatedPool(t)
	var filing string
	err := pool.QueryRow(t.Context(), `INSERT INTO business_cases
		(kind,number,system_name,organization_name,assessment_org,level)
		VALUES('filing','FIELD-COVERAGE-01','测试系统','合成单位甲','测试机构','2') RETURNING id::text`).Scan(&filing)
	if err != nil {
		t.Fatal(err)
	}
	doc := filingaudit.Document{AttachmentID: filing, Kind: "filing_form", FileName: "合成备案表.docx",
		Lines: []filingaudit.Line{
			{Location: "第 1 段", Text: "单位名称：合成单位甲"},
		}}
	unit := filingaudit.Unit{Name: "合成单位甲", Code: "91330000000000000A"}
	report := filingaudit.Document{AttachmentID: filing, Kind: "classification_report",
		ScopeID: "classification_report", FileName: "合成定级报告.docx",
		Lines: []filingaudit.Line{{Location: "第 1 段", Text: "合成定级报告"}}}
	materials := []Material{
		{ID: doc.AttachmentID, Kind: doc.Kind, FileName: doc.FileName},
		{ID: report.AttachmentID, Kind: report.Kind, FileName: report.FileName},
	}
	service := New(pool, func(context.Context, string) (Snapshot, error) {
		return Snapshot{Revision: 1, Materials: materials}, nil
	}, func(context.Context, string, []Material) ([]filingaudit.Document, filingaudit.Unit, error) {
		return []filingaudit.Document{doc, report}, unit, nil
	})
	service.WithUnitSource(func(context.Context, string) (filingaudit.Unit, error) { return unit, nil })
	var checks []filingaudit.Result
	for _, rule := range filingaudit.Rules() {
		checks = append(checks, filingaudit.Result{RuleID: rule.ID, Status: "pass", Message: "已核验",
			Evidence: []filingaudit.Evidence{{AttachmentID: filing, FileName: doc.FileName,
				Location: "第 1 段", Quote: "合成单位甲"}}})
	}
	service.WithAssessor(&passingReview{checks: checks})
	started, err := startAuthorized(t, service, filing)
	if err != nil {
		t.Fatal(err)
	}
	if err := service.runOne(t.Context(), filing); err != nil {
		t.Fatal(err)
	}
	job, err := service.Get(t.Context(), filing, started.ID)
	if err != nil || job.Status != "succeeded" || job.Coverage == nil || job.Coverage.Status != "partial" {
		t.Fatalf("应读回成功办结且字段仍有缺口的批次：%+v，%v", job, err)
	}
	assertRequiredFieldReceipts(t, job)
}

// assertRequiredFieldReceipts 用途 核对独立字段范围、真实原件锚点和人工复核建议。
// 参数 t、job 为测试上下文和从数据库读回的批次。
// 返回值 无。已核字段和缺栏未分别发布时失败。
func assertRequiredFieldReceipts(t *testing.T, job Job) {
	t.Helper()
	receipts := make(map[string]filingaudit.AuditSubcheck)
	for _, item := range job.Coverage.Subchecks {
		receipts[item.Key] = item
	}
	name, credit := receipts["filing_unit_name"], receipts["filing_unit_credit_code"]
	if name.Status != "checked" || name.ScopeKey == "" || len(name.Evidence) != 1 ||
		name.Evidence[0].WordAnchor.Paragraph != 1 ||
		credit.Status != "insufficient_evidence" || name.ScopeKey != credit.ScopeKey {
		t.Fatalf("名录名称证据与缺少信用代码应分别记录：%+v", receipts)
	}
	if rec := recommendReview(job); rec == nil || rec.Action != "manual_review" {
		t.Fatalf("字段缺口应保留为人工复核建议：%+v", rec)
	}
}
