package filingaudit

import (
	"strings"
	"testing"
)

// TestSkipIssueLineDropsPassStatements 验证通过和一致结论不会发布成问题。
func TestSkipIssueLineDropsPassStatements(t *testing.T) {
	for _, line := range []string{
		"1、备案表封面、表一 01 与报告 R01 单位名称均为台州职业技术学院，一致。",
		"通过：备案表表三的01、02、03栏均勾选“第二级”",
		"建设、运维、安全主管、定级责任及保护义务主体已明确。",
		"报告安全主管部门图书馆（信息中心）与备案表网络安全责任部门一致。",
	} {
		if !skipIssueLine(line) {
			t.Errorf("通过项未被过滤：%q", line)
		}
	}
	for _, line := range []string{
		"报告第7段仅写“2026年5月上线运行”，未明确本定级对象的建设年月",
		"对象归属待核，请确认表二 01 与报告 R14 是否同一对象。",
		"报告 R05 主管人员与备案表三栏姓名均不同。",
	} {
		if skipIssueLine(line) {
			t.Errorf("真实问题被误过滤：%q", line)
		}
	}
}

// TestSuppressContradictedIssuesDropsKnownFalsePositives 验证原件已明确填写时删除对应误判。
func TestSuppressContradictedIssuesDropsKnownFalsePositives(t *testing.T) {
	form := Document{AttachmentID: "form", FileName: "备案表.docx", Kind: form, Lines: []Line{
		{Text: "单位类型 01党委机关 02政府机关 √3事业单位"},
		{Text: "行业类别 √43教育"},
		{Text: "个人信息涉及情况 √3涉及一般个人信息"},
		{Text: "数据安全责任部门 宣传部"},
		{Text: "数据安全负责人 金斯科"},
		{Text: "定级对象安全保护等级 √第二级"},
	}}
	report := Document{AttachmentID: "report", FileName: "定级报告.docx", Kind: report, Lines: []Line{
		{Text: "包括OA系统、智搭、AI办事助手三个子系统"},
		{Text: "划分为互联网接入区、DMZ区、服务器区、核心交换区、安全管理区、接入区"},
		{Text: "整个定级对象的网络边界设备为防火墙"},
	}}
	issues := []Issue{
		{RuleID: UnitInformationRuleID, Kind: "pending", Status: "pending", Message: "表一 12 单位类型、13 行业类别未见可读实填勾选依据，待核实际选项。"},
		{RuleID: "business_description", Kind: "pending", Status: "pending", Message: "子系统表仅见“序号”“业务功能描述”等表头，未见OA系统、智搭、AI办事助手的名称及功能行。"},
		{RuleID: "carried_data", Kind: "defect", Status: "confirmed", Message: "未说明各类数据的安全责任部门或负责人。"},
		{RuleID: "carried_data", Kind: "pending", Status: "pending", Message: "缺表六06个人信息涉及情况，无法核对个人信息条数。"},
		{RuleID: "assets", Kind: "pending", Status: "pending", Message: "缺物理环境、网络结构、网络边界、安全措施和设备部署说明，无法核对。"},
		{RuleID: "protection_level", Kind: "pending", Status: "pending", Message: "表二的实际选格或涂黑位置需核验。"},
		{RuleID: "assets", Kind: "pending", Status: "pending", Message: "缺可读拓扑，无法核对设备位置、链路和数量。"},
		{RuleID: "carried_data", Kind: "pending", Status: "pending", Message: "表六 12 与报告 R04 的存储位置待核，请确认同一定级对象。"},
	}
	got := suppressContradictedIssues(issues, []Document{form, report})
	if len(got) != 2 {
		t.Fatalf("误判过滤后应保留 2 项，实际 %d：%+v", len(got), got)
	}
	for _, issue := range got {
		if !strings.Contains(issue.Message, "拓扑") && !strings.Contains(issue.Message, "存储位置") {
			t.Fatalf("保留了不应保留的问题：%+v", issue)
		}
	}
}

// TestConsolidateSimilarAuditIssuesMergesVariants 验证同一事实的汇总变体合并，表二/表三保持独立。
func TestConsolidateSimilarAuditIssuesMergesVariants(t *testing.T) {
	issues := []Issue{
		{RuleID: "carried_data", Kind: "defect", Status: "confirmed", Message: "仅写处理活动涉及传输、存储、使用，未说明各活动对应的系统、数据类别或流转路径。"},
		{RuleID: "carried_data", Kind: "pending", Status: "pending", Message: "定级报告第32段仅写“数据处理活动涉及数据传输、存储、使用等环节”，未说明各处理活动对应的系统、数据类别或流转路径，R04-07 实际处理活动说明不完整。"},
		{RuleID: "carried_data", Kind: "pending", Status: "pending", Message: "报告 R03-06 与 R04 的对应关系待核，请核对同一报告中的调用系统和数据范围。"},
		{RuleID: "carried_data", Kind: "pending", Status: "pending", Message: "报告 R03-06 与 R04 的对应关系待核，请核对同一报告中的调用系统和数据范围。"},
		{RuleID: "object_number", Kind: "defect", Status: "confirmed", Message: "表二缺少1张。按表一 14 本次备案对象数，每个对象一张"},
		{RuleID: "object_number", Kind: "defect", Status: "confirmed", Message: "表三缺少1张。按表一 14 本次备案对象数，每个对象一张。"},
	}
	got := consolidateSimilarAuditIssues(issues)
	if len(got) != 4 {
		t.Fatalf("应合并为 4 项，实际 %d：%+v", len(got), got)
	}
	if got[0].Status != "confirmed" {
		t.Fatalf("合并后应保留 confirmed，实际 %+v", got[0])
	}
}

// TestDropDuplicateCoverageIssues 验证被规则问题覆盖的覆盖缺口删除，独立缺口保留。
func TestDropDuplicateCoverageIssues(t *testing.T) {
	issues := []Issue{
		{Kind: "coverage", Status: "pending", Message: "表一 06、08、10 联系人与报告 R05 主管人员姓名待人工核验"},
		{RuleID: "responsible_person", Kind: "pending", Status: "pending", Message: "报告 R05 主管人员与备案表三栏姓名均不同。"},
		{Kind: "coverage", Status: "pending", Message: "本机已提取拓扑图文字。当前原件缺少已批准的视觉核验区域，设备连线和网络边界待核实"},
	}
	got := consolidateSimilarAuditIssues(issues)
	if len(got) != 2 {
		t.Fatalf("应保留 2 项，实际 %d：%+v", len(got), got)
	}
	for _, issue := range got {
		if strings.Contains(issue.Message, "主管人员姓名待人工核验") {
			t.Fatal("重复的覆盖缺口未删除")
		}
	}
}

// TestPassSummaryLineNotPublishedAsIssue 用途 验证已核对字段的通过说明不会被发布成规则问题。
func TestPassSummaryLineNotPublishedAsIssue(t *testing.T) {
	checks := []Result{{RuleID: "protection_level", Status: "manual",
		Message: "已从本对象的实际原文核对字段\n请核对报告的业务信息等级"}}
	issues := AuditIssues(checks, nil)
	for _, issue := range issues {
		if strings.Contains(issue.Message, "已从本对象的实际原文核对字段") {
			t.Fatalf("通过说明不应发布为问题：%+v", issue)
		}
	}
}
