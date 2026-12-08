package filingaudit

import (
	"fmt"
	"strings"
	"testing"
)

// TestBundleCReplyRecoversQuotedEvidence 用途 验证 C 包的长引文经格式恢复后仍以实际原件为准。
// 参数 t 为覆盖裸引号、围栏和来源校验的测试上下文。
// 返回值 无，引文丢失或错误证据通过时测试失败。
func TestBundleCReplyRecoversQuotedEvidence(t *testing.T) {
	const key = "report_business_functions"
	const quote = `窗口接收申请并通过"统一受理系统"校验材料，校验结果交由专岗人员登记办理` +
		"，技术字段保留 ``` 标记，并把审核结果同步给办件查询服务。"
	doc := Document{AttachmentID: "r", FileName: "报告.docx", Kind: report,
		Lines: wordLines([]string{"R03 承载业务情况", quote})}
	spec := checkpointRegistration{"business_description", key, aiSemantic, bundleC, onReport, "R03-02"}
	job := semanticJob{owner: "a", compact: true, bundle: bundleC, docs: []Document{doc},
		checks: []checkpointRegistration{spec}, sources: (&DeepSeek{}).semanticSources(doc, "a")}
	if len(job.sources) != 2 {
		t.Fatalf("预期收到标题和正文，实得 %d 条出处", len(job.sources))
	}
	for _, tc := range []struct{ name, source, want string }{
		{"送审原件", job.sources[1].Prompt.ID, "pass"},
		{"其他出处", "outside-bundle", "manual"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			object := fmt.Sprintf(
				`{"checks":{%q:{"status":"pass","evidence":[{"block_id":%q,"exact_quote":"%s"}]}}}`,
				key, tc.source, quote)
			raw := []byte("核对结果如下。\n```JSON\n" + object + "\n```\n本包完毕。")
			reply, ok := readSemanticReply(raw, true)
			evidence := reply.Checks[key].Evidence
			if !ok || len(evidence) != 1 || evidence[0].ExactQuote != quote {
				t.Fatalf("恢复后的引文需要与模型实际引文逐字一致：%+v", evidence)
			}
			if got := semanticJobReceipts(job, reply)[0].result.Status; got != tc.want {
				t.Fatalf("审核结果为 %q，预期 %q", got, tc.want)
			}
		})
	}
}

// TestCompactReplyRejectsAmbiguousObjects 用途 拒绝多份回执、截断回执和结构字段中的裸引号。
// 参数 t 为模型回包边界的测试上下文。
// 返回值 无，错误回包被接收时测试失败。
func TestCompactReplyRejectsAmbiguousObjects(t *testing.T) {
	const object = `{"checks":{"field":{"status":"pass","evidence":[{"block_id":"r","exact_quote":"普通原文"}]}}}`
	const fence = "```json\n" + object + "\n```"
	for _, tc := range []struct{ name, raw string }{
		{"多份围栏", fence + "\n" + fence},
		{"缺少对象结束符", strings.TrimSuffix(object, "}")},
		{"状态字段损坏", strings.Replace(object, `"pass"`, `"pa"s"s"`, 1)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, ok := readSemanticReply([]byte(tc.raw), true); ok {
				t.Fatal("歧义或损坏的回执应保留格式错误")
			}
		})
	}
}

// TestCompactReplyAcceptsInlineFence 用途 验证模型同一行的 JSON 围栏能保留显式回执。
// 参数 t 为单行围栏回包的测试上下文。
// 返回值 无，未读取到原始检查点时测试失败。
func TestCompactReplyAcceptsInlineFence(t *testing.T) {
	const raw = "```JSON " + `{"passed_codes":["report_business_functions"]}` + " ```"
	reply, ok := readSemanticReply([]byte(raw), true)
	if !ok || len(reply.PassedCodes) != 1 || reply.PassedCodes[0] != "report_business_functions" {
		t.Fatalf("同一行围栏应保留其中明确回复的通过码，实得 %v", reply.PassedCodes)
	}
}
