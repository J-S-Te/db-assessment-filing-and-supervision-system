package precheck

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"grade-business/internal/filingaudit"
	"grade-business/internal/filingpolicy"
	"grade-business/migrations"
)

// TestResumeProgressKeepsMaterialScope 验证续审只沿用同一范围的逐件结果。
// 参数 t 为隔离 PostgreSQL 验证上下文。
// 返回值 无。
func TestResumeProgressKeepsMaterialScope(t *testing.T) {
	pool := isolatedPool(t)
	const filing = "00000000-0000-4000-8000-000000000003"
	ctx := t.Context()
	service := New(pool, func(context.Context, string) (Snapshot, error) {
		return Snapshot{Revision: 1}, nil
	})
	job, err := startAuthorized(t, service, filing)
	if err != nil {
		t.Fatal(err)
	}
	claimed, err := service.claimFiling(ctx, filing)
	if err != nil || claimed.run.job != job.ID {
		t.Fatalf("领取测试批次失败：%v", err)
	}
	reviews := []filingaudit.MaterialReview{
		{AttachmentID: "combined", FileName: "合订件.docx", ScopeID: "filing_form", Status: "reviewed"},
		{AttachmentID: "old", FileName: "分件.docx", Status: "reviewed"},
	}
	writeProgress := func() {
		t.Helper()
		err := service.advanceProgress(ctx, job.ID, claimed.run.claim, filingaudit.ReviewingMaterials,
			reviews, len(reviews), claimed.run.lease, map[string]int64{})
		if err != nil {
			t.Fatal(err)
		}
	}
	writeProgress()
	reviews[0].ScopeID = "classification_report"
	reviews[0].Status, reviews[1].Status = "pending", "pending"
	writeProgress()
	got, err := service.Get(ctx, filing, job.ID)
	if err != nil || len(got.MaterialReviews) != 2 ||
		got.MaterialReviews[0] != reviews[0] || got.MaterialReviews[1].Status != "reviewed" {
		t.Fatalf("续审进度须保留新范围和原分件审核结果，实际为 %+v：%v", got.MaterialReviews, err)
	}
}

// TestStoredJobRevision 验证真实 PostgreSQL 中的预审队列、去重和版本变化。
// 参数 t 为隔离测试上下文。
// 返回值 无。
func TestStoredJobRevision(t *testing.T) {
	pool := isolatedPool(t)
	const filing = "00000000-0000-4000-8000-000000000001"
	const other = "00000000-0000-4000-8000-000000000002"
	revision := int64(1)
	service := New(pool, func(_ context.Context, id string) (Snapshot, error) {
		if id != filing && id != other {
			return Snapshot{}, ErrNotFound
		}
		return Snapshot{Revision: revision}, nil
	})
	first, err := startAuthorized(t, service, filing)
	if err != nil {
		t.Fatal(err)
	}
	repeated, err := startAuthorized(t, service, filing)
	if err != nil || repeated.ID != first.ID || repeated.Status != "queued" {
		t.Fatalf("unexpected duplicate %+v %v", repeated, err)
	}
	if err := service.runOne(t.Context(), filing); err != nil {
		t.Fatal(err)
	}
	complete, err := service.Get(t.Context(), filing, first.ID)
	if err != nil || complete.Status != "succeeded" || len(complete.Findings) != 2 || complete.Stale {
		t.Fatalf("run result %+v %v", complete, err)
	}
	_, err = filingpolicy.Replace(t.Context(), pool, 1, []filingpolicy.Rule{{
		Stage: filingpolicy.Initial, Kind: "supporting", Label: "单位说明", FilenameContains: "单位说明",
	}})
	if err != nil {
		t.Fatal(err)
	}
	previous, err := service.Get(t.Context(), filing, first.ID)
	if err != nil || !previous.Stale {
		t.Fatalf("policy update did not expire the old job: %+v %v", previous, err)
	}
	updated, err := startAuthorized(t, service, filing)
	if err != nil || updated.ID == first.ID || updated.Stale {
		t.Fatalf("policy update did not create a new job: %+v %v", updated, err)
	}
	if err := service.runOne(t.Context(), filing); err != nil {
		t.Fatal(err)
	}
	current, err := service.Get(t.Context(), filing, updated.ID)
	if err != nil || current.Stale || len(current.Findings) != 3 {
		t.Fatalf("current job missing configured rule: %+v %v", current, err)
	}
	revision++
	outdated, err := service.Get(t.Context(), filing, updated.ID)
	if err != nil || !outdated.Stale {
		t.Fatalf("stale result %+v %v", outdated, err)
	}
	if _, err := service.Get(t.Context(), other, first.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("cross-record read got %v", err)
	}
}

