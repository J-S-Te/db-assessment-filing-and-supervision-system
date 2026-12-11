package filingaudit

import "testing"

// TestAdvisoryClassificationSeparatesSuggestions 用途 验证完善建议降为建议关注，硬事实冲突仍保持明确缺陷。
func TestAdvisoryClassificationSeparatesSuggestions(t *testing.T) {
	for _, text := range []string{
		"业务描述不够详尽，建议补充服务对象和业务范围。",
		"系统边界描述较简单，可进一步明确网络区域。",
		"模板格式建议优化，措辞可调整。",
	} {
		if !IsAdvisoryText(text) {
			t.Fatalf("建议性意见应识别为 advisory：%q", text)
		}
	}
	for _, text := range []string{
		"表二对象编号 260001 与报告 260002 不一致。",
		"表三未勾选安全保护等级，属于硬性字段缺失。",
		"报告最终等级为第三级，表三勾选第二级，前后矛盾。",
	} {
		if IsAdvisoryText(text) {
			t.Fatalf("明确事实冲突不得降为 advisory：%q", text)
		}
	}
}

// TestAdvisoryIssuePublishesAttention 用途 验证 advisory 问题进入统一结论的“建议关注”而非明确缺陷。
func TestAdvisoryIssuePublishesAttention(t *testing.T) {
	issue := Issue{ID: "advisory-issue", RuleID: "business_description", Kind: "advisory", Status: "pending",
		Source: "deepseek", Message: "业务描述建议补充服务对象和业务范围。", Evidence: []Evidence{{AttachmentID: "report", Location: "R03", Quote: "业务描述"}}}
	conclusions := BuildAuditConclusions(&Coverage{}, []Issue{issue})
	if len(conclusions) != 1 || conclusions[0].Conclusion != "attention" || !conclusions[0].Quality {
		t.Fatalf("advisory 应发布为建议关注：%+v", conclusions)
	}
}
