package filingaudit

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestReviewQualityKeepsValidatedFindings 用途 验证语义质量回包只保留可回查的原件意见。
func TestReviewQualityKeepsValidatedFindings(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(visualCompletionFixture(`{"findings":[{"category":"text","type":"typo","severity":"advisory","message":"业务描述存在错别字","wrong":"挡案","correct":"档案","location":"正文段落","evidence":[{"fileName":"报告.docx","location":"正文段落","quote":"挡案业务描述"}]},{"category":"system_description","type":"unclear","severity":"advisory","message":"无法回查","evidence":[{"fileName":"报告.docx","location":"正文段落","quote":"不存在的原文"}]}]}`)))
	}))
	defer server.Close()
	config := defaultDeepSeekConfig()
	config.SemanticQuality = true
	model := newDeepSeek(config, "fixture-key")
	model.endpoint = server.URL
	report := auditFixture(report, "报告.docx", "挡案业务描述", "系统边界描述")
	review, err := model.ReviewQuality(t.Context(), []Document{report})
	if err != nil {
		t.Fatal(err)
	}
	if review.Status != "complete" || len(review.Findings) != 1 || review.Findings[0].Wrong != "挡案" ||
		len(review.Findings[0].Evidence) != 1 || review.Findings[0].Evidence[0].Quote != "挡案业务描述" {
		t.Fatalf("质量意见应只保留可回查项：%+v", review)
	}
}

// TestReviewQualityDisabledDoesNotCall 用途 验证未启用语义质量时返回 disabled。
func TestReviewQualityDisabledDoesNotCall(t *testing.T) {
	model := newDeepSeek(defaultDeepSeekConfig(), "fixture-key")
	review, err := model.ReviewQuality(t.Context(), []Document{auditFixture(report, "报告.docx", "业务描述")})
	if err != nil || review.Status != "disabled" {
		t.Fatalf("未启用时应跳过质量审核：%+v，%v", review, err)
	}
}

// TestReviewQualityNormalizesQuoteWhitespace 用途 验证引用存在标点/空白差异时仍能回查。
func TestReviewQualityNormalizesQuoteWhitespace(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(visualCompletionFixture(`{"findings":[{"category":"text","type":"duplicate","severity":"advisory","message":"重复文字","location":"正文段落","evidence":[{"fileName":"报告.docx","location":"正文段落","quote":"挡案业务描述"}]}]}`)))
	}))
	defer server.Close()
	config := defaultDeepSeekConfig()
	config.SemanticQuality = true
	model := newDeepSeek(config, "fixture-key")
	model.endpoint = server.URL
	report := auditFixture(report, "报告.docx", "挡案，业务描述")
	review, err := model.ReviewQuality(t.Context(), []Document{report})
	if err != nil || review.Status != "complete" || len(review.Findings) != 1 {
		t.Fatalf("标点差异引用应回查成功：%+v，%v", review, err)
	}
}

// TestReviewQualityFallsBackToActualLine 用途 验证模型给错位置时仍按原文回查并保留意见。
func TestReviewQualityFallsBackToActualLine(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(visualCompletionFixture(`{"findings":[{"category":"text","type":"typo","severity":"advisory","message":"错别字","location":"错误位置","evidence":[{"fileName":"报告.docx","location":"错误位置","quote":"挡案业务描述"}]}]}`)))
	}))
	defer server.Close()
	config := defaultDeepSeekConfig()
	config.SemanticQuality = true
	model := newDeepSeek(config, "fixture-key")
	model.endpoint = server.URL
	report := auditFixture(report, "报告.docx", "挡案业务描述")
	review, err := model.ReviewQuality(t.Context(), []Document{report})
	if err != nil || review.Status != "complete" || len(review.Findings) != 1 ||
		review.Findings[0].Evidence[0].Location != "正文段落" {
		t.Fatalf("错误位置应回落到实际原文行：%+v，%v", review, err)
	}
}

// TestQualityPromptUsesPublicCloudScope 用途 固定公有云包含政务云、表六位置不等于部署模式的口径。
func TestQualityPromptUsesPublicCloudScope(t *testing.T) {
	for _, want := range []string{"公有云", "包含政务云", "表六", "不是部署模式"} {
		if !strings.Contains(qualitySemanticPrompt, want) {
			t.Fatalf("质量提示词缺少云口径 %q", want)
		}
	}
}
