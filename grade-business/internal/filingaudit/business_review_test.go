package filingaudit

import (
	"slices"
	"strings"
	"testing"
	"time"
)

// TestBusinessReviewComparesThreeDescriptions 用途为复现简写业务功能、分章服务描述和明确矛盾。
// 参数 t 提供截图结构的合成书面材料与审核断言。
// 返回值 无。
func TestBusinessReviewComparesThreeDescriptions(t *testing.T) {
	const formText = "该系统主要提供居民健康档案管理、居民家庭档案管理、居民疾病信息管理、居民康复保健管理、居民健康体检管理等管理功能"
	const reportText = "该定级对象承载辖区公共卫生、基层医疗和数据统计等核心服务，包括居民健康档案管理、家庭档案管理、居民疾病信息管理、居民全科签约管理、居民健康宣教管理、居民康复保健管理和居民健康体检管理。"
	const serviceText = "该系统主要服务各级卫生健康行政部门和医疗机构人员，调取居民健康档案、居民家庭档案等公卫数据，支撑辖区日常公共卫生业务。"
	for _, fixture := range []struct {
		name, filing, report, service, status, message string
	}{
		{"简写概括对应", formText, reportText, serviceText, "pass", "三个描述"},
		{"明示排除同一功能", formText, reportText, "该系统不提供居民健康体检管理。", "fail", "居民健康体检管理"},
		{"缺少服务段落", formText, reportText, "", "manual", "系统服务描述"},
		{"额外申报功能找不到依据", formText + "，同时提供医保结算服务", reportText, serviceText, "manual", "医保结算服务"},
		{"服务范围口径待核对", formText + "，服务范围覆盖全市", reportText,
			serviceText + "服务范围仅限本区。", "manual", "服务范围"},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			docs := []Document{
				auditFixture(form, "合成备案表.docx", "业 务 描 述", fixture.filing),
				auditFixture(report, "合成定级报告.docx", "（三）承载业务", fixture.report,
					"（四）承载数据", "本段补充交换数据。", "（二）系统服务安全保护等级的确定",
					"1、系统服务描述", fixture.service, "2、系统服务受到破坏时所侵害客体的确定"),
			}
			results := Evaluate(docs, Unit{}, time.Time{})
			pos := slices.IndexFunc(results, func(check Result) bool { return check.RuleID == "business_description" })
			got := results[pos]
			if got.Status != fixture.status || !strings.Contains(got.Message, fixture.message) ||
				strings.Contains(got.Message, "新技术新应用") {
				t.Fatalf("期望 %s、%q，实际 %+v", fixture.status, fixture.message, got)
			}
			if fixture.status == "pass" {
				for _, fragment := range []string{"健康体检管理", "全科签约管理", "卫生健康行政部门"} {
					if !slices.ContainsFunc(got.Evidence, func(ref Evidence) bool {
						return strings.Contains(ref.Quote, fragment)
					}) {
						t.Fatalf("审核应保留三处可定位的原文，缺少 %s：%+v", fragment, got.Evidence)
					}
				}
			}
		})
	}
}
