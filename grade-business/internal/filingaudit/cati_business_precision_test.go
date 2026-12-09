package filingaudit

import (
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"
)

// TestCATIBusinessPrecision 用途 以同一批真实原件核对缺项、模板适用性和双边互联。
// 参数 t 为测试上下文，环境变量为获准使用的本机材料路径。
// 返回值 无。
func TestCATIBusinessPrecision(t *testing.T) {
	formPath, reportPath := os.Getenv("GRADE_CATI_FORM_DOC"), os.Getenv("GRADE_R03_CATI_DOCX")
	if formPath == "" || reportPath == "" {
		t.Skip("未指定 CATI 本地原件")
	}
	formDoc := parseLocalCatiFiling(t, formPath, form)
	reportDoc := parseLocalCatiFiling(t, reportPath, report)
	docs := []Document{formDoc, reportDoc}
	object := semanticObjects(docs)[0]
	knownConstruction := reportDoc
	knownConstruction.Lines = slices.Clone(reportDoc.Lines)
	for i := range knownConstruction.Lines {
		if knownConstruction.Lines[i].Location == "第 7 段" {
			knownConstruction.Lines[i].Text += "定级对象于2025年8月由浙江智慧信息产业有限公司业务技术建设处负责建设。"
		}
	}
	if _, missing := semanticConstructionMissing(knownConstruction); missing {
		t.Fatal("模板长单位名出现在年份与建设职责之间时，不能误判建设年月缺失")
	}
	d := newDeepSeek(defaultDeepSeekConfig(), "loopback").WithDefaultSemanticBundles()
	sources := append(d.semanticSources(formDoc, object.id), d.semanticSources(reportDoc, object.id)...)
	jobs := d.planSemanticJobs(object, sources, Unit{})
	outcomes := make([]semanticOutcome, len(jobs))
	coverage := &Coverage{}
	checks, err := reconcileSemanticJobs(jobs, outcomes, coverage, true)
	if err != nil {
		t.Fatal(err)
	}
	_ = applySemanticCoreMatrix(checks, semanticCoreMatrix(object), coverage)
	coverage.Subchecks = append(coverage.Subchecks, PlanAuditSubchecks(docs, Unit{})...)
	for _, want := range []struct{ key, status, text string }{
		{"core_object_number", "checked", "表二 02"},
		{"core_classification_date", "issue_found", "2026-09-04，未载明独立定级日期"},
		{"report_construction_month", "issue_found", "缺失系统建设年月"},
		{filingBranchPrefix + "grading_09_status", "insufficient_evidence", "浙江省统计局"},
		{interconnectionConsistencyField, "checked", ""},
		{"form_report_technology_usage", "checked", ""},
		{"filing_report_data_pair", "checked", "数据名称"},
	} {
		if !slices.ContainsFunc(coverage.Subchecks, func(s AuditSubcheck) bool {
			return s.Key == want.key && s.Status == want.status && strings.Contains(s.Message, want.text)
		}) {
			t.Errorf("%s 未形成证据支持的 %s 结论", want.key, want.status)
		}
	}
}

// TestPositiveSemanticReceiptCompatibility 用途 兼容显式通过的旧引文字段，拦截改写引文和真实待核。
// 参数 t 为测试上下文。
// 返回值 无。
func TestPositiveSemanticReceiptCompatibility(t *testing.T) {
	const key = "report_data_processing"
	doc := Document{AttachmentID: "r", FileName: "报告.docx", Kind: report, Lines: wordLines([]string{
		"R04 承载数据", "数据处理活动包含存储和使用。",
	})}
	job := semanticJob{owner: "a", compact: true, bundle: bundleE, docs: []Document{doc}, checks: []checkpointRegistration{
		{carriedDataRuleID, key, aiSemantic, bundleE, onReport, "R04-07"},
	}}
	job.sources = (&DeepSeek{}).semanticSources(doc, job.owner)
	for _, tc := range []struct{ status, quote, want string }{
		{"checked", "数据处理活动包含存储和使用", "pass"},
		{"checked", "数据处理活动包含对外交换", "manual"},
		{"manual", "数据处理活动包含存储和使用", "manual"},
	} {
		raw, err := json.Marshal(map[string]any{"checks": map[string]any{key: map[string]any{
			"status": tc.status, "evidence": []map[string]string{{"sourceId": job.sources[1].Prompt.ID, "quote": tc.quote}},
		}}})
		if err != nil {
			t.Fatal(err)
		}
		var reply semanticReply
		if err = json.Unmarshal(raw, &reply); err != nil {
			t.Fatal(err)
		}
		r := semanticJobReceipts(job, reply)[0].result
		if r.Status != tc.want || strings.Contains(r.Message, "已返回检查回执") {
			t.Errorf("状态或业务说明不符：%+v", r)
		}
	}
}
