package filingaudit

import (
	"slices"
	"strings"
	"testing"
)

// TestInterconnectionIssuesKeepOneOwnerForSamePair 用途 核对仅同一材料、原文和对端的重复跨料事项。
// 参数 t 为模拟原件回执和相邻独立资产事项的测试上下文。
// 返回值 无。
func TestInterconnectionIssuesKeepOneOwnerForSamePair(t *testing.T) {
	formRef := Evidence{AttachmentID: "form", FileName: "备案表.docx", ScopeID: "系统甲", Location: "第 221 段",
		Quote: "☑3与本单位其他系统连接（业务交换系统V4.0）"}
	reportRef := Evidence{AttachmentID: "report", FileName: "定级报告.docx", ScopeID: "系统甲", Location: "第 14 段",
		Quote: "通过行业云内网络与区级业务数据库互联"}
	authority := reviewFinding{Kind: "pending", Code: "R03", Field: interconnectionConsistencyField,
		Text:     "表二07填与本单位其他系统连接（业务交换系统V4.0），报告写“与区级业务数据库互联”，需确认是否为同一连接。",
		Evidence: []Evidence{formRef, reportRef}}
	location := reviewFinding{Kind: "pending", Field: "topology_asset_location",
		Text: "独立修改数据库在内部区与外部区的部署位置待核。", Evidence: []Evidence{reportRef}}
	for _, scenario := range []struct {
		name string
		want int
	}{
		{"报告侧重复卡归到业务描述", 1},
		{"权威字段发布后去除同端资产重复", 1},
		{"同附件不同对象范围", 2},
		{"另一份报告的同名对端", 2},
		{"同一段内另一对端", 2},
		{"同段引文没有对端", 2},
		{"缺同对象核验回执", 2},
		{"同时发生独立问题", 2},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			asset := reviewFinding{Kind: "pending", Code: "R02", Field: interconnectionConsistencyField,
				Text:     "报告称与区级业务数据库互联，备案表表二07填与本单位其他系统连接（业务交换系统V4.0），待核是否同一互联对象。",
				Evidence: []Evidence{reportRef}}
			asset.Evidence[0].Quote += "，实时调取数据"
			coverage := &Coverage{Subchecks: []AuditSubcheck{{RuleID: "business_description",
				Key: interconnectionConsistencyField, ScopeKey: "当前表二及报告", Status: "insufficient_evidence",
				Evidence: []Evidence{formRef, reportRef}}}}
			owner := authority
			switch scenario.name {
			case "权威字段发布后去除同端资产重复":
				owner.Text = "已定位备案表的互联对象及报告的数据库连接，请核对两方记载是否为同一对端。"
				owner.Source = "local_rules"
				coverage.Subchecks[0].Message = owner.Text
			case "同附件不同对象范围":
				asset.Evidence[0].ScopeID = "系统乙"
			case "另一份报告的同名对端":
				asset.Evidence[0].AttachmentID = "another-report"
			case "同一段内另一对端":
				asset.Text = strings.ReplaceAll(asset.Text, "业务交换系统V4.0", "业务交换系统V4.01")
			case "同段引文没有对端":
				asset.Evidence[0].Quote = "通过行业云内网络"
			case "缺同对象核验回执":
				coverage.Subchecks = nil
			case "同时发生独立问题":
				asset.Text += "另有采集节点不在报告范围内。"
			}
			issues := AuditIssues([]Result{
				{RuleID: "assets", Status: "manual", Message: asset.Text, findings: []reviewFinding{asset, location}},
				{RuleID: "business_description", Status: "manual", Message: owner.Text, findings: []reviewFinding{owner}},
			}, coverage)
			var interconnection []Issue
			for _, issue := range issues {
				if issue.Field == interconnectionConsistencyField {
					interconnection = append(interconnection, issue)
				}
			}
			if len(interconnection) != scenario.want || interconnection[len(interconnection)-1].RuleID != "business_description" ||
				!slices.Equal(interconnection[len(interconnection)-1].Evidence, authority.Evidence) {
				t.Fatalf("互联问题应按实际对端保留，结果：%+v", interconnection)
			}
			if !slices.ContainsFunc(issues, func(issue Issue) bool {
				return issue.RuleID == "assets" && issue.Field == "topology_asset_location"
			}) {
				t.Fatal("资产的独立部署位置事项应保留")
			}
		})
	}
}
