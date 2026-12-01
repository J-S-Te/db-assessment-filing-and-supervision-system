package precheck

import (
	"context"
	"encoding/json"
	"testing"

	"grade-business/internal/filingaudit"
)

type industryAssessor struct {
	assessmentStub
}

// AssessBatch 用途 模拟经过模型证据核对的备案行业结果。
// 参数 ctx、docs、unit、progress 为模型批次接口的上下文、原件、名录和进度回调。
// 返回值 含行业的合成审核结果，或测试数据解析错误。
func (industryAssessor) AssessBatch(_ context.Context, _ []filingaudit.Document, _ filingaudit.Unit,
	_ filingaudit.BatchProgress,
) (filingaudit.BatchResult, error) {
	var batch filingaudit.BatchResult
	err := json.Unmarshal([]byte(`{"industryType":"银行"}`), &batch)
	return batch, err
}

// TestPrecheckStoresFilingIndustry 验证任务完成后的行业值在重新预审时随原批次归档。
// 参数 t 提供隔离 PostgreSQL 和预审执行上下文。
// 返回值 无。
func TestPrecheckStoresFilingIndustry(t *testing.T) {
	pool := isolatedPool(t)
	const id = "00000000-0000-4000-8000-000000000001"
	service := New(pool, func(context.Context, string) (Snapshot, error) {
		return Snapshot{Revision: 1}, nil
	}, func(context.Context, string, []Material) ([]filingaudit.Document, filingaudit.Unit, error) {
		return nil, filingaudit.Unit{}, nil
	})
	service.WithAssessor(&industryAssessor{assessmentStub{profile: "industry-fixture"}})
	first, err := service.Start(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	if err := service.runOne(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	assertIndustry := func(jobID, expected string) {
		t.Helper()
		job, err := service.Get(t.Context(), id, jobID)
		if err != nil {
			t.Fatal(err)
		}
		raw, err := json.Marshal(job)
		if err != nil {
			t.Fatal(err)
		}
		var actual struct{ IndustryType string }
		if err := json.Unmarshal(raw, &actual); err != nil {
			t.Fatal(err)
		}
		if actual.IndustryType != expected {
			t.Fatalf("批次 %s 的行业应为 %q，实际 %q", job.ID, expected, actual.IndustryType)
		}
	}
	assertIndustry(first.ID, "银行")
	next, err := service.Start(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	assertIndustry(next.ID, "")
	assertIndustry(first.ID, "银行")
}
