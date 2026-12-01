package precheck

import (
	"context"
	"encoding/json"
	"testing"

	"grade-business/internal/filingaudit"
)

type industryAssessor struct {
	assessmentStub
	industry string
}

// AssessBatch 用途 模拟经过模型证据核对的备案行业结果。
// 参数 ctx、docs、unit、progress 为模型批次接口的上下文、原件、名录和进度回调。
// 返回值 含指定行业的合成审核结果与空错误。
func (assessor *industryAssessor) AssessBatch(_ context.Context, _ []filingaudit.Document, _ filingaudit.Unit,
	_ filingaudit.BatchProgress,
) (filingaudit.BatchResult, error) {
	return filingaudit.BatchResult{IndustryType: assessor.industry}, nil
}

// TestPrecheckStoresFilingIndustry 验证各批次保留实际行业结论，备案只接收首次已核实的值。
// 参数 t 提供隔离 PostgreSQL 和预审执行上下文。
// 返回值 无。
func TestPrecheckStoresFilingIndustry(t *testing.T) {
	pool := isolatedPool(t)
	const id = "00000000-0000-4000-8000-000000000001"
	if _, err := pool.Exec(t.Context(), `INSERT INTO business_cases
		(id,kind,number,assessment_org,level,material_revision)
		VALUES ($1,'filing','QA-INDUSTRY','测试机构','2',1)`, id); err != nil {
		t.Fatal(err)
	}
	service := New(pool, func(context.Context, string) (Snapshot, error) {
		return Snapshot{Revision: 1}, nil
	}, func(context.Context, string, []Material) ([]filingaudit.Document, filingaudit.Unit, error) {
		return nil, filingaudit.Unit{}, nil
	})
	assessor := &industryAssessor{assessmentStub: assessmentStub{profile: "industry-fixture"}, industry: "银行"}
	service.WithAssessor(assessor)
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
	assessor.industry = "卫生"
	next, err := service.Start(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	assertIndustry(next.ID, "")
	if err := service.runOne(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	assertIndustry(next.ID, "卫生")
	assertIndustry(first.ID, "银行")
	var stored string
	if err := pool.QueryRow(t.Context(), `SELECT industry_type FROM business_cases WHERE id=$1`, id).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if stored != "银行" {
		t.Fatalf("备案行业应保留银行，实际 %q", stored)
	}
}
