package filingaudit

import (
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

// TestEvaluateSystemAndUnitIndependently 用途 验证系统名称和单位字段各自生成结论及原文。
// 参数 t 为包含主材料、名录和原文归属断言的测试上下文。
// 返回值 无。
func TestEvaluateSystemAndUnitIndependently(t *testing.T) {
	const systemRule, unitRule = "system_information", "unit_information"
	for _, tc := range []struct {
		name, reportName, directoryCode, wantSystem, wantUnit string
	}{
		{"系统一致但信用代码不符", "合成系统", "TEST-OTHER", "pass", "fail"},
		{"单位信息一致但系统不同", "不同系统", "TEST-CREDIT", "fail", "pass"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			docs := []Document{
				auditFixture(form, "备案表.docx", "系统名称：合成系统", "单位名称：合成单位",
					"统一社会信用代码：TEST-CREDIT", "行政区划代码：0576",
					"隶属关系：□1中央 □2省 □3地 ☑4县 □9其他"),
				auditFixture(report, "定级报告.docx", "定级对象名称："+tc.reportName, "单位名称：合成单位"),
			}
			results := Evaluate(docs, Unit{Name: "合成单位", Code: tc.directoryCode}, time.Time{})
			system := filingRuleResult(t, results, systemRule)
			unit := filingRuleResult(t, results, unitRule)
			if system.Status != tc.wantSystem || unit.Status != tc.wantUnit {
				t.Fatalf("系统与单位的状态 %s/%s，期望 %s/%s", system.Status, unit.Status, tc.wantSystem, tc.wantUnit)
			}
			if len(system.Evidence) != 2 || slices.ContainsFunc(system.Evidence, func(ref Evidence) bool {
				return strings.Contains(ref.Quote, "单位名称") || strings.Contains(ref.Quote, "信用代码")
			}) || slices.ContainsFunc(unit.Evidence, func(ref Evidence) bool {
				return strings.Contains(ref.Quote, "系统名称") || strings.Contains(ref.Quote, "定级对象名称")
			}) || !slices.ContainsFunc(unit.Evidence, func(ref Evidence) bool {
				return strings.Contains(ref.Quote, "0576")
			}) {
				t.Fatalf("系统与单位应分别保留各自字段的原文：系统 %+v，单位 %+v", system.Evidence, unit.Evidence)
			}
		})
	}
}

// filingRuleResult 用途 按稳定规则标识读取某条测试结论。
// 参数 t 为测试上下文，results 为当次审核结果，rule 为目标规则标识。
// 返回值 找到的独立规则结论，规则缺失时终止当前测试。
func filingRuleResult(t *testing.T, results []Result, rule string) Result {
	t.Helper()
	for _, result := range results {
		if result.RuleID == rule {
			return result
		}
	}
	t.Fatalf("缺少独立审核规则 %s", rule)
	return Result{}
}

// TestEvaluateFilingRules 核对真实材料片段可生成 12 项且引用实际原文。
// 参数 t 提供无个人信息的合成材料和断言。
// 返回值 无。
func TestEvaluateFilingRules(t *testing.T) {
	docs := []Document{
		auditFixture("filing_form", "备案表.doc", "定级对象编号：26001", "本次备案的定级对象数量：1", "定级对象总数：1",
			"单位名称：合成测试单位", "系统名称：合成系统", "行政区划代码：0576", "隶属关系：□1中央 □2省 □3地 ☑4县 □9其他",
			"统一社会信用代码：913308020000000001", "定级时间：2026年1月22日", "填表日期：2026-01-22",
			"投入运行时间：2025-12-01", "承载业务：受理测试工单", "新技术新应用：无",
			"云计算场景：未采用", "大数据场景：否", "数据类别：测试工单", "是否单位间数据流转：无"),
		auditFixture("classification_report", "定级报告.docx", "定级对象编号：26001",
			"单位名称：合成测试单位", "系统名称：合成系统", "定级时间：2026-01-22",
			"投入运行时间：2025年12月1日", "盖章状态：未盖章", "承载业务：受理测试工单",
			"系统服务描述：为辖区工作人员受理测试工单",
			"新技术新应用：无", "承载数据：测试工单", "是否单位间数据流转：有",
			"数据流转对象：外部测试单位"),
		auditFixture("expert_opinion", "专家意见书.pdf", "单位名称：另一单位",
			"系统名称：合成系统", "定级时间：2026/1/23", "专家签字：未签字"),
		auditFixture("data_survey", "数据摸底调查.docx", "承载数据：测试工单",
			"是否单位间数据流转：有"),
	}
	unit := Unit{Name: "合成测试单位", Code: "913308020000000001", District: "柯城区"}
	asOf := time.Date(2026, 11, 27, 0, 0, 0, 0, time.UTC)
	got := Evaluate(docs, unit, asOf)
	if !reflect.DeepEqual(got, Evaluate(docs[:2], unit, asOf)) {
		t.Error("额外附件不应改变本地审核结论或证据")
	}
	if len(got) != 12 {
		t.Fatalf("规则数为 %d", len(got))
	}
	expected := map[string]string{
		"object_number": "manual", SystemInformationRuleID: "pass", UnitInformationRuleID: "pass", "classification_date": "pass",
		"seals": "fail", "responsible_person": "manual", "protection_level": "manual",
		"assets": "manual", "business_description": "pass", "carried_data": "manual",
		"responsible_entity": "manual", "filing_certificate": "not_applicable",
	}
	for _, row := range got {
		if row.Status != expected[row.RuleID] {
			t.Errorf("%s 得到 %s (%s)，预期 %s", row.RuleID, row.Status, row.Message, expected[row.RuleID])
		}
		for _, evidence := range row.Evidence {
			if evidence.AttachmentID == "" || evidence.Location == "" || evidence.Quote == "" {
				t.Errorf("%s 引用不完整", row.RuleID)
			}
		}
	}
	data := filingRuleResult(t, got, "carried_data")
	if !strings.Contains(data.Message, "内部归属") || len(data.Evidence) < 2 ||
		strings.Contains(data.Message, "不一致") {
		t.Fatal("泛化的有无流转不能代替第 10 项内部流转核验")
	}
}

