package filingaudit

import (
	"encoding/json"
	"strings"
	"testing"
)

// TestSemanticManualDescriptionUsesVerifiedOriginal 用途 验证独立待核说明只使用同对象的真实出处。
// 参数 t 为包含待核说明、通过码、提取事实和错误引文的测试上下文。
// 返回值 无，兄弟回执被降级、说明泄漏密钥或待核出处失真时失败。
func TestSemanticManualDescriptionUsesVerifiedOriginal(t *testing.T) {
	const manual, passed, extracted = "service_impact_reason", "service_impact_subject", "business_subject"
	doc := Document{Kind: report, AttachmentID: "r", FileName: "合成报告.docx",
		Lines: wordLines([]string{
			"R07 业务信息受到破坏时所侵害客体的确定",
			"所侵害的客体是社会秩序、公共利益。",
			"R11 系统服务受到破坏时所侵害客体的确定",
			"服务中断会影响公民合法权益。",
			"R12 系统服务受到破坏时的侵害程度",
			"上述服务后果表现为一般损害。",
		})}
	job := semanticJob{compact: true, owner: "object", docs: []Document{doc}, bundle: bundleD,
		checks: []checkpointRegistration{
			{"protection_level", manual, aiSemantic, bundleD, onReport, "R12-02"},
			{"protection_level", passed, aiSemantic, bundleD, onReport, "R11-02"},
			{"protection_level", extracted, aiExtract, bundleD, onReport, "R07"},
		}}
	job.sources = (&DeepSeek{productionSemantic: true}).semanticSources(doc, job.owner)
	src := job.sources[5]
	truth := true
	const description = "需核对中断持续时间。 Bearer abcdefghijklmnop"
	business := job.sources[1]
	for _, tc := range []struct {
		name, source, quote string
		wantNote            bool
	}{
		{"同对象同章节", src.Prompt.ID, src.Prompt.Text, true},
		{"其他轴实际原文", business.Prompt.ID, business.Prompt.Text, false},
		{"伪造原文", src.Prompt.ID, "报告没有记录的句子", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data, err := json.Marshal(map[string]any{
				"passed_codes": []string{manual, passed},
				"facts": map[string]any{extracted: []semanticFact{
					{"社会秩序", &truth, business.Prompt.Text, business.Prompt.ID},
				}},
				"checks": map[string]any{manual: map[string]any{
					"status": "manual", "findings": []any{map[string]any{
						"kind": "pending", "field": manual, "checkKey": manual, "description": description,
						"evidence": []semanticQuote{{BlockID: tc.source, ExactQuote: tc.quote}},
					}},
				}},
			})
			if err != nil {
				t.Fatal(err)
			}
			reply, ok := readSemanticReply(data, true)
			if !ok {
				t.Fatal("合法 JSON 回执不可视为整包错误")
			}
			receipts := semanticJobReceipts(job, reply)
			item := receipts[0].result
			if item.Status != "manual" || receipts[0].absent ||
				receipts[1].result.Status != "pass" || receipts[2].result.Status != "pass" {
				t.Fatalf("独立回执状态异常：%+v", receipts)
			}
			if hasNote := strings.Contains(item.Message, "需核对中断持续时间"); hasNote != tc.wantNote ||
				strings.Contains(item.Message, "abcdefghijklmnop") {
				t.Fatalf("待核说明与真实证据范围不符：%+v", item)
			}
			if !tc.wantNote {
				return
			}
			var coverage Coverage
			_, err = reconcileSemanticJobs([]semanticJob{job}, []semanticOutcome{{receipts: receipts}}, &coverage, true)
			if err != nil || len(coverage.Gaps) != 1 || coverage.Gaps[0].Kind != GapKindFieldUnverified ||
				coverage.Gaps[0].SubcheckKey != manual || coverage.Gaps[0].Location != src.Ref.Location {
				t.Fatalf("仅应发布可定位的当前检查点待核：%+v，%v", coverage.Gaps, err)
			}
			if len(item.Evidence) != 1 || item.Evidence[0].Quote != src.Prompt.Text ||
				!hasPhysicalReviewLocation(item.Evidence[0]) {
				t.Fatalf("应保留事实原文与真实位置：%+v", item.Evidence)
			}
		})
	}
}