// TestPrecheckSkipsDisabledPolicyRule 验证关闭规则只影响新预审，历史结果保留原有检查项。
// 参数 t 为隔离测试上下文。
// 返回值 无。
func TestPrecheckSkipsDisabledPolicyRule(t *testing.T) {
	pool := isolatedPool(t)
	const filing = "00000000-0000-4000-8000-000000000003"
	service := New(pool, func(context.Context, string) (Snapshot, error) {
		return Snapshot{Revision: 1}, nil
	})
	rules := []filingpolicy.Rule{{Stage: filingpolicy.Initial, Kind: "supporting", Label: "评审意见"}}
	policy, err := filingpolicy.Replace(t.Context(), pool, 1, rules)
	if err != nil {
		t.Fatal(err)
	}
	first, err := startAuthorized(t, service, filing)
	if err != nil {
		t.Fatal(err)
	}
	rules[0].Disabled = true
	if _, err := filingpolicy.Replace(t.Context(), pool, policy.Version, rules); err != nil {
		t.Fatal(err)
	}
	if err := service.runOne(t.Context(), filing); err != nil {
		t.Fatal(err)
	}
	previous, err := service.Get(t.Context(), filing, first.ID)
	if err != nil || !previous.Stale || len(previous.Findings) != 3 {
		t.Fatalf("历史结果未保留原规则快照：%+v，%v", previous, err)
	}
	updated, err := startAuthorized(t, service, filing)
	if err != nil || updated.ID == first.ID {
		t.Fatalf("关闭规则后未创建新任务：%+v，%v", updated, err)
	}
	if err := service.runOne(t.Context(), filing); err != nil {
		t.Fatal(err)
	}
	current, err := service.Get(t.Context(), filing, updated.ID)
	if err != nil || current.Stale || current.Status != "succeeded" || len(current.Findings) != 2 {
		t.Fatalf("新预审未正确排除关闭规则：%+v，%v", current, err)
	}
}

// TestRecommendationReadsStoredAndArchivedIssues 用途 经真实预审读取验证当前和归档批次保留同一逐条结论。
// 参数 t 为隔离 PostgreSQL 数据库及批次断言的测试上下文。
// 返回值 无。
func TestRecommendationReadsStoredAndArchivedIssues(t *testing.T) {
	pool := isolatedPool(t)
	const filing = "00000000-0000-4000-8000-000000000004"
	service := New(pool, func(context.Context, string) (Snapshot, error) {
		return Snapshot{Revision: 1}, nil
	})
	first, err := startAuthorized(t, service, filing)
	if err != nil {
		t.Fatal(err)
	}
	issues := []filingaudit.Issue{
		{ID: strings.Repeat("a", 64), RuleID: "protection_level", Kind: "defect",
			Status: "confirmed", Message: "业务等级填错"},
		{ID: strings.Repeat("b", 64), RuleID: "protection_level", Kind: "cross_defect",
			Status: "confirmed", Message: "最终等级不一致"},
		{ID: strings.Repeat("c", 64), RuleID: "classification_date", Kind: "pending",
			Status: "pending", Message: "核对定级报告原件日期"},
	}
	coverage := &filingaudit.Coverage{Status: "complete", Subchecks: []filingaudit.AuditSubcheck{
		{RuleID: "classification_date", Key: "filing_form_dates", Title: "备案表定级时间与填表日期",
			Status: "checked", Evidence: []filingaudit.Evidence{{
				AttachmentID: "00000000-0000-4000-8000-000000000005", FileName: "合订件.docx", ScopeID: "filing_form",
				Location: "第 11 段", Quote: "2026年10月22日",
				WordAnchor: filingaudit.WordEvidenceAnchor{Paragraph: 11, Table: 3, Row: 4, Column: 2},
			}}},
	}}
	_, err = pool.Exec(t.Context(), `UPDATE filing_prechecks
		SET status='succeeded', audit_issues=$1, audit_coverage=$2 WHERE id=$3`, issues, coverage, first.ID)
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	service.Register(mux)
	endpoint := "/api/v1/filings/" + filing + "/prechecks/" + first.ID
	for _, stage := range []string{"当前", "归档"} {
		response := httptest.NewRecorder()
		mux.ServeHTTP(response, httptest.NewRequestWithContext(t.Context(), "GET", endpoint, nil))
		if response.Code != http.StatusOK {
			t.Fatalf("%s批次查询失败：%d %s", stage, response.Code, response.Body.String())
		}
		var result Job
		if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		if result.Coverage == nil || len(result.Coverage.Subchecks) != 1 ||
			len(result.Coverage.Subchecks[0].Evidence) != 1 ||
			result.Coverage.Subchecks[0].Evidence[0] != coverage.Subchecks[0].Evidence[0] {
			t.Fatalf("%s批次丢失子项原文定位：%+v", stage, result.Coverage)
		}
		recommendation := result.Advice
		if recommendation == nil || recommendation.Action != "correct" ||
			recommendation.ConfirmedIssueCount != 2 || len(recommendation.ConfirmedIssues) != 2 ||
			recommendation.PendingIssueCount != 1 || len(recommendation.PendingIssues) != 1 {
			t.Fatalf("%s批次丢失独立问题：%+v", stage, recommendation)
		}
		if recommendation.ConfirmedIssues[0].ID != issues[0].ID ||
			recommendation.ConfirmedIssues[1].ID != issues[1].ID ||
			recommendation.PendingIssues[0].ID != issues[2].ID {
			t.Fatalf("%s批次未保留原逐条问题标识：%+v", stage, recommendation)
		}
		if stage == "当前" {
			next, err := startAuthorized(t, service, filing)
			if err != nil || next.ID == first.ID {
				t.Fatalf("未创建新批次并归档旧批次：%+v，%v", next, err)
			}
		}
	}
}

