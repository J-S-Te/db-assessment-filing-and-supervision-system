package main

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"testing"

	"grade-business/internal/filingaudit"
)

// TestScoreCaseRequiresDistinctPublishedFindings 用途 验证同一结果不可重复算作两个埋雷。
// 参数 t 为本地评分测试上下文。
// 返回值 无。
func TestScoreCaseRequiresDistinctPublishedFindings(t *testing.T) {
	labels := expectation{MustHit: []expectedFinding{
		{ID: "broad", RuleID: "carried_data", Severity: defectLabel, Keywords: []string{"表六"}},
		{ID: "growth", RuleID: "carried_data", Severity: defectLabel, Keywords: []string{"月增长量"}},
		{ID: "unseen", RuleID: "carried_data", Severity: defectLabel, Keywords: []string{"重要数据"}},
		{ID: "typo", RuleID: "text", Severity: attentionLabel, RequiresModel: true},
	}}
	got := scoreCase("case_02", labels, []filingaudit.AuditConclusion{
		{ID: "growth", Conclusion: "defect", Reason: "表六月增长量缺失", RuleIDs: []string{"carried_data"}},
		{ID: "count", Conclusion: "defect", Reason: "表六万条栏空白", RuleIDs: []string{"carried_data"}},
		{ID: "severity", Conclusion: "pending", Reason: "涉及重要数据", RuleIDs: []string{"carried_data"}},
	})
	want := []string{"matched", "matched", "missed", "not_evaluated"}
	for index, state := range want {
		if got.Expectations[index].Result != state {
			t.Fatalf("第 %d 项结果错误：%+v", index, got.Expectations)
		}
	}
	if got.Expectations[0].MatchedConclusionID != "count" || got.Expectations[1].MatchedConclusionID != "growth" {
		t.Fatalf("应先给较窄的埋雷保留唯一匹配：%+v", got.Expectations)
	}
	if got.Verdict != "failed" || len(got.UnexpectedDefects) != 0 {
		t.Fatalf("缺陷命中与错误评分未正确拆分：%+v", got)
	}
}

// TestSummarizeSeparatesUntestedAndPositiveErrors 用途 验证明确缺陷召回率、正样本误报与未测项的分母。
// 参数 t 为本地报告汇总测试上下文。
// 返回值 无。
func TestSummarizeSeparatesUntestedAndPositiveErrors(t *testing.T) {
	zero := 0
	cases := []caseResult{
		scoreCase("case_01_positive", expectation{ExpectedMaxDefects: &zero}, []filingaudit.AuditConclusion{
			{ID: "false-positive", Conclusion: "defect", RuleIDs: []string{"seals"}, Reason: "误报"},
		}),
		scoreCase("case_02", expectation{MustHit: []expectedFinding{
			{ID: "hit", RuleID: "carried_data", Severity: defectLabel, Keywords: []string{"缺项"}},
			{ID: "miss", RuleID: "carried_data", Severity: defectLabel, Keywords: []string{"等级"}},
			{ID: "unseen", RuleID: "text", Severity: attentionLabel, RequiresModel: true},
		}}, []filingaudit.AuditConclusion{
			{ID: "found", Conclusion: "defect", RuleIDs: []string{"carried_data"}, Reason: "缺项"},
		}),
	}
	got := summarizeCases(cases)
	if got.HighSeverityRecall.Expected != 2 || got.HighSeverityRecall.Evaluated != 2 ||
		got.HighSeverityRecall.Matched != 1 || *got.HighSeverityRecall.Rate != 0.5 ||
		got.AdvisoryRecall.NotEvaluated != 1 || got.AdvisoryRecall.Rate != nil {
		t.Fatalf("召回率分母错误：%+v", got)
	}
	if got.PositiveCases != 1 || got.PositiveFalsePositiveCases != 1 ||
		*got.PositiveZeroFalsePositiveRate != 0 || got.ModelCalls != 0 {
		t.Fatalf("正样本误报率或调用统计错误：%+v", got)
	}
}

