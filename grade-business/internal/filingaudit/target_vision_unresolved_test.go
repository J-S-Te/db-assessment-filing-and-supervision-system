package filingaudit

import "testing"

// TestUnresolvedObjectStillPlansReportTopology 用途 验证对象未确认时仍可独立观察报告拓扑图。
func TestUnresolvedObjectStillPlansReportTopology(t *testing.T) {
	reportDoc := auditFixture(report, "报告.docx", "系统网络拓扑图如下所示")
	image := Image{RuleID: "assets", Topology: true, Location: "第 10 段"}
	if !targetVisionAllowedForObject(semanticObject{unresolved: true}, reportDoc, image) {
		t.Fatal("未确认对象仍应允许报告拓扑观察")
	}
	formDoc := auditFixture(form, "备案表.docx", "云平台备案证明")
	if targetVisionAllowedForObject(semanticObject{unresolved: true}, formDoc, image) {
		t.Fatal("未确认对象不应允许表单证书图")
	}
}
