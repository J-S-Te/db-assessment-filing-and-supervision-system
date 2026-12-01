package implementations

import (
	"fmt"
	"net/http"
	"testing"
	"time"
)

// TestWithdrawnChangePrecheckUsesResubmissionYear 验证跨年重提时预检与实际额度一致。
// 参数 t 为隔离数据库与可控上海时钟的测试上下文。
// 返回值 无。
func TestWithdrawnChangePrecheckUsesResubmissionYear(t *testing.T) {
	pool := isolatedImplementationPool(t)
	now := time.Date(2026, 12, 31, 23, 59, 0, 0, shanghai)
	mux := implementationPlanTestMux(pool, &now)
	filing := implementationTestFiling(t, pool, "PRECHECK-NEW-YEAR", approved)
	form := testInput(filing, change)
	old := createInstitutionImplementation(t, mux, form)
	old = institutionImplementationAction(t, mux, old, "submit", http.StatusOK)
	old = institutionImplementationAction(t, mux, old, "withdraw", http.StatusOK)

	now = now.Add(2 * time.Minute)
	var last mutation
	for range quotaLimit {
		last = createInstitutionImplementation(t, mux, form)
		last = institutionImplementationAction(t, mux, last, "submit", http.StatusOK)
	}
	resource := institutionalPath + "/" + old.ID
	scope := firstImplementationScope()
	refused := callImplementation(mux, http.MethodPost, resource+"/actions"+scope,
		command{Action: "submit", ExpectedVersion: old.Version})
	assertImplementationRuleFailure(t, refused, "change_quota")
	precheck := fmt.Sprintf("%s/precheck%s&expectedVersion=%d", resource, scope, old.Version)
	blocked := decodeResponse[checkedImplementation](t, callImplementationPrecheck(mux, precheck, nil), 200)
	assertImplementationFinding(t, blocked, "change_quota", "warning", "")

	institutionImplementationAction(t, mux, last, "withdraw", http.StatusOK)
	available := decodeResponse[checkedImplementation](t, callImplementationPrecheck(mux, precheck, nil), 200)
	assertImplementationFinding(t, available, "change_quota", "pass", "")
	institutionImplementationAction(t, mux, old, "submit", http.StatusOK)
	assertQuota(t, mux, filing, quotaLimit)
}
