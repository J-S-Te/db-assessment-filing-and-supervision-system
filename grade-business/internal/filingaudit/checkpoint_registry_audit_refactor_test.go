package filingaudit

import (
	"regexp"
	"slices"
	"strings"
	"testing"
)

// TestAuditRefactorCheckpointRegistryCoversRuleAndReportCatalogs 用途 核对两份权威目录均有原子检查点。
// 参数 t 为测试上下文。
// 返回值 无。检查点重复、缺少正式规则或报告模板子项时失败。
func TestAuditRefactorCheckpointRegistryCoversRuleAndReportCatalogs(t *testing.T) {
	tokens := regexp.MustCompile(`(?m)^\s*(R(?:0[1-9]|1[0-4])(?:-[0-9]{2})?)\s+`)
	template := make(map[string]bool)
	for _, line := range tokens.FindAllStringSubmatch(classificationReportReviewPrompt, -1) {
		template[line[1]] = false
	}
	if len(template) < 14 {
		t.Fatalf("未能读取定级报告目录：%v", template)
	}

	seen := make(map[string]bool)
	rules := make(map[string]bool)
	for _, entry := range checkpointRegistry {
		if entry.CheckpointID == "" || seen[entry.CheckpointID] {
			t.Errorf("检查点标识为空或重复：%+v", entry)
		}
		seen[entry.CheckpointID] = true
		if !HasRule(entry.RuleID) {
			t.Errorf("目录外规则：%+v", entry)
		}
		rules[entry.RuleID] = true
		switch entry.Mode {
		case codeOnly, aiExtract, aiSemantic:
		default:
			t.Errorf("无效执行模式：%+v", entry)
		}
		if entry.Trigger == "" || len(checkpointBundleReportSections[entry.Bundle]) == 0 {
			t.Errorf("缺少适用前提或合法章节包：%+v", entry)
		}
		if entry.ReportCheck == "" {
			continue
		}
		if _, exists := template[entry.ReportCheck]; !exists {
			t.Errorf("无效模板项：%+v", entry)
		}
		chapter, _, _ := strings.Cut(entry.ReportCheck, "-")
		if !slices.Contains(checkpointBundleReportSections[entry.Bundle], chapter) {
			t.Errorf("模板项超出章节包：%+v", entry)
		}
		template[entry.ReportCheck], template[chapter] = true, true
	}
	for _, rule := range Rules() {
		if !rules[rule.ID] {
			t.Errorf("规则缺少检查点：%s", rule.ID)
		}
	}
	for code, covered := range template {
		if !covered {
			t.Errorf("报告模板项缺少检查点：%s", code)
		}
	}
}

// TestAuditRefactorCheckpointRegistryMapsD1Receipts 用途 在真实 D1 计划上校验已有回执的归属。
// 参数 t 为测试上下文。
// 返回值 无。已有字段被改名、错归规则或缺失时失败。
func TestAuditRefactorCheckpointRegistryMapsD1Receipts(t *testing.T) {
	formDoc := goldenForm("26001", "甲业务系统", "第二级", [4]string{"1个", "0个", "0个", "0个"})
	reportDoc := auditFixture(report, "定级报告.docx", "定级对象名称：甲业务系统", "最终安全保护等级为第二级")
	plan := PlanAuditSubchecks([]Document{formDoc, reportDoc}, Unit{})
	if len(plan) == 0 {
		t.Fatal("样本需要产生 D1 子项回执")
	}
	for _, check := range plan {
		if !slices.ContainsFunc(checkpointRegistry, func(entry checkpointRegistration) bool {
			return entry.RuleID == check.RuleID && entry.CheckpointID == check.Key
		}) {
			t.Errorf("D1 回执未与注册表对齐：%s/%s", check.RuleID, check.Key)
		}
	}
}

// TestAuditRefactorCheckpointRegistryKeepsEvidenceRoles 用途 验证高风险义务分工及各自适用前提。
// 参数 t 为测试上下文。
// 返回值 无。整表清点、等级本地复算、命名角色、续表或平台适用范围混淆时失败。
func TestAuditRefactorCheckpointRegistryKeepsEvidenceRoles(t *testing.T) {
	want := []checkpointRegistration{
		{"object_number", filingTableCountPrefix + "4_count", codeOnly, bundleB, onNewTechnology, "R02-08"},
		{"object_number", filingTableCountPrefix + "5_count", codeOnly, bundleD, onTableFive, "R14"},
		{"object_number", filingTableCountPrefix + "6_count", codeOnly, bundleE, onTableSix, "R04"},
		{"responsible_person", "report_direct_supervisor", aiExtract, bundleA, onReport, "R05-02"},
		{"responsible_person", personnelContactField, codeOnly, bundleA, onPairedObject, "R05-02"},
		{"business_description", reportSubsystemRowField, aiExtract, bundleC, onSubsystemRows, "R03-07"},
		{"business_description", "report_support_system_levels", aiExtract, bundleC, onSupportPlatform, "R10-03"},
		{"protection_level", "business_impact_reason", aiSemantic, bundleD, onReport, "R08-03"},
		{"protection_level", "business_matrix", codeOnly, bundleD, onReport, "R09-02"},
		{"protection_level", "report_final_grade_maximum", codeOnly, bundleD, onReport, "R14-02"},
		{"protection_level", finalProtectionComparisonField, codeOnly, bundleD, onPairedObject, "R14"},
		{"carried_data", filingBranchPrefix + "personal_count", codeOnly, bundleE, onPersonalInfo, ""},
		{"filing_certificate", "cloud_certificate_content", aiExtract, bundleB, onCloudCustomer, "R02-08"},
	}
	for _, entry := range want {
		if !slices.Contains(checkpointRegistry, entry) {
			t.Errorf("缺失或错配检查点：%+v", entry)
		}
	}
	for _, chapter := range []string{"R06", "R07", "R08", "R14"} {
		if !slices.Contains(checkpointBundleReportSections[bundleD], chapter) {
			t.Errorf("等级论证包缺少联读章节 %s", chapter)
		}
	}
}
