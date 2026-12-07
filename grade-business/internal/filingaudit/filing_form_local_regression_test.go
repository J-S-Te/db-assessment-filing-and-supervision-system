package filingaudit

import (
	"slices"
	"strings"
	"testing"
	"time"
)

// TestFilingCountAllowsTwoObjects 用途 校验分项合计正确时本次对象数可以为二。
// 参数 t 为两个不同等级对象的合成表一。
// 返回值 无。
func TestFilingCountAllowsTwoObjects(t *testing.T) {
	doc := branchWordFixture(t, "表一 单位基本情况", [][]string{
		{"14", "本次备案的定级对象数量", "2", "第二级定级对象数", "1",
			"第三级定级对象数", "1", "第四级定级对象数", "0", "第五级定级对象数", "0"},
	})
	check := identityReceipt(t, PlanAuditSubchecks([]Document{doc}, Unit{}), filingCurrentCount, "checked")
	if !strings.Contains(check.Message, "= 2") {
		t.Fatalf("未记录实填分级合计：%+v", check)
	}
}

// TestFilingCreditIgnoresLayoutSpaces 用途 核对信用代码排版空格及实际字符差异。
// 参数 t 为含合成信用代码的表一字段和登记值。
// 返回值 无。
func TestFilingCreditIgnoresLayoutSpaces(t *testing.T) {
	for _, tc := range []struct {
		code, status string
	}{
		{"test　 CODE", "checked"},
		{"TEST-CODE", "issue_found"},
	} {
		doc := auditFixture(form, "合成备案表.docx", "02 统一社会信用代码："+tc.code)
		check := identityReceipt(t, PlanAuditSubchecks([]Document{doc}, Unit{Code: "TESTCODE"}),
			"filing_unit_credit_code", tc.status)
		if tc.status == "issue_found" &&
			(!strings.Contains(check.Message, "TEST-CODE") || !strings.Contains(check.Message, "TESTCODE")) {
			t.Fatalf("差异应具备表内值和名录值：%+v", check)
		}
	}
}

// TestFilingIndustryOtherRemarkPresence 用途 核验选择其他后说明为空或实填时的区别。
// 参数 t 为两个行业字段合成表一。
// 返回值 无。
func TestFilingIndustryOtherRemarkPresence(t *testing.T) {
	for _, tc := range []struct {
		option, remark, status string
	}{
		{"☑99其他", "____", "issue_found"},
		{"☑99其他", "合成档案业务", "checked"},
		{"☑99其他", "XXX", "issue_found"},
		{"☑099其他", "____", "issue_found"},
		{"☑099其他", "合成档案业务", "checked"},
	} {
		doc := branchWordFixture(t, "表一 单位基本情况", [][]string{{"13", "行业类别", tc.option + "：" + tc.remark}})
		check := identityReceipt(t, PlanAuditSubchecks([]Document{doc}, Unit{}),
			"filing_industry_other_remark", tc.status)
		if len(check.Evidence) != 1 || check.Evidence[0].Quote != tc.option {
			t.Fatalf("说明检查仅引用勾选，不披露备注：%+v", check)
		}
		sources, _ := prepareAISources(doc)
		if slices.ContainsFunc(sources, func(source preparedSource) bool {
			return strings.Contains(source.Prompt.Text, tc.remark)
		}) {
			t.Fatalf("行业备注进入模型来源：%+v", sources)
		}
		result := filingRuleResult(t, Evaluate([]Document{doc}, Unit{}, time.Time{}), UnitInformationRuleID)
		if (result.Status == "fail") != (tc.status == "issue_found") {
			t.Fatalf("说明缺失的本地结论不匹配：%+v", result)
		}
	}
}

// TestFilingDateStopsAtNextTable 用途 不将后续表四的日期补入已结束的表三。
// 参数 t 为表三缺半项、表四同名字段有值的合成表。
// 返回值 无。
func TestFilingDateStopsAtNextTable(t *testing.T) {
	doc := auditFixture(form, "合成备案表.docx", "表三 定级对象定级情况",
		"04 定级时间：2026年10月13日", "表四 新技术新应用场景", "填表日期：2026年10月14日")
	check := formDateSubcheck(doc)
	if check.Status != "insufficient_evidence" || slices.ContainsFunc(check.Evidence, func(ref Evidence) bool {
		return strings.Contains(ref.Quote, "10月14日")
	}) {
		t.Fatalf("表三缺项应待核且不能引用表四日期：%+v", check)
	}
}

// TestFilingBlankTemplateKeepsFieldsPending 用途 空白模板没有待审内容，局部实填仍可核。
// 参数 t 为表二值格空白或部分实填的两个合成模板。
// 返回值 无。
func TestFilingBlankTemplateKeepsFieldsPending(t *testing.T) {
	for _, tc := range []struct {
		selection, status, message string
	}{
		{"□单位内部人员 □社会公众人员", "manual", "尚未提供待审核的备案表"},
		{"☑单位内部人员 □社会公众人员", "fail", "地理服务范围未填写"},
	} {
		doc := branchWordFixture(t, "表二 定级对象情况", [][]string{
			{"05 地理服务范围", "□跨省（__个） □本地"}, {"服务对象", tc.selection},
		})
		got := filingRuleResult(t, Evaluate([]Document{doc}, Unit{}, time.Time{}), "business_description")
		if got.Status != tc.status || !strings.Contains(got.Message, tc.message) {
			t.Fatalf("备案表空模板或部分实填状态不匹配：%+v", got)
		}
	}
}
