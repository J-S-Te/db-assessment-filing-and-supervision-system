package cases

import "testing"

// TestFilingNumberDuringMigrationBridge 用途 验证旧库和已迁移库均能办理备案终审。
// 参数 t 为测试状态。
// 返回值 无。
func TestFilingNumberDuringMigrationBridge(t *testing.T) {
	legacy := stateRow{number: "BA-OLD"}
	if got, err := filingNumberAfterReview(t.Context(), nil, "", filing, legacy, approved,
		reviewInput{}); err != nil || got != "BA-OLD" {
		t.Fatalf("旧库保留原备案编号：%q, %v", got, err)
	}
	provisional := stateRow{number: "BA-TEMP", numberProvisional: true}
	if got, err := filingNumberAfterReview(t.Context(), nil, "", filing, provisional, approved,
		reviewInput{FilingNumber: "BA-FINAL"}); err != nil || got != "BA-FINAL" {
		t.Fatalf("迁移后终审确认替换编号：%q, %v", got, err)
	}
	if got, err := filingNumberAfterReview(t.Context(), nil, "", filing, provisional, approved,
		reviewInput{}); err != nil || got != "BA-TEMP" {
		t.Fatalf("迁移后终审确认预填编号：%q, %v", got, err)
	}
}