// TestScoreCaseMaximumCountsAllDefects 用途 验证缺陷总数上限同时约束已命中和未预期的缺陷。
// 参数 t 为本地评分测试上下文。
// 返回值 无。
func TestScoreCaseMaximumCountsAllDefects(t *testing.T) {
	maximum := 1
	got := scoreCase("case_02", expectation{ExpectedMaxDefects: &maximum, MustHit: []expectedFinding{
		{ID: "planted", RuleID: "carried_data", Severity: defectLabel, CheckKey: "growth"},
	}}, []filingaudit.AuditConclusion{
		{ID: "found", CheckKey: "growth", Conclusion: "defect", RuleIDs: []string{"carried_data"}},
		{ID: "surplus", CheckKey: "network", Conclusion: "defect", RuleIDs: []string{"assets"}},
	})
	if got.Expectations[0].Result != "matched" || got.Verdict != "failed" || len(got.UnexpectedDefects) != 1 {
		t.Fatalf("缺陷总数超限时应保留命中详情并判失败：%+v", got)
	}
}

// TestRunSuiteAuditsPublishedDateFinding 用途 以真实 Word 构造和目录遍历验证日期缺陷可进入评分。
// 参数 t 为拥有独立临时目录的集成测试上下文。
// 返回值 无。
func TestRunSuiteAuditsPublishedDateFinding(t *testing.T) {
	suite := t.TempDir()
	caseDir := filepath.Join(suite, "case_time")
	if err := os.Mkdir(caseDir, 0700); err != nil {
		t.Fatal(err)
	}
	writeSyntheticDOCX(t, filepath.Join(caseDir, "备案表.docx"),
		`<w:p><w:r><w:t>表三（1/1）定级对象定级情况</w:t></w:r></w:p>
		<w:tbl>
		<w:tr><w:tc><w:p><w:r><w:t>定级时间</w:t></w:r></w:p></w:tc>
		<w:tc><w:p><w:r><w:t>2026年11月4日</w:t></w:r></w:p></w:tc></w:tr>
		<w:tr><w:tc><w:p><w:r><w:t>填表日期</w:t></w:r></w:p></w:tc>
		<w:tc><w:p><w:r><w:t>2026年11月3日</w:t></w:r></w:p></w:tc></w:tr>
		</w:tbl>`)
	writeSyntheticDOCX(t, filepath.Join(caseDir, "定级报告.docx"),
		`<w:p><w:r><w:t>测试系统网络安全等级保护定级报告</w:t></w:r></w:p>`)
	labels := []byte(`{"must_hit":[{"id":"dates","rule_id":"classification_date","severity":"明确缺陷",
		"keywords":["定级时间","填表日期","不一致"]}]}`)
	if err := os.WriteFile(filepath.Join(caseDir, "expected.json"), labels, 0600); err != nil {
		t.Fatal(err)
	}
	asOf, err := reviewDate("2026-12-10")
	if err != nil {
		t.Fatal(err)
	}
	got, err := runSuite(t.Context(), suite, asOf, 2)
	if err != nil {
		t.Fatal(err)
	}
	item := got.Cases[0]
	if item.Expectations[0].Result != "matched" || got.Summary.ModelCalls != 0 ||
		got.Mode != "offline_production_local_rules" || got.MatrixDigest == "" {
		t.Fatalf("实际日期缺陷未进入本地终态评分：%+v", item.Expectations)
	}
}

// writeSyntheticDOCX 用途 创建正式正文解析器可读取的最小合成文档。
// 参数 t 为写入出错时的测试上下文，name 为文件名，markup 为合成 Word 正文节点。
// 返回值 无。
func writeSyntheticDOCX(t *testing.T, name, markup string) {
	t.Helper()
	var data bytes.Buffer
	doc := zip.NewWriter(&data)
	part, err := doc.Create("word/document.xml")
	if err != nil {
		t.Fatal(err)
	}
	_, err = io.WriteString(part, `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>`+
		markup+`</w:body></w:document>`)
	if err != nil {
		t.Fatal(err)
	}
	if err := doc.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, data.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
}

