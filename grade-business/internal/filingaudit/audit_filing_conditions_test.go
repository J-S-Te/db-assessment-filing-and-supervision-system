package filingaudit

import (
	"slices"
	"strings"
	"testing"
)

// TestFilingFormConditionsRouteOnlyProvenTableFields 用途 验证另表内容不会结清当前条件字段。
// 参数 t 为含重复表六、选中分支和部分原件缺失的合成 DOCX。
// 返回值 无。
func TestFilingFormConditionsRouteOnlyProvenTableFields(t *testing.T) {
	doc := conditionalFilingFixture(t)
	plan := PlanAuditSubchecks([]Document{doc}, Unit{})
	expected := map[string][]string{
		"filing_form_branch_cross_province_quantity": {"issue_found"},
		"filing_form_branch_internet_source_ip":      {"checked"},
		"filing_form_branch_internet_domain":         {"issue_found"},
		"filing_form_branch_internet_protocol_port":  {"insufficient_evidence"},
		"filing_form_branch_parent_system":           {"checked"},
		"filing_form_branch_parent_unit":             {"issue_found"},
		"filing_form_branch_personal_count":          {"issue_found", "checked"},
		"filing_form_branch_personal_selection":      {"issue_found", "checked"},
		"filing_form_branch_monthly_growth":          {"issue_found", "checked"},
		"filing_form_branch_other_data_source":       {"issue_found"},
	}
	statuses := make(map[string][]string)
	for _, item := range plan {
		if _, known := expected[item.Key]; known {
			statuses[item.Key] = append(statuses[item.Key], item.Status)
			if item.Status != "insufficient_evidence" && (item.ScopeKey == "" || len(item.Evidence) == 0) {
				t.Errorf("确定性字段应带当前物理表和原句：%+v", item)
			}
		}
	}
	for key, want := range expected {
		if !slices.Equal(statuses[key], want) {
			t.Errorf("%s 应核为 %v，实际 %v", key, want, statuses[key])
		}
	}
	model := newDeepSeek(defaultDeepSeekConfig(), "fixture-key")
	model.localAuditPlan = localFilingAuditPlan([]Document{doc}, Unit{})
	own, _ := prepareAISources(doc)
	for _, key := range []string{"filing_form_branch_internet_domain", "filing_form_branch_personal_count",
		filingServiceScopeField, filingDataDepartmentField} {
		if !slices.ContainsFunc(model.localAuditPromptChecks(own, Rules()), func(check localAuditPromptCheck) bool {
			return check.Field == key && check.FilingFieldOnly && len(check.SourceIDs) > 0
		}) {
			t.Errorf("模型应只跳过已核对的表内字段 %s，保留正式规则及跨材料任务", key)
		}
	}
	if slices.ContainsFunc(model.localAuditPromptChecks(own, Rules()), func(check localAuditPromptCheck) bool {
		return check.Field == "filing_form_branch_internet_protocol_port"
	}) {
		t.Fatal("未定位到协议端口格时不能离开模型范围")
	}
}

// conditionalFilingFixture 用途 生成具有实际表格坐标的各项条件字段。
// 参数 t 为测试环境。
// 返回值 经正常 Word 解析的合成备案表。
func conditionalFilingFixture(t *testing.T) Document {
	t.Helper()
	var xml strings.Builder
	xml.WriteString(`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>`)
	for _, table := range []struct {
		title string
		rows  [][]string
	}{
		{"表二 定级对象情况", [][]string{
			{"05 地理服务范围", "☑跨省（__个）"}, {"服务对象", "☑03两者均包括"},
			{"06 网络性质", "☑互联网 □业务专网"}, {"源站 IP 地址范围", "192.0.2.1"},
			{"域名", ""}, {"09 是否分系统", "☑是 □否"}, {"上级系统名称", "合成平台"},
			{"上级系统所属单位", ""},
		}},
		{"表六（1/1）数据摸底调查表", [][]string{
			{"04 数据安全责任部门", "数据管理部"}, {"05 数据安全负责人", "合成测试人"},
			{"06 个人信息涉及情况", "☑涉及一般个人信息 ☑不涉及"},
			{"07 数据总量", "2 GB；__万条"}, {"08 月增长量", "8"},
			{"09 数据来源", "☑其他（___）"},
		}},
		{"表六（2/1）数据摸底调查表", [][]string{
			{"06 个人信息涉及情况", "☑涉及一般个人信息 □不涉及"},
			{"07 数据总量", "1 GB；2万条"}, {"08 月增长量", "2.5 GB"}, {"09 数据来源", "☑自主产生"},
		}},
	} {
		xml.WriteString("<w:p><w:r><w:t>" + table.title + "</w:t></w:r></w:p><w:tbl>")
		writeObjectFieldRows(&xml, table.rows)
		xml.WriteString("</w:tbl>")
	}
	xml.WriteString("</w:body></w:document>")
	return parseSyntheticFilingDocx(t, xml.String())
}
