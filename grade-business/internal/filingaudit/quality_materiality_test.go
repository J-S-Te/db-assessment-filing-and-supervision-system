package filingaudit

import (
	"encoding/json"
	"slices"
	"testing"
)

// TestQualityPublicationRequiresMaterialEvidence 用途 验证终审拦截文风噪音并保留四类有据问题。
// 参数 t 为 Go 测试上下文。
// 返回值 无。
func TestQualityPublicationRequiresMaterialEvidence(t *testing.T) {
	doc := Document{AttachmentID: "form", FileName: "备案表.docx", Kind: form}
	first := doc.evidenceAt("第 1 段", "对外服务应配备3台服务器")
	second := doc.evidenceAt("第 2 段", "对外服务配备5台服务器")
	pair := []Evidence{first, second}
	testCases := []struct {
		name, category, kind, message, wrong, correct, alternative string
		refs                                                       []Evidence
		wantKeep                                                   bool
	}{
		{name: "主观细化", category: "business_description", kind: "unclear",
			message: "业务描述略显笼统，建议进一步细化操作流程", refs: pair[:1]},
		{name: "重复模板噪音", category: "text", kind: "duplicate",
			message: "同一句在两处重复出现", refs: pair[:1]},
		{name: "事实冲突缺一侧", category: "system_description", kind: "fact_conflict",
			message: "服务器数量前后相差2台", refs: pair[:1]},
		{name: "事实冲突同一句反复引用", category: "system_description", kind: "fact_conflict",
			message: "服务器数量前后相差2台", refs: []Evidence{first, first}},
		{name: "事实冲突有双边证据", category: "system_description", kind: "fact_conflict",
			message: "服务器数量前后相差2台", refs: pair, wantKeep: true},
		{name: "错字和修订均可核对", category: "text", kind: "spelling_error",
			message: "数据库服物器的物应改为务", wrong: "服物器", correct: "服务器",
			refs: []Evidence{doc.evidenceAt("第 3 段", "数据库服物器")}, wantKeep: true},
		{name: "英文技术名称错字", category: "text", kind: "spelling_error", message: "服务模式缩写写错",
			wrong: "laaS", correct: "IaaS", refs: []Evidence{doc.evidenceAt("第 4 段", "laaS 服务")}, wantKeep: true},
		{name: "资本化与连字符", category: "text", kind: "spelling_error", message: "统一无线协议拼写",
			wrong: "WIFI", correct: "Wi-Fi", refs: []Evidence{doc.evidenceAt("第 5 段", "采用WIFI连接")}},
		{name: "未引用错词", category: "text", kind: "spelling_error", message: "纸面数字有错",
			wrong: "服物器", correct: "服务器", refs: pair[:1]},
		{name: "标准编号误引", category: "text", kind: "citation_error", message: "正文引用错一位编号",
			wrong: "GB/T 28021-2019", correct: "GB/T 28022-2019",
			refs: []Evidence{doc.evidenceAt("第 6 段", "参照 GB/T 28021-2019")}, wantKeep: true},
		{name: "只有文风评价", category: "text", kind: "material_ambiguity", message: "语序可再调整",
			wrong: "应配备", refs: pair[:1]},
		{name: "严重歧义有两种意思", category: "text", kind: "material_ambiguity",
			message: "六台是合计还是各机房数量",
			wrong:   "两个机房配备六台", correct: "两个机房共配备六台", alternative: "每个机房配备六台",
			refs: []Evidence{doc.evidenceAt("第 7 段", "两个机房配备六台服务器")}, wantKeep: true},
		{name: "仅有词汇不同但没有互斥事实", category: "system_description", kind: "inconsistent",
			message: "术语前后不一致", refs: pair[:1]},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			payload := map[string]any{"category": tc.category, "type": tc.kind, "severity": "advisory",
				"message": tc.message, "wrong": tc.wrong, "correct": tc.correct, "alternative": tc.alternative,
				"evidence": tc.refs}
			quality := decodeMaterialQualityFixture(t, payload)
			coverage := &Coverage{Quality: &QualityReview{Status: "complete", Findings: []QualityFinding{quality}}}
			result := BuildAuditConclusions(coverage, nil, doc)
			if (len(result) != 0) != tc.wantKeep || (len(coverage.Quality.Findings) != 0) != tc.wantKeep {
				t.Fatalf("期望保留=%t，实际发布=%+v", tc.wantKeep, result)
			}
		})
	}
}

// decodeMaterialQualityFixture 用途 构造与持久化质量回执相同的测试数据。
// 参数 t、payload 为测试上下文及模拟质量意见的 JSON 字段。
// 返回值 解码后的质量意见。失败时终止本测试。
func decodeMaterialQualityFixture(t *testing.T, payload map[string]any) QualityFinding {
	t.Helper()
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	var finding QualityFinding
	if err := json.Unmarshal(raw, &finding); err != nil {
		t.Fatal(err)
	}
	return finding
}

// TestQualityPublicationPreservesIndependentSpellingFinding 用途 验证跨审核域归并不吞掉错字结论。
// 参数 t 为 Go 测试上下文。
// 返回值 无。
func TestQualityPublicationPreservesIndependentSpellingFinding(t *testing.T) {
	doc := Document{AttachmentID: "report", FileName: "报告.docx", Kind: report}
	ref := doc.evidenceAt("第 10 段", "服务器区部署应用服务器和数据库服物器")
	coverage := &Coverage{
		Subchecks: []AuditSubcheck{
			{RuleID: "unit_information", Key: "filing_unit_type_selection", Title: "单位类型勾选",
				Message: "单位类型缺少可定位的实际勾选依据", Status: "insufficient_evidence"},
		},
		Quality: &QualityReview{Findings: []QualityFinding{
			{Category: "text", Type: "spelling_error", Severity: "advisory", Message: "服物器应为服务器",
				Wrong: "服物器", Correct: "服务器", Evidence: []Evidence{ref}},
		}},
	}
	result := BuildAuditConclusions(coverage, nil, doc)
	if !slices.ContainsFunc(result, func(item AuditConclusion) bool {
		return item.Conclusion == "attention" && item.Title == "文字质量" && item.Quality &&
			len(item.Evidence) == 1 && item.Evidence[0].Quote == ref.Quote
	}) || !slices.ContainsFunc(result, func(item AuditConclusion) bool {
		return item.Conclusion == "pending" && item.CheckKey == "filing_unit_type_selection"
	}) {
		t.Fatalf("错字与单位类型待核应独立发布：%+v", result)
	}
}
