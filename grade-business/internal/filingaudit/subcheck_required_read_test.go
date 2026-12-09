package filingaudit

import (
	"strings"
	"testing"
)

// TestPlanAuditSubchecksAttachesRequiredRead 用途 验证计划子项从目标/证据登记必读原件范围，且不重复。
func TestPlanAuditSubchecksAttachesRequiredRead(t *testing.T) {
	formDoc := goldenForm("26001", "甲业务系统", "第二级", [4]string{"1个", "0个", "0个", "0个"})
	reportDoc := goldenReport("26001", "甲业务系统", "第二级", "", false)
	plan := PlanAuditSubchecks([]Document{formDoc, reportDoc}, Unit{})
	withRead := 0
	for _, check := range plan {
		if len(check.RequiredRead) == 0 {
			continue
		}
		withRead++
		seen := make(map[string]bool, len(check.RequiredRead))
		for _, key := range check.RequiredRead {
			if seen[key] {
				t.Fatalf("子项 %s/%s 重复登记必读范围：%s", check.RuleID, check.Key, key)
			}
			seen[key] = true
			parts := strings.Split(key, "\x1f")
			if len(parts) != 2 || (strings.TrimSpace(parts[0]) == "" && strings.TrimSpace(parts[1]) == "") {
				t.Fatalf("子项 %s/%s 的必读范围缺少附件或位置：%q", check.RuleID, check.Key, key)
			}
		}
	}
	if withRead == 0 {
		t.Fatal("完整备案表+报告的计划应有可定位的必读范围")
	}
}
