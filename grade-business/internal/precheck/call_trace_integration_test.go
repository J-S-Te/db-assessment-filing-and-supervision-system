package precheck

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"grade-business/internal/filingaudit"
)

// TestPrecheckCallTracePersistsStructuredRequest 验证仅将实际模型调用元数据写入计量表。
// 参数 t 为使用独立数据库结构和合成材料的测试上下文。
// 返回值 无。
func TestPrecheckCallTracePersistsStructuredRequest(t *testing.T) {
	pool := isolatedPool(t)
	var filing string
	if err := pool.QueryRow(t.Context(), `INSERT INTO business_cases
		(kind,number,system_name,organization_name,assessment_org,level)
		VALUES('filing','CALL-TRACE-001','合成系统','合成单位','合成机构','2')
		RETURNING id::text`).Scan(&filing); err != nil {
		t.Fatal(err)
	}
	service := New(pool, func(context.Context, string) (Snapshot, error) {
		return Snapshot{Revision: 1}, nil
	})
	job, err := startAuthorized(t, service, filing)
	if err != nil {
		t.Fatal(err)
	}
	claimed, err := service.claimFiling(t.Context(), filing)
	if err != nil {
		t.Fatal(err)
	}
	trace := &filingaudit.ModelCallTrace{
		CallID: "synthetic-call", ScopeKey: strings.Repeat("a", 64),
		InputDigest: strings.Repeat("b", 64), RuleGroup: "object", RuleIDs: []string{"object_number"},
		Attempt: 2, RetryReason: "format", MaxTokens: 16384, SlotWaitMS: 7,
	}
	claimed.run.recordUsage(t.Context(), filingaudit.Usage{
		Model: "deepseek-flash", Stage: filingaudit.ComparingMaterials, Trace: trace,
	})
	var stored filingaudit.ModelCallTrace
	err = pool.QueryRow(t.Context(), `SELECT call_trace FROM filing_precheck_ai_usage
		WHERE job_id=$1 AND stage=$2`, job.ID, filingaudit.ComparingMaterials).Scan(&stored)
	if err != nil || !reflect.DeepEqual(*trace, stored) {
		t.Fatalf("计量表应保留结构化调用信息，实际 %+v，错误 %v", stored, err)
	}
}
