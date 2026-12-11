package filingaudit

import (
	"os"
	"slices"
	"strings"
	"testing"
)

// TestCATIFinalAttentionRules 用途 以原件证明独立系统、已有落款及附图、责任主体一致。
// 参数 t 为测试上下文，通过环境变量读取获准的两份本机原件。
// 返回值 无。
func TestCATIFinalAttentionRules(t *testing.T) {
	f, r := os.Getenv("GRADE_CATI_FORM_DOC"), os.Getenv("GRADE_R03_CATI_DOCX")
	if f == "" || r == "" {
		t.Skip("未指定本地 CATI 原件")
	}
	formDoc, reportDoc := parseLocalCatiFiling(t, f, form), parseLocalCatiFiling(t, r, report)
	object := semanticObjects([]Document{formDoc, reportDoc})[0]
	d := newDeepSeek(defaultDeepSeekConfig(), "loopback").WithDefaultSemanticBundles()
	sources := append(d.semanticSources(formDoc, object.id), d.semanticSources(reportDoc, object.id)...)
	jobs := d.planSemanticJobs(object, sources, Unit{})
	coverage := &Coverage{}
	_, err := reconcileSemanticJobs(jobs, make([]semanticOutcome, len(jobs)), coverage, true)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []struct{ key, status string }{
		{"report_support_system_levels", "not_applicable"},
		{"report_duty_consistency", "checked"},
	} {
		if !slices.ContainsFunc(coverage.Subchecks, func(check AuditSubcheck) bool { return check.Key == want.key && check.Status == want.status }) {
			t.Errorf("缺少 %s 的有效 %s 回执", want.key, want.status)
		}
	}
	if len(semanticReportSignatureDates(reportDoc)) != 1 || len(certificateImageEvidence(formDoc, "cloud")) != 1 {
		t.Fatal("应从本机原件读到报告落款和备案证明图片")
	}
	gap := semanticCloudCertificateGap(semanticJob{docs: object.documents},
		checkpointRegistration{RuleID: "filing_certificate", CheckpointID: "cloud_certificate_content"}, nil)
	if !strings.Contains(gap.Reason, "已附云平台备案证明图片") || gap.AttachmentID != formDoc.AttachmentID || gap.Location == "" {
		t.Fatalf("当前已附图的证明核验应指向备案表实际位置：%+v", gap)
	}
	for _, check := range semanticCoreMatrix(semanticSingleObject(reportDoc)) {
		if check.Key == "core_object_number" {
			t.Fatal("报告单件不应要求对象编号")
		}
	}
}
