package filingaudit

import (
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

// TestCATIFinalDeterministicReceipts 用途 以同一批真实 Word 原件覆盖表张数、预计投运及同规则回执。
// 参数 t 为测试，环境变量指定已经授权的本地原件。
// 返回值 无。
func TestCATIFinalDeterministicReceipts(t *testing.T) {
	p, q := os.Getenv("GRADE_CATI_FORM_DOC"), os.Getenv("GRADE_R03_CATI_DOCX")
	if p == "" || q == "" {
		t.Skip("未指定本地 CATI 原件")
	}
	filing, reportDoc := parseLocalCatiFiling(t, p, form), parseLocalCatiFiling(t, q, report)
	docs := []Document{filing, reportDoc}
	unit := Unit{Name: "仅办件登记简称", DirectoryUnbound: true}
	inventory := readFilingTableInventory(docs, Unit{})
	if !inventory.complete {
		t.Error("完整转换 DOC 的清点范围未被识别")
	}
	for table := 1; table <= 4; table++ {
		key := fmt.Sprintf("filing_table_%d_count", table)
		plan := PlanAuditSubchecks(docs, Unit{})
		i := slices.IndexFunc(plan, func(c AuditSubcheck) bool { return c.Key == key })
		if i < 0 {
			t.Errorf("%s 不存在", key)
			continue
		}
		if plan[i].Status != "checked" || !strings.Contains(plan[i].Message, "已定位1张，应有1张") {
			t.Errorf("%s status=%s message=%s", key, plan[i].Status, plan[i].Message)
		}
	}
	for _, issue := range AuditIssues(Evaluate(docs, unit, time.Now()), nil) {
		if issue.RuleID == UnitInformationRuleID && strings.Contains(issue.Message, "单位名称与本地单位名录不一致") {
			t.Error("未收录单位不应报告不一致")
		}
	}
	object := semanticObjects(docs)[0]
	for _, key := range []string{"report_system_name", "business_report_grade", "report_commission_date"} {
		i := slices.IndexFunc(checkpointRegistry, func(spec checkpointRegistration) bool {
			return spec.CheckpointID == key
		})
		if i < 0 {
			t.Fatalf("未注册 %s", key)
		}
		if receipt, ok := localSemanticReceipt(checkpointRegistry[i], object); !ok || receipt.result.Status != "pass" {
			t.Errorf("%s 有本地原文，预期可直接结清", key)
		}
	}
	if value, ok := reportCloudPlatformReceipt(reportDoc); !ok || value.Status != "checked" ||
		len(value.Evidence) != 1 || !strings.Contains(value.Evidence[0].Quote, platformNumberMask) {
		t.Error("云平台正文的名称、等级、编号应已核对，且仅展示脱敏编号")
	}
	for _, c := range semanticCoreMatrix(object) {
		if c.Key == "core_commission_date" && (c.Status != "checked" || len(c.Evidence) != 2 || !strings.Contains(c.Message, "预计")) {
			t.Errorf("预计投运窗口应与备案表日期核对，实际 status=%s message=%s", c.Status, c.Message)
		}
	}
}
