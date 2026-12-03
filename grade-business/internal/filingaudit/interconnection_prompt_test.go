package filingaudit

import (
	"encoding/json"
	"strings"
	"testing"
)

// TestInterconnectionPolicyReachesBothMaterialRequests 用途 核对两类单件请求沿用同一互联判定边界。
// 参数 t 为合成请求和提示词断言的测试上下文。
// 返回值 无。
func TestInterconnectionPolicyReachesBothMaterialRequests(t *testing.T) {
	model := newDeepSeek(defaultDeepSeekConfig(), "fixture-key")
	for _, material := range []struct {
		kind, section string
	}{
		{form, "07 网络互联情况"},
		{report, "R03-05 系统互联"},
	} {
		t.Run(material.kind, func(t *testing.T) {
			wire, err := model.requestBody(nil, Unit{}, material.kind, false)
			if err != nil {
				t.Fatal(err)
			}
			var request completionInput
			if err := json.Unmarshal(wire, &request); err != nil {
				t.Fatal(err)
			}
			prompt, _ := request.Messages[0].Content.(string)
			_, section, exists := strings.Cut(prompt, material.section)
			if !exists {
				t.Fatalf("未找到材料的互联审核字段 %s", material.section)
			}
			for _, instruction := range []string{
				"系统互联对照", "同一当前定级对象、同一范围和时点", "全面无互联", "两份原件",
				"业务独立不代表没有系统互联", "不接入互联网", "行业专网",
				"实际数据处理及控制关系", "选项标记不可读", "待复核", "确实漏填时提示补填",
			} {
				if !strings.Contains(section, instruction) {
					t.Errorf("互联审核字段缺少要求 %q", instruction)
				}
			}
		})
	}
}

// TestInterconnectionPolicyStaysInTheBusinessReportGroup 用途 核对分组审核保留互联要求且不影响无关规则。
// 参数 t 为本地报告章节分组的测试上下文。
// 返回值 无。
func TestInterconnectionPolicyStaysInTheBusinessReportGroup(t *testing.T) {
	const section = "系统互联对照"
	business := reportPromptForGroup(ruleGroup{id: "business", rules: []string{"business_description"}})
	if strings.Count(business, section) != 1 || !strings.Contains(business, "R03-05 系统互联") {
		t.Fatal("承载业务分组应包含一份系统互联判定口径")
	}
	protection := reportPromptForGroup(ruleGroup{id: "protection", rules: []string{"protection_level"}})
	if strings.Contains(protection, section) {
		t.Fatal("等级核查分组不应加入承载业务的互联判定要求")
	}
}

// TestInterconnectionPolicyReachesComparisonAndSummary 用途 检查续审和分组终审都能取得互联判定口径。
// 参数 t 为测试上下文。
// 返回值 无。
func TestInterconnectionPolicyReachesComparisonAndSummary(t *testing.T) {
	const marker = "field=filing_interconnection_consistency"
	if !strings.Contains(followupPrompt, marker) {
		t.Fatal("跨材料续审遗漏互联规则")
	}
	if !strings.Contains(summaryPromptForRules([]Rule{{ID: "business_description"}}), marker) {
		t.Fatal("业务描述终审遗漏互联规则")
	}
	if strings.Contains(summaryPromptForRules([]Rule{{ID: "protection_level"}}), marker) {
		t.Fatal("互联提示不应出现在保护等级终审")
	}
}
