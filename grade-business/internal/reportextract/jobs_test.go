package reportextract

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"grade-business/internal/cases"
)

// TestExtractionWorkerLoadsSubmittedDOCX 验证新工作循环读取旧进程提交的真实 DOCX。
// 参数 t 为提供隔离数据库和附件目录的测试上下文。
// 返回值 无。
func TestExtractionWorkerLoadsSubmittedDOCX(t *testing.T) {
	pool, handler, original := extractionTestService(t)
	report, _ := pdfTestReportPaths(t, pool)
	file := docx(t, `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">
	<w:body><w:p><w:r><w:t>风险等级：中风险</w:t></w:r></w:p></w:body></w:document>`)
	path := report + uploadExtractionSource(t, handler, report, "report_file", "report.docx", file)
	pdfRequest(t, handler, http.MethodPost, path, nil, http.StatusAccepted)
	worker := New(pool, original.cases, "报告提取测试席位")
	ctx, cancel := context.WithCancel(t.Context())
	wait := make(chan struct{})
	go func() {
		defer close(wait)
		worker.Run(ctx)
	}()
	defer func() { cancel(); <-wait }()
	assertEvidence(t, waitForExtraction(t, handler, path), pdfEvidence{
		Key: "risk", Original: "中风险", Start: 1, End: 1,
	}, 1)
}

// waitForExtraction 等待真实后台任务完成并返回兼容的提取结果。
// 参数 t 为测试上下文，handler 为报告路由，path 为当前报告附件的提取地址。
// 返回值 提取结果响应体。
func waitForExtraction(t *testing.T, handler http.Handler, path string) []byte {
	t.Helper()
	deadline := time.After(5 * time.Second)
	tick := time.NewTicker(50 * time.Millisecond)
	defer tick.Stop()
	for {
		status := pdfRequest(t, handler, http.MethodGet, path+"/job", nil, http.StatusOK)
		var state struct{ Status string }
		if err := json.Unmarshal(status, &state); err != nil || state.Status == "failed" {
			t.Fatalf("DOCX worker failed: %s (%v)", status, err)
		}
		if state.Status == "succeeded" {
			return pdfRequest(t, handler, http.MethodGet, path, nil, http.StatusOK)
		}
		select {
		case <-deadline:
			t.Fatalf("DOCX worker is still processing: %s", status)
		case <-tick.C:
		}
	}
}

// TestExtractionReclaimRejectsObsoleteWrites 验证旧领取者不能覆盖新领取者的工作。
// 参数 t 为使用隔离数据库的测试上下文。
// 返回值 无。
func TestExtractionReclaimRejectsObsoleteWrites(t *testing.T) {
	pool, handler, service := extractionTestService(t)
	report, _ := pdfTestReportPaths(t, pool)
	path := report + uploadPDF(t, handler, report, "report_file", "text.pdf")
	pdfRequest(t, handler, http.MethodPost, path, nil, http.StatusAccepted)
	first := mustClaim(t, service)
	if claim, err := service.claimJob(t.Context()); err != nil || claim.token != "" {
		t.Fatalf("a live lease can be claimed again: %+v (%v)", claim, err)
	}
	expireExtractionClaim(t, service, first)
	second := mustClaim(t, service)
	if first.token == second.token || first.attachment != second.attachment {
		t.Fatalf("reclaimed different work or reused token: %+v / %+v", first, second)
	}
	old := []field{{Key: "risk", Original: "旧执行结果", Start: 1, End: 1}}
	if err := service.completeJob(t.Context(), first, old); err != nil {
		t.Fatal(err)
	}
	if err := service.failJob(t.Context(), first, jobFailure{"obsolete", "旧任务"}); err != nil {
		t.Fatal(err)
	}
	pdfRequest(t, handler, http.MethodGet, path, nil, http.StatusNotFound)
	extractionStatus(t, handler, path, "running")
	current := []field{{Key: "risk", Original: "中风险", Start: 1, End: 1}}
	if err := service.completeJob(t.Context(), second, current); err != nil {
		t.Fatal(err)
	}
	extractionStatus(t, handler, path, "succeeded")
	assertEvidence(t, pdfRequest(t, handler, http.MethodGet, path, nil, http.StatusOK), pdfEvidence{
		Key: "risk", Original: "中风险", Start: 1, End: 1,
	}, 1)
}