// TestRecommendationDistinguishesLegacyAndEmptyIssueSnapshots 用途 旧批次可回读规则，空快照以已存明细为准。
// 参数 t 为隔离数据库及 JSONB 兼容断言的测试上下文。
// 返回值 无。
func TestRecommendationDistinguishesLegacyAndEmptyIssueSnapshots(t *testing.T) {
	pool := isolatedPool(t)
	const filing = "00000000-0000-4000-8000-000000000005"
	service := New(pool, func(context.Context, string) (Snapshot, error) {
		return Snapshot{Revision: 1}, nil
	})
	job, err := startAuthorized(t, service, filing)
	if err != nil {
		t.Fatal(err)
	}
	checks := []filingaudit.Result{{RuleID: "assets", Status: "manual", Message: "资产边界需看图核验"}}
	fixtures := []struct {
		snapshot any
		legacy   bool
	}{{nil, true}, {[]filingaudit.Issue{}, false}}
	for _, fixture := range fixtures {
		if _, err := pool.Exec(t.Context(), `UPDATE filing_prechecks
			SET status='succeeded', audit_issues=$1, check_results=$2 WHERE id=$3`, fixture.snapshot, checks, job.ID); err != nil {
			t.Fatal(err)
		}
		result, err := service.Get(t.Context(), filing, job.ID)
		if err != nil {
			t.Fatal(err)
		}
		advice := recommendReview(result)
		if advice == nil || advice.RuleCounts.Pending != 1 || advice.PendingIssueCount != 0 ||
			len(advice.PendingIssues) != 0 || (result.Issues == nil) != fixture.legacy ||
			strings.Contains(advice.Summary, "规则级人工复核提示为被测对象资产") != fixture.legacy {
			t.Fatalf("快照 %v 未保留规则级结论及快照边界：%+v", fixture.snapshot, advice)
		}
	}
}

// isolatedPool 在专用业务测试库建立独立 schema 并应用迁移。
// 参数 t 控制访问和清理期限。
// 返回值 指向本测试 schema 的连接池。
func isolatedPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	dsn := os.Getenv("GRADE_BUSINESS_TEST_DSN")
	if dsn == "" {
		t.Skip("GRADE_BUSINESS_TEST_DSN is not configured")
	}
	config, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	if config.ConnConfig.Database != "grade_business_test" {
		t.Fatal("expected isolated database grade_business_test")
	}
	admin, err := pgxpool.NewWithConfig(t.Context(), config.Copy())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(admin.Close)
	schema := fmt.Sprintf("pc_%d", time.Now().UnixNano())
	name := pgx.Identifier{schema}.Sanitize()
	if _, err := admin.Exec(t.Context(), "CREATE SCHEMA "+name); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if _, err := admin.Exec(ctx, "DROP SCHEMA "+name+" CASCADE"); err != nil {
			t.Error(err)
		}
	})
	config.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(t.Context(), config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err := migrations.Apply(t.Context(), pool); err != nil {
		t.Fatal(err)
	}
	return pool
}
