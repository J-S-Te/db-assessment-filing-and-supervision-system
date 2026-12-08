package filingaudit

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

const exampleSemanticRequest = `{
    "semanticBundle":"A","objectId":"O0011223344556677",
    "checkpoints":[
        {"RuleID":"classification_date","CheckpointID":"report_classification_date","Mode":"AI_EXTRACT","Bundle":"A","ReportCheck":"R14"},
        {"RuleID":"responsible_entity","CheckpointID":"report_builder","Mode":"AI_SEMANTIC","Bundle":"A","ReportCheck":"R01-02"},
        {"RuleID":"responsible_entity","CheckpointID":"report_duty_unit","Mode":"AI_SEMANTIC","Bundle":"A","ReportCheck":"R05-01"}
    ],
    "sources":[{"sourceId":"Ssample1","text":"合成原文"},{"sourceId":"Ssample2","text":"合成原文二"}]
}`

const exampleSemanticReply = `{
    "facts":{"report_classification_date":[{"block_id":"Ssample1","extracted_value":"合成敏感内容","exact_quote":"合成原文"}]},
    "checks":{"report_builder":{"status":"manual","evidence":[{"block_id":"Ssample2","exact_quote":"合成原文二"}],
        "findings":[{"evidence":[{"block_id":"Soutside","exact_quote":"合成无关原文"}]}]}},
    "passed_codes":["report_duty_unit","report_duty_unit","not_requested"]
}`

// TestStrictSemanticTraceCapturesWireAndRawReceipts 用途 核对真正送审的检查点和实际回包字段分开记账。
// 参数 t 为带合成材料来源和供应商回包的本地测试。
// 返回值 无。
func TestStrictSemanticTraceCapturesWireAndRawReceipts(t *testing.T) {
	trace := &ModelCallTrace{}
	if !readUsageEvidenceScope(exampleSemanticRequest, trace) || len(trace.PendingChecks) != 3 {
		t.Fatalf("严格请求应记录三个实际送审检查点：%+v", trace)
	}
	if check := trace.PendingChecks[0]; check.RuleID != "classification_date" || check.Field != "report_classification_date" {
		t.Fatalf("原始检查点应保持其规则和字段：%+v", check)
	}
	usage := Usage{Stage: ReviewingMaterials, Trace: trace}
	usage.captureModelReviewResponse([]byte(exampleSemanticReply))
	if got := len(trace.Returned); got != 3 {
		t.Fatalf("事实、判断及通过代码应分别归属实际送审字段，实际 %d", got)
	}
	wire, err := json.Marshal(trace)
	if err != nil || !slices.Equal(trace.RuleIDs, []string{"classification_date", "responsible_entity"}) ||
		strings.Contains(string(wire), "合成敏感内容") || strings.Contains(string(wire), "Soutside") {
		t.Fatalf("台账只能保存可公开的范围和本次来源编号：%s，%v", wire, err)
	}
}

// TestStrictSemanticTraceRestoresHistoricalContent 用途 兼容只有脱敏正文的历史物理请求。
// 参数 t 为包含完整和不完整正文的合成测试。
// 返回值 无。
func TestStrictSemanticTraceRestoresHistoricalContent(t *testing.T) {
	content := ModelCallContent{Request: []ModelCallMessage{{Role: "user", Text: exampleSemanticRequest}},
		Response: exampleSemanticReply}
	trace := ModelCallTrace{CallID: "old-call", RequestSentUnixMS: 1000}
	if !trace.RestoreSemanticContent(&content) || trace.CallID != "old-call" || trace.RequestSentUnixMS != 1000 ||
		trace.SemanticBundle != "A" || trace.ObjectID != "O0011223344556677" || len(trace.Returned) != 3 {
		t.Fatalf("历史摘要应保留实发凭证及严格协议字段：%+v", trace)
	}
	for i, expected := range []struct {
		category, reported, source string
	}{
		{"facts", "", "Ssample1"}, {"checks", "manual", "Ssample2"}, {"passed_codes", "pass", ""},
	} {
		result := trace.Returned[i]
		if result.Status != "returned" || result.ReceiptType != expected.category || result.ReportedStatus != expected.reported ||
			strings.Join(result.SourceIDs, ",") != expected.source {
			t.Fatalf("不能把供应商回包视为已经验收：%+v", result)
		}
	}
	if trace.RestoreSemanticContent(&content) {
		t.Fatal("已有摘要的请求不得再次执行历史补录")
	}
	var incomplete ModelCallTrace
	content.ResponseTruncated = true
	if !incomplete.RestoreSemanticContent(&content) || len(incomplete.PendingChecks) != 3 ||
		len(incomplete.Returned) != 0 || !incomplete.DetailTruncated {
		t.Fatalf("留存回包截断时只还原实发字段：%+v", incomplete)
	}
	var missing ModelCallTrace
	content.RequestTruncated = true
	if missing.RestoreSemanticContent(&content) || len(missing.PendingChecks) != 0 || len(missing.Returned) != 0 {
		t.Fatalf("留存请求截断时不得推断发送及返回：%+v", missing)
	}
}

// TestStrictSemanticTraceCapturesSubsystemCandidatePairs 用途 将 C 包行候选与物理发出的检查动作关联。
// 参数 t 为仅包含两列候选编号的严格请求及模型原始回包。
// 返回值 无。
func TestStrictSemanticTraceCapturesSubsystemCandidatePairs(t *testing.T) {
	payload := `{"semanticBundle":"C","objectId":"O0011223344556677",
		"subsystem_candidates":[["Sname1","Sfun1"]],
		"sources":[{"sourceId":"Sname1"},{"sourceId":"Sfun1"}]}`
	trace := &ModelCallTrace{}
	if !readUsageEvidenceScope(payload, trace) || len(trace.PendingChecks) != 1 ||
		trace.PendingChecks[0].Field != reportSubsystemRowField ||
		!slices.Equal(trace.PendingChecks[0].SourceIDs, []string{"Sname1", "Sfun1"}) {
		t.Fatalf("候选位置应归到本次实际送审的行检查：%+v", trace)
	}
	usage := Usage{Stage: ReviewingMaterials, Trace: trace}
	usage.captureModelReviewResponse([]byte(`{"subsystem_rows":[["Sname1","Sfun1"],["Sforged","Sfun1"]]}`))
	if len(trace.Returned) != 1 || trace.Returned[0].ReceiptType != "subsystem_rows" ||
		!slices.Equal(trace.Returned[0].SourceIDs, []string{"Sname1", "Sfun1"}) {
		t.Fatalf("只可公开回包中本次实发的真实来源编号：%+v", trace.Returned)
	}
}
