package main

import (
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"
)

// TestCheckedInCatalogueMatchesGoRules 用途 防止离线验收目录与正式规则漂移。
// 参数 t 为 Go 测试上下文。
// 返回值 无。正式规则有改动时要求重新导出仓库快照。
func TestCheckedInCatalogueMatchesGoRules(t *testing.T) {
	raw, err := os.ReadFile("../filing_audit_rule_catalog.json")
	if err != nil {
		t.Fatal(err)
	}
	var frozen ruleCatalogue
	if err := json.Unmarshal(raw, &frozen); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(frozen.RuleIDs, catalogue().RuleIDs) {
		t.Fatal("通过 go run ./tests/filing_audit_plan -catalog 重新导出正式规则目录")
	}
}

// TestPlanExportsIdentitiesWithoutMaterialText 用途 确认计划来自正式规划器且只输出范围身份。
// 参数 t 为 Go 测试上下文。
// 返回值 无。
func TestPlanExportsIdentitiesWithoutMaterialText(t *testing.T) {
	input := `{"ruleVersion":"r1","cases":[{"id":"fixture","materialRevision":2,"documents":[
		{"AttachmentID":"attachment","FileName":"unshared-original","Kind":"filing_form",
		 "Lines":[{"Location":"第 1 段","Text":"不进入计划输出的原件片段"}]}
	]}]}`
	plan, err := readPlan(strings.NewReader(input))
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Cases) != 1 || plan.Cases[0].MaterialRevision != 2 ||
		!slices.ContainsFunc(plan.Cases[0].Subchecks, func(item subcheckID) bool {
			return item.RuleID == "classification_date" && item.Key == "filing_form_dates"
		}) {
		t.Fatalf("规划器未独立登记备案件日期：%+v", plan)
	}
	raw, err := json.Marshal(plan)
	if err != nil || strings.Contains(string(raw), "原件片段") ||
		strings.Contains(string(raw), "unshared-original") {
		t.Fatalf("导出包含非必要材料内容或发生编码错误：%v", err)
	}
}
