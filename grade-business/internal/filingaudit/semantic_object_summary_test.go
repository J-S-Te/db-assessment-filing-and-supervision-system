package filingaudit

import (
	"bytes"
	"encoding/json"
	"testing"
)

// TestSemanticBundlesShareCurrentObjectSummary 用途 验证五个语义章节包共享同对象脱敏的基础摘要。
// 参数 t 为合成定级报告和模型请求编码的测试上下文。
// 返回值 无，某包缺少摘要、互相变化或把摘要当作原件时失败。
func TestSemanticBundlesShareCurrentObjectSummary(t *testing.T) {
	doc := Document{AttachmentID: "report", FileName: "报告.docx", Kind: report,
		Lines: []Line{{Location: "第 1 段", Text: "R14 定级结论"},
			{Location: "第 2 段", Text: "定级对象名称：样例业务系统"},
			{Location: "第 3 段", Text: "定级对象编号：260001"},
			{Location: "第 4 段", Text: "责任单位：合成单位"},
			{Location: "第 5 段", Text: "最终安全保护等级：第二级"},
			{Location: "第 6 段", Text: "R03 承载业务情况"},
			{Location: "第 7 段", Text: "本系统提供医保线上结算服务。"}}}
	model := &DeepSeek{config: defaultDeepSeekConfig()}
	var first json.RawMessage
	for _, bundle := range []checkpointBundle{bundleA, bundleB, bundleC, bundleD, bundleE} {
		body, err := model.semanticJobWire(semanticJob{bundle: bundle, docs: []Document{doc}, compact: true}, Unit{})
		if err != nil {
			t.Fatal(err)
		}
		var wire completionInput
		if err := json.Unmarshal(body, &wire); err != nil {
			t.Fatal(err)
		}
		var payload struct {
			Summary json.RawMessage `json:"object_summary"`
		}
		if err := json.Unmarshal([]byte(wire.Messages[1].Content.(string)), &payload); err != nil {
			t.Fatal(err)
		}
		if !bytes.Contains(payload.Summary, []byte("样例业务系统")) ||
			!bytes.Contains(payload.Summary, []byte("protectionLevel")) ||
			!bytes.Contains(payload.Summary, []byte("objectNumber")) ||
			!bytes.Contains(payload.Summary, []byte("unitName")) ||
			!bytes.Contains(payload.Summary, []byte("businessSummary")) ||
			!bytes.Contains(payload.Summary, []byte("260001")) ||
			!bytes.Contains(payload.Summary, []byte("合成单位")) ||
			!bytes.Contains(payload.Summary, []byte("医保线上结算")) {
			t.Fatalf("%s 的摘要缺少当前对象或等级：%s", bundle, payload.Summary)
		}
		if first == nil {
			first = payload.Summary
		} else if !bytes.Equal(payload.Summary, first) {
			t.Fatalf("%s 的全局特征与其他包不同", bundle)
		}
	}
	if got := buildSemanticObjectSummary([]Document{doc, doc}); got != nil {
		t.Fatal("无法证明同对象的多份报告不应生成全局摘要")
	}
}
