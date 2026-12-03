package filingaudit

import (
	"slices"
	"strings"
	"testing"
	"time"
)

// TestFilingDistrictCodeDigitCount 用途 验证表一 05 仅接受四位或六位数字。
// 参数 t 为备案表、定级报告及单位名录的合成测试上下文。
// 返回值 无。
func TestFilingDistrictCodeDigitCount(t *testing.T) {
	for _, item := range []struct {
		name, code, status, message string
	}{
		{"六位区划代码", "331004", "pass", ""},
		{"名录外四位代码", "9999", "pass", ""},
		{"保留全角数字的前导零", "０５７６", "pass", ""},
		{"四位带前导零", "0576", "pass", ""},
		{"五位数字", "33100", "fail", "必须是四位或六位数字"},
		{"七位数字", "1234567", "fail", "必须是四位或六位数字"},
		{"混入字母", "A12345", "fail", "必须是四位或六位数字"},
		{"只读到填表说明", "", "manual", "未提取到表一 05 行政区划代码"},
	} {
		t.Run(item.name, func(t *testing.T) {
			formDoc := auditFixture(form, "备案表.doc", "八、表一05行政区划代码：是指备案单位所在地的行政区划代码",
				"单位名称：合成测试单位", "系统名称：合成系统", "隶属关系：□1中央 □2省 □3地 ☑4县 □9其他", "统一社会信用代码：913308020000000001")
			if item.code != "" {
				formDoc.Lines = append(formDoc.Lines, wordLines([]string{"05 行政区划代码", item.code})...)
			}
			docs := []Document{formDoc, auditFixture(report, "定级报告.docx", "单位名称：合成测试单位", "系统名称：合成系统")}
			unit := Unit{Name: "合成测试单位", Code: "913308020000000001", District: "柯城区"}
			local := filingRuleResult(t, Evaluate(docs, unit, time.Time{}), UnitInformationRuleID)
			if local.RuleID != UnitInformationRuleID || local.Status != item.status || !strings.Contains(local.Message, item.message) {
				t.Errorf("本地审核得到 %s %q，预期 %s %q", local.Status, local.Message, item.status, item.message)
			}
			final := confirmedSummaryFindings([]reviewedDocument{{doc: formDoc}})[UnitInformationRuleID]
			if item.status == "fail" {
				if final.Status != "fail" || !strings.Contains(final.Message, item.message) ||
					!slices.ContainsFunc(final.Evidence, func(ref Evidence) bool {
						return strings.Contains(ref.Quote, item.code)
					}) {
					t.Errorf("终审复算应保留位数异常及填报原文，实际为 %+v", final)
				}
			} else if final.Status != "" {
				t.Errorf("终审不应凭区划来源或填表说明判异常，实际为 %+v", final)
			}
		})
	}
}

// TestFilingDistrictCodeReviewInput 用途 验证模型请求使用位数规则且名录输入不带区划值。
// 参数 t 用于检查单件请求和汇总输入。
// 返回值 无。
func TestFilingDistrictCodeReviewInput(t *testing.T) {
	unit := Unit{Name: "合成测试单位", Code: "913308020000000001", District: "独立区划测试值"}
	model := newDeepSeek(defaultDeepSeekConfig(), "")
	request, err := model.requestBody(nil, unit, form, false)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(request), "四位或六位数字") || strings.Contains(string(request), unit.District) {
		t.Fatal("单件审核应只核对表一 05 的位数，名录输入不得提供区划值")
	}
	input := newSummaryInput("", Rules(), unit, nil, nil, nil)
	if input.Unit.Name != unit.Name || input.Unit.Code != unit.Code || input.Unit.District != "" {
		t.Fatalf("终审名录输入应保留名称和信用代码，实际为 %+v", input.Unit)
	}
}
