package filingaudit

import "testing"

// TestIssueScopeViolationCSVCases 验证 CSV 暴露的等级与姓名问题按关系归位。
func TestIssueScopeViolationCSVCases(t *testing.T) {
	cases := []struct {
		name string
		in   Issue
		want string
	}{
		{"等级问题被挂在承载数据", Issue{RuleID: "carried_data",
			Message: "本块仅见云平台保护等级第三级及表六“一般数据”，未见定级对象最终等级、业务信息等级和系统服务等级实填，需核对表三03及报告R14。"},
			"protection_level"},
		{"姓名比对被挂在责任主体", Issue{RuleID: "responsible_entity",
			Message: "表六04、05已见“统计数据中心”“胡继军”，表一06单位负责人、08网络安全责任部门联系人、10数据安全管理部门联系人及报告R05直接负责的主管人员未在本块，需核对R05姓名是否与三栏之一相同。"},
			"responsible_person"},
		{"拓扑资产问题仍归资产", Issue{RuleID: "assets",
			Message: "待核实物理环境、网络结构、网络边界、安全措施、设备部署及拓扑图资产。"},
			""},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			if got := IssueScopeViolation(test.in); got != test.want {
				t.Fatalf("归属 = %q，期望 %q", got, test.want)
			}
		})
	}
}

// TestRefineTerminalIssuesMergesBuildingDate 验证建设年月缺失只保留一条明确缺陷并合并补正建议。
func TestRefineTerminalIssuesMergesBuildingDate(t *testing.T) {
	anchor := Evidence{AttachmentID: "report", FileName: "定级报告.docx", Location: "第 7 段", Quote: "预计于2026年9月初正式上线运行"}
	issues := []Issue{
		{RuleID: "responsible_entity", Kind: "defect", Status: "confirmed", Source: "deepseek",
			Message: "未明确本定级对象的建设年月，上线时间不能代替建设时间。", Evidence: []Evidence{anchor}},
		{RuleID: "responsible_entity", Kind: "pending", Status: "pending", Source: "summary",
			Message: "建设、运维、安全主管、定级责任及保护责任主体可识别，但未明确本定级对象的建设年月，仅写“预计于2026年9月初正式上线运行”，上线时间不能代替建设时间。"},
		{RuleID: "responsible_entity", Kind: "pending", Status: "pending", Source: "summary",
			Message: "R01-01不满足：第7段仅写“预计于2026年9月初正式上线运行”，未明确建设年月"},
		{RuleID: "responsible_entity", Kind: "pending", Status: "pending", Source: "summary",
			Message: "R01-02至R01-06所列建设、承建、运维、安全主管、定级责任及网络安全和数据安全保护责任主体可识别，R05责任人明确。怎么处理：在（一）责任主体补充“定级对象于【待填写：建设年月】由台州市统计局建设”，保留现有承建、运维、安全主管和定级责任表述。"},
	}
	got := refineTerminalIssues(issues)
	if len(got) != 1 {
		t.Fatalf("建设年月重复发布应合并为一条，实际 = %d：%+v", len(got), got)
	}
	if got[0].Status != "confirmed" || got[0].Kind != "defect" {
		t.Fatalf("合并后应保留明确缺陷：%+v", got[0])
	}
	if !containsString(got[0].Message, "定级对象于【待填写：建设年月】由台州市统计局建设") {
		t.Fatalf("合并后应保留补正建议：%q", got[0].Message)
	}
}

// TestRefineTerminalIssuesDropsGenericSummary 验证没有具体内容的摘要复述被丢弃。
func TestRefineTerminalIssuesDropsGenericSummary(t *testing.T) {
	got := refineTerminalIssues([]Issue{
		{RuleID: "object_number", Kind: "pending", Status: "pending", Source: "summary",
			Message: "原件内有独立事项需继续核实。"},
		{RuleID: "system_information", Kind: "pending", Status: "pending", Source: "summary",
			Message: "原件内有独立事项需继续核实。", Evidence: []Evidence{{AttachmentID: "form", Location: "第 1 段"}}},
	})
	if len(got) != 1 || got[0].RuleID != "system_information" {
		t.Fatalf("只应保留有出处的那一条：%+v", got)
	}
}

// containsString 判断子串是否出现。
func containsString(text, sub string) bool {
	return len(sub) == 0 || (len(text) >= len(sub) && indexOf(text, sub) >= 0)
}

// indexOf 返回子串位置。
func indexOf(text, sub string) int {
	for i := 0; i+len(sub) <= len(text); i++ {
		if text[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}