// TestExtractionExhaustedLeaseCanBeRetried 验证多次中断后明确失败且能重新排队。
// 参数 t 为使用隔离数据库的测试上下文。
// 返回值 无。
func TestExtractionExhaustedLeaseCanBeRetried(t *testing.T) {
	pool, handler, service := extractionTestService(t)
	report, _ := pdfTestReportPaths(t, pool)
	path := report + uploadPDF(t, handler, report, "report_file", "text.pdf")
	pdfRequest(t, handler, http.MethodPost, path, nil, http.StatusAccepted)
	for range 3 {
		expireExtractionClaim(t, service, mustClaim(t, service))
	}
	if claim, err := service.claimJob(t.Context()); err != nil || claim.token != "" {
		t.Fatalf("fourth claim should leave the task in failure: %+v (%v)", claim, err)
	}
	failed := extractionStatus(t, handler, path, "failed")
	if !bytes.Contains(failed, []byte(`"code":"report_extraction_interrupted"`)) {
		t.Fatalf("interruption was not persisted: %s", failed)
	}
	pdfRequest(t, handler, http.MethodPost, path, nil, http.StatusAccepted)
	extractionStatus(t, handler, path, "queued")
	claim := mustClaim(t, service)
	expireExtractionClaim(t, service, claim)
	if next := mustClaim(t, service); next.token == claim.token {
		t.Fatal("explicit retry did not reset the lease attempt budget")
	}
}

// TestExtractionDoesNotSaveAfterReportDiscarded 验证退出报告流程后不会落库新的提取证据。
// 参数 t 为使用隔离数据库的测试上下文。
// 返回值 无。
func TestExtractionDoesNotSaveAfterReportDiscarded(t *testing.T) {
	pool, handler, service := extractionTestService(t)
	report, _ := pdfTestReportPaths(t, pool)
	path := report + uploadPDF(t, handler, report, "report_file", "text.pdf")
	pdfRequest(t, handler, http.MethodPost, path, nil, http.StatusAccepted)
	claim := mustClaim(t, service)
	if _, err := pool.Exec(t.Context(), `UPDATE business_cases SET discarded_at=now() WHERE id=$1`, claim.report); err != nil {
		t.Fatal(err)
	}
	fields := []field{{Key: "risk", Original: "中风险", Start: 1, End: 1}}
	if err := service.completeJob(t.Context(), claim, fields); !errors.Is(err, cases.ErrNotFound) {
		t.Fatalf("discarded report accepted results: %v", err)
	}
	var exists bool
	if err := pool.QueryRow(t.Context(), `SELECT EXISTS(SELECT 1 FROM report_extractions WHERE attachment_id=$1)`,
		claim.attachment).Scan(&exists); err != nil || exists {
		t.Fatalf("discarded report has new extraction: %t (%v)", exists, err)
	}
	pdfRequest(t, handler, http.MethodGet, path+"/job", nil, http.StatusNotFound)
}

// TestExtractionReturnsLegacyResult 验证旧数据直接复用且不登记后台任务。
// 参数 t 为使用隔离数据库的测试上下文。
// 返回值 无。
func TestExtractionReturnsLegacyResult(t *testing.T) {
	pool, handler, _ := extractionTestService(t)
	report, _ := pdfTestReportPaths(t, pool)
	suffix := uploadPDF(t, handler, report, "report_file", "text.pdf")
	attachment := strings.Split(suffix, "/")[2]
	fields := []field{{Key: "risk", Original: "中风险", Start: 1, End: 1}}
	if _, err := pool.Exec(t.Context(), `INSERT INTO report_extractions(attachment_id,fields) VALUES($1,$2)`,
		attachment, fields); err != nil {
		t.Fatal(err)
	}
	path := report + suffix
	result := pdfRequest(t, handler, http.MethodGet, path, nil, http.StatusOK)
	if !bytes.Equal(result, pdfRequest(t, handler, http.MethodPost, path, nil, http.StatusOK)) {
		t.Fatal("submission changed the legacy extraction")
	}
	pdfRequest(t, handler, http.MethodGet, path+"/job", nil, http.StatusNotFound)
}

// mustClaim 领取测试任务并确定数据库已授予执行租约。
// 参数 t 为测试上下文，service 为真实队列执行器。
// 返回值 已领取任务。
func mustClaim(t *testing.T, service *Service) jobClaim {
	t.Helper()
	claim, err := service.claimJob(t.Context())
	if err != nil || claim.token == "" {
		t.Fatalf("expected valid extraction lease, got %+v (%v)", claim, err)
	}
	return claim
}

// expireExtractionClaim 模拟工作进程已离线且租约超时。
// 参数 t 为测试上下文，service 为真实队列执行器，claim 为要过期的领取。
// 返回值 无。
func expireExtractionClaim(t *testing.T, service *Service, claim jobClaim) {
	t.Helper()
	if _, err := service.db.Exec(t.Context(), `UPDATE report_extraction_jobs
		SET lease_until=clock_timestamp()-interval '1 second' WHERE claim_token=$1`, claim.token); err != nil {
		t.Fatal(err)
	}
}