// TestScoreWithModelOutcome 用途 验证文字质量回执的规则匹配与未执行阶段的计分。
// 参数 t 为本地评分测试上下文。
// 返回值 无。
func TestScoreWithModelOutcome(t *testing.T) {
	labels := expectation{MustHit: []expectedFinding{
		{ID: "typo", RuleID: "text", Severity: attentionLabel, Keywords: []string{"错别字"}, RequiresModel: true},
		{ID: "semantic", RuleID: "assets", Severity: defectLabel, Keywords: []string{"边界"}, RequiresModel: true},
	}}
	quality := filingaudit.AuditConclusion{
		ID: "quality:1", Conclusion: "attention", Quality: true, Title: "文字质量", Reason: "存在错别字",
	}
	got := scoreCaseWithModel("case_05", labels, []filingaudit.AuditConclusion{quality}, phaseReceipt{
		Semantic: "partial", Quality: "complete",
	})
	if got.Expectations[0].Result != "matched" || got.Expectations[1].Result != "not_evaluated" ||
		got.Verdict != "partial" {
		t.Fatalf("模型阶段应按各自回执评测：%+v", got.Expectations)
	}
}

// TestVerifiedGeneratedRejectsWrongDigest 用途 验证文件与清单不符时拒绝进入模型阶段。
// 参数 t 为独立临时样本测试上下文。
// 返回值 无。
func TestVerifiedGeneratedRejectsWrongDigest(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"备案表.docx", "定级报告.docx"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("original"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	bad := []byte(`{"generated_sha256":{"备案表.docx":"bad","定级报告.docx":"bad"}}`)
	if err := os.WriteFile(filepath.Join(dir, "generated.json"), bad, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := verifiedGenerated(dir); err == nil {
		t.Fatal("散列不符时应拒绝出站")
	}
}

// TestTextOnlyConfigSeparateCredentialAndDisableVision 用途 确认复制出的运行配置关闭图像且剥离凭据。
// 参数 t 为使用虚拟本地配置的测试上下文。
// 返回值 无。
func TestTextOnlyConfigSeparateCredentialAndDisableVision(t *testing.T) {
	t.Setenv("DEEPSEEK_API_KEY", "")
	file := filepath.Join(t.TempDir(), "provider.json")
	config := []byte(`{
		"api_key":"test-case-not-a-real-secret", "include_images":true,
		"vision_model":"test-vision", "vision_regions": [],
		"semantic_quality":false, "semantic_section_bundles":false
	}`)
	if err := os.WriteFile(file, config, 0600); err != nil {
		t.Fatal(err)
	}
	wire, key, err := textOnlyConfig(file)
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]json.RawMessage
	if err := json.Unmarshal(wire, &got); err != nil {
		t.Fatal(err)
	}
	if key != "test-case-not-a-real-secret" || got["api_key"] != nil ||
		got["vision_model"] != nil || got["vision_regions"] != nil ||
		string(got["include_images"]) != "false" ||
		string(got["semantic_quality"]) != "true" ||
		string(got["semantic_section_bundles"]) != "true" {
		t.Fatal("派生配置必须独立保存内存凭据、关闭图片并置备文本模型阶段")
	}
}

// TestTextQualityScoreUsesSpecificOriginalQuote 用途 验证文字质量回执短写错词时可用真实引文评分。
// 参数 t 为评分回归上下文。
// 返回值 无。
func TestTextQualityScoreUsesSpecificOriginalQuote(t *testing.T) {
	label := expectedFinding{RuleID: "text", Severity: attentionLabel, Keywords: []string{"数据库服物器"}}
	result := filingaudit.AuditConclusion{
		Title: "文字质量", Conclusion: "attention", Quality: true,
		Reason:   "“服物器”应为“服务器”。",
		Evidence: []filingaudit.Evidence{{Location: "第 10 段", Quote: "数据库服物器", Kind: "text"}},
	}
	if !findingMatches(label, result) {
		t.Fatal("已按原文命中的术语错字应计分")
	}
	result.Evidence[0].Quote = "数据库服务器"
	if findingMatches(label, result) {
		t.Fatal("没有指定错词原文的结论不能计分")
	}
}
