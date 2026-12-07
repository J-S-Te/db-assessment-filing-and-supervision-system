package filingaudit

import (
	"slices"
	"strings"
	"testing"
)

// TestReviewProfileCoversRules 验证审核档案指纹包含规则口径，且同一输入保持稳定。
func TestReviewProfileCoversRules(t *testing.T) {
	config := DeepSeekConfig{Model: "test-model", TimeoutSeconds: 30}
	model := newDeepSeek(config, "test-key")
	base := model.profileWithRules(catalog)
	if base == "" || !strings.HasPrefix(base, "deepseek-") {
		t.Fatalf("档案指纹无效：%q", base)
	}
	if model.profileWithRules(catalog) != base {
		t.Fatal("同一配置的档案指纹不稳定")
	}
	changed := slices.Clone(catalog)
	changed[3].Method += "（测试补充口径）"
	if model.profileWithRules(changed) == base {
		t.Error("规则口径变化后模型档案指纹未变化")
	}
}

// TestReviewPromptMaterialIncludesSpecialtyPrompts 验证专项提示进入档案指纹材料。
func TestReviewPromptMaterialIncludesSpecialtyPrompts(t *testing.T) {
	material := reviewPromptMaterial()
	for _, prompt := range []string{
		auditSystemPrompt, filingFormReviewPrompt, filingIndustryPrompt, classificationReportReviewPrompt,
	} {
		if !strings.Contains(material, prompt) {
			t.Error("档案指纹材料缺少正式提示文本")
		}
	}
}
