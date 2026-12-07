package filingaudit

import (
	"encoding/json"
	"strings"
	"testing"
)

// TestReviewTraceRecordsRequestedFieldsAndStructuredResponse 验证实际回包只保留允许的结构化摘要。
// 参数 t 为本地测试上下文。
// 返回值 无。
func TestReviewTraceRecordsRequestedFieldsAndStructuredResponse(t *testing.T) {
	trace := &ModelCallTrace{}
	input := `{"rules":[{"ruleId":"classification_date"}],"sources":[{"sourceId":"S1","text":"SENSITIVE_SOURCE"}],
		"pendingChecks":[{"ruleId":"classification_date","field":"filing_form_dates","scopeKey":"a-scope",
			"title":"备案表定级时间与填表日期","action":"field","sourceIds":["S1","SENSITIVE_SOURCE"]},
			{"ruleId":"classification_date","title":"定级时间","action":"cross_material"},
			{"ruleId":"SECRET_UNKNOWN_RULE","title":"SECRET_UNKNOWN_RULE","action":"field"}]}`
	if !readUsageEvidenceScope(input, trace) {
		t.Fatal("结构化审核输入没有记录")
	}
	usage := Usage{Trace: trace, Stage: ReviewingMaterials}
	usage.captureModelReviewResponse([]byte(`{"items":[{"ruleId":"classification_date","status":"fail",
		"message":"SENSITIVE_MESSAGE","findings":[{"field":"filing_form_dates","kind":"defect",
		"text":"SENSITIVE_DOCUMENT"},{"field":"SENSITIVE_UNKNOWN_FIELD","kind":"pending"}]},
		{"ruleId":"protection_level","status":"pass"}]}`))

	data, err := json.Marshal(trace)
	if err != nil {
		t.Fatal(err)
	}
	got := string(data)
	for _, want := range []string{
		`"pendingChecks":[{"ruleId":"classification_date","field":"filing_form_dates","scopeKey":"a-scope","title":"备案表定级时间与填表日期","action":"field","sourceIds":["S1"]}`,
		`{"ruleId":"classification_date","title":"定级时间","action":"cross_material"}`,
		`"returned":[{"ruleId":"classification_date","status":"fail","findingCount":2}`,
		`"field":"filing_form_dates","status":"fail","kind":"defect","findingCount":1`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("跟踪缺少 %s，实际 %s", want, got)
		}
	}
	if strings.Contains(got, "SENSITIVE") || strings.Contains(got, "SECRET") ||
		strings.Contains(got, "protection_level") {
		t.Errorf("跟踪保存了未经筛选的信息：%s", got)
	}
}

// TestReviewTraceCapturesVisionStatusWithoutImageText 验证视觉回包只保留回执类型。
// 参数 t 为本地测试上下文。
// 返回值 无。
func TestReviewTraceCapturesVisionStatusWithoutImageText(t *testing.T) {
	trace := &ModelCallTrace{RuleIDs: []string{"assets"}}
	usage := Usage{Trace: trace, Stage: ObservingImages}
	usage.captureModelReviewResponse([]byte(`{"status":"partial","value":"SENSITIVE_IMAGE_TEXT"}`))
	data, err := json.Marshal(trace)
	if err != nil {
		t.Fatal(err)
	}
	if got := string(data); !strings.Contains(got, `"returned":[{"ruleId":"assets","status":"partial"}]`) ||
		strings.Contains(got, "SENSITIVE") {
		t.Errorf("视觉回执只应保留审核规则与允许的状态，实际 %s", got)
	}
}

// TestReviewTraceCapturesCrossMaterialReceipts 验证单件和跨材料两类回执均保存且可区分。
// 参数 t 为本地测试上下文。
// 返回值 无。
func TestReviewTraceCapturesCrossMaterialReceipts(t *testing.T) {
	trace := &ModelCallTrace{RuleIDs: []string{"assets"}}
	usage := Usage{Trace: trace, Stage: ComparingMaterials}
	usage.captureModelReviewResponse([]byte(`{"items":[{"ruleId":"assets","status":"pass"}],
		"comparisons":[{"ruleId":"assets","status":"conflict","message":"SENSITIVE_COMPARISON"}]}`))
	if len(trace.Returned) != 2 || trace.Returned[0].Status != "pass" ||
		trace.Returned[1].Status != "conflict" || trace.Returned[1].Action != "cross_material" {
		t.Errorf("应区分单件结果与比较结果，实际 %+v", trace.Returned)
	}
}