// TestEvaluateObjectCountScopes 用途 验证本次数量与累计总数按各自口径核对。
// 参数 t 为含备案表和定级报告的合成测试上下文。
// 返回值 无。
func TestEvaluateObjectCountScopes(t *testing.T) {
	for _, test := range []struct {
		name, counts, status, message string
	}{
		{"累计数允许大于本次数", "14. 本次备案的定级对象数量：1 个\n15. 定级对象总数（含本次备案）：3 个",
			"manual", "累计总数待人工核实"},
		{"累计数不能少于本次数", "14. 本次备案的定级对象数量：2 个\n15. 定级对象总数（含本次备案）：1 个",
			"fail", "累计总数小于本次备案的定级对象数量"},
		{"按实际对象核对本次数量", "14. 本次备案的定级对象数量：2 个\n15. 定级对象总数（含本次备案）：3 个",
			"manual", "与可读取的不同对象编号数量有差异"},
		{"累计数不能代替本次数", "定级对象总数：3 个",
			"manual", "未提取到表一 14 本次备案的定级对象数量"},
	} {
		t.Run(test.name, func(t *testing.T) {
			formLines := append([]string{"定级对象编号：2 6 0 0 9"}, strings.Split(test.counts, "\n")...)
			docs := []Document{
				auditFixture("filing_form", "备案表.docx", formLines...),
				auditFixture("classification_report", "定级报告.docx", "定级对象编号：26009"),
			}
			got := Evaluate(docs, Unit{}, time.Now())[0]
			if got.Status != test.status || !strings.Contains(got.Message, test.message) ||
				strings.Contains(got.Message, "备案表未列明") || strings.Contains(got.Message, "明示总数不一致") {
				t.Fatalf("编号 26009 的序号不能代替数量：%+v", got)
			}
		})
	}
}

// TestEvaluateTemplateCannotPass 验证缺件、模板占位和图形线索不能冒充核验通过。
// 参数 t 提供从模板特点归纳的合成数据。
// 返回值 无。
func TestEvaluateTemplateCannotPass(t *testing.T) {
	docs := []Document{auditFixture("classification_report", "定级报告.docx",
		"姓名（签字）", "单位（盖章）", "定级时间：XXXX年XX月XX日", "网络拓扑图：见附图",
		"主管人员：测试人员 身份证号码：110101199001011234")}
	got := Evaluate(docs, Unit{}, time.Now())
	for _, row := range got {
		if row.Status != "manual" {
			t.Errorf("没有可核实材料时 %s 返回 %s", row.RuleID, row.Status)
		}
		for _, evidence := range row.Evidence {
			if strings.Contains(evidence.Quote, "110101199001011234") {
				t.Fatal("证据摘要披露完整个人编号")
			}
		}
	}
}

// auditFixture 构造带位置的合成材料。
// 参数 kind 和 name 表示来源类型和文件名，lines 为原文。
// 返回值 独立的材料视图。
func auditFixture(kind, name string, lines ...string) Document {
	doc := Document{Kind: kind, FileName: name, AttachmentID: kind + "-attachment"}
	for _, line := range lines {
		doc.Lines = append(doc.Lines, Line{Location: "正文段落", Text: line})
	}
	return doc
}

// TestRuleCatalogHasLocalEvaluators 验证每条正式规则都有本地实现，且没有目录外的实现。
func TestRuleCatalogHasLocalEvaluators(t *testing.T) {
	for _, rule := range Rules() {
		if _, ok := ruleEvaluators[rule.ID]; !ok {
			t.Errorf("正式规则 %s 缺少本地实现", rule.ID)
		}
	}
	for id := range ruleEvaluators {
		if !HasRule(id) {
			t.Errorf("本地实现 %s 不在正式规则目录", id)
		}
	}
}

// TestRuleProfileCoversRuleText 验证规则口径变化会改变本地档案指纹。
func TestRuleProfileCoversRuleText(t *testing.T) {
	base := RuleProfile()
	if base == "" {
		t.Fatal("规则指纹为空")
	}
	if RuleProfile() != base {
		t.Fatal("同一规则目录的指纹不稳定")
	}
	changed := slices.Clone(catalog)
	changed[0].Method += "（测试补充口径）"
	if ruleProfile(changed) == base {
		t.Error("规则核对口径变化后指纹未变化")
	}
}
