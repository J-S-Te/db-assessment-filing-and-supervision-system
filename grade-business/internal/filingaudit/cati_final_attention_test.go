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

// TestCATIVisualAttentionCoalescesSameDiagram 用途 合并同图三项缺口并保留另一个对象的待核。
// 参数 t 为测试上下文。
// 返回值 无。
func TestCATIVisualAttentionCoalescesSameDiagram(t *testing.T) {
	const loc = "第 12 段 · 内嵌图像 image1.png"
	doc := Document{Kind: report, AttachmentID: "cati", FileName: "报告.docx",
		LocalTopologyText: []TopologyText{{Location: loc, Text: "数据库服务器"}}}
	foreign := doc
	foreign.AttachmentID = "other"
	ref := doc.evidenceAt(loc, topologyOCRLabelPrefix+"数据库服务器")
	ref.Kind = "image_location"
	textChecked := AuditSubcheck{RuleID: "assets", Key: topologyOCRCheck, Status: "checked", Evidence: []Evidence{ref}}
	scope := fieldSubcheckScope(doc, "")
	initial := &Coverage{Status: "partial", Subchecks: []AuditSubcheck{textChecked}}
	for _, key := range []string{"report_topology_scope", topologyAssetCountField} {
		initial.recordGap(CoverageGap{AttachmentID: doc.AttachmentID, FileName: doc.FileName,
			Location: "R02-07", Kind: GapKindModelIncomplete, Reason: "缺少模型回执", SubcheckKey: key, SubcheckRuleID: "assets", SubcheckScopeKey: scope})
	}
	initial.AddKind(GapKindVisualUnverified, doc, loc, missingImageCoverageReason(doc, loc, "assets"))
	initial.AddKind(GapKindVisualUnverified, foreign, loc, unapprovedTopologyReason)
	coverage := AuditCoverage([]Document{doc}, BatchResult{Coverage: initial, SubcheckPlan: plannedTopologyCounts(doc)},
		[]Result{{RuleID: "assets", Status: "manual", Evidence: []Evidence{ref}}}, true)
	var count, unrelated int
	for _, gap := range coverage.Gaps {
		if gap.AttachmentID == doc.AttachmentID && (gap.Kind == GapKindVisualUnverified || gap.SubcheckRuleID == "assets") {
			count++
			if !strings.Contains(gap.Reason, "设备连线、安全域边界及设备数量") || gap.Location != loc {
				t.Errorf("仍有重复或无法定位的提示：%+v", gap)
			}
		}
		if gap.AttachmentID == foreign.AttachmentID {
			unrelated++
		}
	}
	if count != 1 || unrelated != 1 {
		t.Fatalf("同图应仅留一个提示，其他对象保留：当前 %d，其他 %d", count, unrelated)
	}
}
