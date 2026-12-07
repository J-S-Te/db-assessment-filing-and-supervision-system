package precheck

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"grade-business/internal/filingaudit"
)

type incompleteWindowAssessor struct {
	assessmentStub
	result filingaudit.BatchResult
}

// AssessBatch 用途 模拟终审误判通过，同时返回真实形状的原件覆盖缺口。
// 参数 上下文、原件、名录和进度处理器由预审服务传入，合成回包不需读取这些入参。
// 返回值 本次合成批次结果及错误。
func (a *incompleteWindowAssessor) AssessBatch(context.Context, []filingaudit.Document,
	filingaudit.Unit, filingaudit.BatchProgress,
) (filingaudit.BatchResult, error) {
	return a.result, nil
}

// TestIncompleteWindowPublicationPersistsCoverage 用途 验证预审办结后读回局部漏审与既有证实缺陷。
// 参数 t 为隔离 PostgreSQL、预审服务和合成模型回包的测试上下文。
// 返回值 无。
func TestIncompleteWindowPublicationPersistsCoverage(t *testing.T) {
	pool := isolatedPool(t)
	var filing string
	err := pool.QueryRow(t.Context(), `INSERT INTO business_cases
		(kind,number,system_name,organization_name,assessment_org,level)
		VALUES('filing','WINDOW-COVERAGE','测试系统','测试单位','测试机构','2') RETURNING id::text`).Scan(&filing)
	if err != nil {
		t.Fatal(err)
	}
	doc := filingaudit.Document{AttachmentID: filing, Kind: "classification_report",
		FileName: "合订报告.docx", ScopeID: "classification_report", Lines: []filingaudit.Line{
			{Location: "第 1 段", Text: "承载业务：电子档案管理"},
			{Location: "第 2 段", Text: "新的业务范围：跨单位档案共享"},
		}}
	const rule = "business_description"
	ref := filingaudit.Evidence{AttachmentID: filing, FileName: doc.FileName, ScopeID: doc.ScopeID,
		Location: doc.Lines[0].Location, Quote: doc.Lines[0].Text}
	assessor := &incompleteWindowAssessor{result: filingaudit.BatchResult{
		Materials: []filingaudit.MaterialReview{{AttachmentID: filing, FileName: doc.FileName,
			ScopeID: doc.ScopeID, Status: "reviewed"}},
		Checks: []filingaudit.Result{
			{RuleID: rule, Status: "pass", Message: "已有原文的业务范围一致", Evidence: []filingaudit.Evidence{ref}},
			{RuleID: "responsible_entity", Status: "fail", Message: "责任主体描述不一致", Evidence: []filingaudit.Evidence{ref}},
		},
		WindowLedger: []filingaudit.WindowReviewCoverage{{AttachmentID: filing, FileName: doc.FileName,
			ScopeID: doc.ScopeID, First: doc.Lines[1].Location, Obligations: []filingaudit.WindowReviewObligation{{
				RuleID: rule, Planned: true, ContextSent: true,
			}}}},
	}}
	service := New(pool, func(context.Context, string) (Snapshot, error) {
		return Snapshot{Revision: 1}, nil
	}, func(context.Context, string, []Material) ([]filingaudit.Document, filingaudit.Unit, error) {
		return []filingaudit.Document{doc}, filingaudit.Unit{}, nil
	})
	service.WithAssessor(assessor)
	started, err := startAuthorized(t, service, filing)
	if err != nil {
		t.Fatal(err)
	}
	if err := service.runOne(t.Context(), filing); err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)
	request.SetPathValue("id", filing)
	request.SetPathValue("jobId", started.ID)
	response := httptest.NewRecorder()
	service.getHTTP(response, request)
	var job Job
	if err := json.Unmarshal(response.Body.Bytes(), &job); err != nil || response.Code != http.StatusOK {
		t.Fatalf("终态预审接口应可读，HTTP %d，错误 %v", response.Code, err)
	}
	if job.Status != "succeeded" || job.Coverage == nil || !job.CompletedWithGaps {
		t.Fatalf("应办结并公开技术缺口，状态 %s，带缺口 %t", job.Status, job.CompletedWithGaps)
	}
	if !slices.ContainsFunc(job.Checks, func(check filingaudit.Result) bool {
		return check.RuleID == rule && check.Status == "manual" && len(check.Evidence) == 1
	}) || !slices.ContainsFunc(job.Checks, func(check filingaudit.Result) bool {
		return check.RuleID == "responsible_entity" && check.Status == "fail" && len(check.Evidence) != 0
	}) {
		t.Fatalf("局部通过不得发布为整项通过，其他证实缺陷与原引文应保留：%+v", job.Checks)
	}
	if !slices.ContainsFunc(job.Coverage.Gaps, func(gap filingaudit.CoverageGap) bool {
		return gap.SubcheckRuleID == rule && gap.AttachmentID == filing && gap.ScopeID == doc.ScopeID &&
			gap.Location == doc.Lines[1].Location && gap.Reason == "模型未返回有效条目"
	}) || job.ResultSHA256 == "" || job.ResultSHA256 != resultDigest(job.Checks, job.Coverage) {
		t.Fatalf("读回应保留未审段落、首个断点及一致摘要：%+v", job.Coverage)
	}
}
