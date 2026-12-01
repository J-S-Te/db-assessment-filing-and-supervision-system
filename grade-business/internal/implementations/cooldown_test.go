package implementations

import (
	"net/http"
	"slices"
	"testing"
	"time"
)

// TestInstitutionSecondReviewReturnStartsCooldown 验证撤销重提、两次人工退回和冷却截止边界。
// 参数 t 为使用可控时钟的隔离数据库测试上下文。
// 返回值 无。
func TestInstitutionSecondReviewReturnStartsCooldown(t *testing.T) {
	pool := isolatedImplementationPool(t)
	now := time.Date(2027, 1, 1, 12, 0, 0, 0, shanghai)
	mux := implementationPlanTestMux(pool, &now)
	filing := implementationTestFiling(t, pool, "REVIEW-COOLDOWN", approved)
	form := testInput(filing, change)
	record := createInstitutionImplementation(t, mux, form)
	record = institutionImplementationAction(t, mux, record, "submit", http.StatusOK)
	record = institutionImplementationAction(t, mux, record, "withdraw", http.StatusOK)
	assertQuota(t, mux, filing, 0)
	resource := institutionalPath + "/" + record.ID
	scope := firstImplementationScope()
	form.Plan = "撤销后调整的方案"
	record = decodeResponse[mutation](t, callImplementation(mux, http.MethodPatch, resource+scope,
		patchInput{input: form, ExpectedVersion: record.Version}), http.StatusOK)
	record = institutionImplementationAction(t, mux, record, "submit", http.StatusOK)
	assertQuota(t, mux, filing, 1)
	record = performAction(t, mux, record, "accept", "")
	record = performAction(t, mux, record, "return_for_correction", "第一次退回")
	record = institutionImplementationAction(t, mux, record, "submit", http.StatusOK)
	record = performAction(t, mux, record, "accept", "")
	if _, err := pool.Exec(t.Context(), `INSERT INTO implementation_cooldown_settings(version,days) VALUES (2,3)`); err != nil {
		t.Fatal(err)
	}
	record = performAction(t, mux, record, "return_for_correction", "第二次退回")
	if _, err := pool.Exec(t.Context(), `INSERT INTO implementation_cooldown_settings(version,days) VALUES (3,9)`); err != nil {
		t.Fatal(err)
	}
	deadline := now.AddDate(0, 0, 3)
	assertImplementationCooldown(t, mux, resource+scope, deadline)
	view := decodeResponse[detail](t, callImplementation(mux, http.MethodGet, resource+scope, nil), http.StatusOK)
	if !slices.Contains(view.AllowedActions, "edit") {
		t.Fatalf("冷却期间机构仍应能编辑：%+v", view)
	}
	record = institutionImplementationAction(t, mux, record, "withdraw", http.StatusOK)
	assertImplementationCooldown(t, mux, resource+scope, deadline)
	sibling := createInstitutionImplementation(t, mux, form)
	blocked := callImplementation(mux, http.MethodPost, institutionalPath+"/"+sibling.ID+"/actions"+scope,
		command{Action: "submit", ExpectedVersion: sibling.Version})
	assertImplementationRuleFailure(t, blocked, "review_resubmission_cooldown")
	now = deadline
	institutionImplementationAction(t, mux, record, "submit", http.StatusOK)
	assertQuota(t, mux, filing, 1)
}

// TestInstitutionAutomaticReturnDoesNotCount 验证自动预检退回不启动人工退回冷却。
// 参数 t 为隔离数据库测试上下文。
// 返回值 无。
func TestInstitutionAutomaticReturnDoesNotCount(t *testing.T) {
	pool := isolatedImplementationPool(t)
	now := time.Date(2027, 1, 1, 12, 0, 0, 0, shanghai)
	mux := implementationPlanTestMux(pool, &now)
	filing := implementationTestFiling(t, pool, "REVIEW-AUTO-COUNT", approved)
	form := testInput(filing, routine)
	record := createInstitutionImplementation(t, mux, form)
	resource := path + "/" + record.ID + "/actions"
	record = institutionImplementationAction(t, mux, record, "submit", http.StatusOK)
	setOperatorFilingField(t, pool, "UPDATE business_cases SET system_name='备案名称已变更' WHERE id=$1", filing)
	record = decodeResponse[mutation](t, callImplementation(mux, http.MethodPost, resource,
		command{Action: "accept", ExpectedVersion: record.Version}), http.StatusOK)
	if record.Status != returned {
		t.Fatalf("预期自动退回，实际 %+v", record)
	}
	setOperatorFilingField(t, pool, "UPDATE business_cases SET system_name='测试系统' WHERE id=$1", filing)
	record = institutionImplementationAction(t, mux, record, "submit", http.StatusOK)
	record = performAction(t, mux, record, "accept", "")
	record = performAction(t, mux, record, "return_for_correction", "首次人工退回")
	institutionImplementationAction(t, mux, record, "submit", http.StatusOK)
}
