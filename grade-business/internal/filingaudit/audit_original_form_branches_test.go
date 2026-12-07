package filingaudit

import (
	"slices"
	"strings"
	"testing"
)

// TestFilingMaterialsRequireSameObjectLevel 用途 验证二级或对象归属不明时不得判表五缺项。
// 参数 t 为经过正式 Word 解析的多对象合成材料测试环境。
// 返回值 无。
func TestFilingMaterialsRequireSameObjectLevel(t *testing.T) {
	scenarios := []struct{ name, object, selection, status, applicability string }{
		{"同对象二级", "甲系统", "☑第二级 □第三级", "", "not_applicable"},
		{"同对象三级", "甲系统", "□第二级 ☑第三级", "issue_found", "checked"},
		{"同对象等级冲突", "甲系统", "☑第二级 ☑第三级", "insufficient_evidence", "insufficient_evidence"},
		{"另一对象三级", "乙系统", "□第二级 ☑第三级", "insufficient_evidence", "insufficient_evidence"},
	}
	for _, scenario := range scenarios {
		t.Run(scenario.name, func(t *testing.T) {
			grade := originalBranchTable{"表三 定级对象定级情况", [][]string{
				{"定级对象名称", scenario.object}, {"03定级对象安全保护等级", scenario.selection},
			}}
			materials := originalBranchTable{"表五 定级对象提交材料情况", [][]string{
				{"定级对象名称", "甲系统"}, {"01网络拓扑及说明", "☑有 □无", "附件名称", ""},
			}}
			doc := originalBranchFixture(t, grade, materials)
			checks := PlanAuditSubchecks([]Document{doc}, Unit{})
			if check := branchTestCheck(t, checks, "materials_applicability"); check.Status != scenario.applicability {
				t.Errorf("适用性应为 %s，实际 %+v", scenario.applicability, check)
			}
			index := slices.IndexFunc(checks, func(check AuditSubcheck) bool {
				return check.Key == "filing_form_branch_materials_01_attachment"
			})
			if scenario.status == "" && index >= 0 || scenario.status != "" &&
				(index < 0 || checks[index].Status != scenario.status) {
				t.Fatalf("附件栏应为 %q，实际回执 %+v", scenario.status, checks)
			}
		})
	}
}

// TestOriginalTechnologyFieldsKeepTemplateSelections 用途 验证原版标签、选项长名及印刷说明。
// 参数 t 为合成实际物理表测试环境。
// 返回值 无。
func TestOriginalTechnologyFieldsKeepTemplateSelections(t *testing.T) {
	doc := branchWordFixture(t, "表四（1/1）新技术新应用场景信息表", [][]string{
		{"01是否采用云计算技术", "☑是 □否（若为否，则以下云计算应用场景补充信息无需填写）"},
		{"02责任主体类型", "☑云服务商 □云服务客户（采用私有云部署且仅自用的场景下则二者均勾选）"},
		{"03云计算服务模式", "☑基础设施即服务 IaaS □平台即服务 PaaS □软件即服务 SaaS □其他_____"},
		{"01是否采用移动互联技术", "☑是 □否"},
		{"02移动应用软件名称、小程序名称等", "合成应用"},
		{"03无线通道情况", "☑公共 WIFI □专用 WIFI □移动通信网"},
		{"04移动终端情况", "☑通用终端 □专用终端"},
		{"01是否为物联网系统", "☑是 □否"},
		{"02系统感知层（可多选）", "☑感知节点 □RFID 标签 □其他_____"},
		{"03系统网络传输层（可多选）", "☑专用网 □其他_____"},
		{"01是否为工业控制系统", "☑是 □否"},
		{"02系统功能层次（可多选）", "☑生产管理层 □过程监控层"},
		{"03工业控制系统组成（可多选）", "☑可编程逻辑控制器（PLC） □其他"},
		{"01是否采用大数据技术", "☑是 □否"},
		{"02大数据系统组成（可多选）", "☑大数据平台 □大数据应用 □大数据资源"},
		{"03大数据出境情况", "☑无出境需求 □有出境需求"},
	})
	checks := PlanAuditSubchecks([]Document{doc}, Unit{})
	for _, field := range []string{"cloud_adoption", "cloud_role", "cloud_service_mode", "mobile_application",
		"mobile_wireless_channel", "mobile_terminal", "iot_perception", "iot_transmission",
		"industrial_function", "industrial_components", "bigdata_components", "bigdata_export"} {
		if check := branchTestCheck(t, checks, field); check.Status != "checked" || len(check.Evidence) == 0 {
			t.Errorf("应按原模板读取 %s：%+v", field, check)
		}
	}
}

// TestOriginalTechnologyReadsCompositeFields 用途 核对原模板的规模值和合格放置的云及大数据平台信息。
// 参数 t 为同时启用平台提供者和使用者分支的合成测试环境。
// 返回值 无。
func TestOriginalTechnologyReadsCompositeFields(t *testing.T) {
	doc := branchWordFixture(t, "表四（1/1）新技术新应用场景信息表", [][]string{
		{"01是否采用云计算技术", "☑是 □否"},
		{"02责任主体类型", "☑云服务商 ☑云服务客户"},
		{"01云服务商规模", "云服务客户数量_____个"},
		{"01云服务商选择", "云服务商为 合成云提供者 平台安全等级 第三级 平台名称 合成云 平台备案编号 ____"},
		{"01是否采用大数据技术", "☑是 □否"},
		{"02大数据系统组成（可多选）", "☑大数据平台 ☑大数据应用 □大数据资源"},
		{"01大数据平台规模", "大数据应用数量 4 个"},
		{"01大数据平台选择", "大数据平台服务商 合成数据提供者 平台安全等级 ____ 平台名称 合成数据平台 平台备案编号 ____"},
	})
	checks := PlanAuditSubchecks([]Document{doc}, Unit{})
	for key, want := range map[string]string{
		"cloud_provider_customer_count": "issue_found", "cloud_customer_provider": "checked",
		"cloud_customer_level": "checked", "cloud_customer_platform": "checked", "cloud_customer_number": "issue_found",
		"bigdata_platform_application_count": "checked", "bigdata_application_provider": "checked",
		"bigdata_application_level": "issue_found", "bigdata_application_platform": "checked", "bigdata_application_number": "issue_found",
	} {
		if check := branchTestCheck(t, checks, key); check.Status != want || len(check.Evidence) == 0 {
			t.Errorf("原模板合格字段 %s 应为 %s：%+v", key, want, check)
		}
	}
}

// TestOriginalTechnologyOtherRequiresOwnExplanation 用途 确认两组物联网“其他”各自核对说明。
// 参数 t 为选中两个独立“其他”选项的合成测试环境。
// 返回值 无。
func TestOriginalTechnologyOtherRequiresOwnExplanation(t *testing.T) {
	doc := branchWordFixture(t, "表四（1/1）新技术新应用场景信息表", [][]string{
		{"01是否为物联网系统", "☑是 □否"},
		{"02系统感知层（可多选）", "□感知节点 ☑其他_____"},
		{"03系统网络传输层（可多选）", "□专用网 ☑其他：合成传输方式"},
	})
	checks := PlanAuditSubchecks([]Document{doc}, Unit{})
	if check := branchTestCheck(t, checks, "iot_perception"); check.Status != "issue_found" {
		t.Errorf("感知层已勾选其他但无说明：%+v", check)
	}
	if check := branchTestCheck(t, checks, "iot_transmission"); check.Status != "checked" {
		t.Errorf("传输层已写自己的其他说明：%+v", check)
	}
}

// TestOriginalMaterialRowsLocateInlineAttachment 用途 验证原版六行标签及同格无冒号附件名。
// 参数 t 为原版字段与合成状态的测试环境。
// 返回值 无。
func TestOriginalMaterialRowsLocateInlineAttachment(t *testing.T) {
	doc := originalBranchFixture(t,
		originalBranchTable{"表三 定级对象定级情况", [][]string{
			{"定级对象名称", "甲系统"}, {"03定级对象安全保护等级", "☑第三级 □第四级"},
		}},
		originalBranchTable{"表五 定级对象提交材料情况", [][]string{
			{"定级对象名称", "甲系统"}, {"01网络拓扑结构及说明", "☑有 □无     附件名称          "},
			{"02网络安全组织架构及管理制度清单", "☑有 □无     附件名称 合成制度"},
			{"03网络安全建设设计方案或整改设计方案", "☑有 □无     附件名称 合成方案"},
			{"04网络安全专用产品清单及相应的安全检测证书、安全认证证书或销售许可证明", "☑有 □无     附件名称 合成清单"},
			{"05使用的安全服务清单", "☑有 □无     附件名称 合成服务"},
			{"06行业主管部门指导定级文件", "□有 ☑无     附件名称          "},
		}},
	)
	checks := PlanAuditSubchecks([]Document{doc}, Unit{})
	for _, key := range []string{"01", "02", "03", "04", "05", "06"} {
		if check := branchTestCheck(t, checks, "materials_"+key+"_status"); check.Status != "checked" {
			t.Errorf("原版 %s 行的实选状态未识别：%+v", key, check)
		}
	}
	for key, expected := range map[string]string{"01": "issue_found", "02": "checked", "03": "checked",
		"04": "checked", "05": "checked", "06": "not_applicable"} {
		if check := branchTestCheck(t, checks, "materials_"+key+"_attachment"); check.Status != expected {
			t.Errorf("原版 %s 的附件应为 %s：%+v", key, expected, check)
		}
	}
}

// TestOriginalOtherDataSourceRequiresExplanation 用途 验证表六原版多选标签启用“其他”说明检查。
// 参数 t 为用原版标签和合成勾选的测试环境。
// 返回值 无。
func TestOriginalOtherDataSourceRequiresExplanation(t *testing.T) {
	doc := branchWordFixture(t, "表六（1/1）数据摸底调查表", [][]string{
		{"09数据来源（可多选）", "□01系统采集 □02系统产生 □03人工填报 □04交易购买 □05共享交换 ☑09其他_____"},
	})
	checks := PlanAuditSubchecks([]Document{doc}, Unit{})
	if check := branchTestCheck(t, checks, "other_data_source"); check.Status != "issue_found" {
		t.Fatalf("原版‘其他’已勾选但没补说明：%+v", check)
	}
}

// TestExternalInteractionsRequireFilledParties 用途 分开验证三种外部交互对象和无交互的状态。
// 参数 t 为含原版选项字样及占位的合成备案表测试环境。
// 返回值 无。
func TestExternalInteractionsRequireFilledParties(t *testing.T) {
	scenarios := []struct{ name, options, want string }{
		{"对外提供", "☑01 对外提供给合成外部机构 □04 无交互", "checked"},
		{"委托处理", "☑02 委托合成外部机构处理 □04 无交互", "checked"},
		{"共同处理", "☑03 与合成外部机构共同处理 □04 无交互", "checked"},
		{"明确缺主体", "☑02 委托____处理 □04 无交互", "issue_found"},
		{"明确内部主体", "☑03 与本单位内部合成部门共同处理 □04 无交互", "insufficient_evidence"},
		{"内部流转并无外部交互", "□01 对外提供给_____ ☑04 无交互", "checked"},
		{"已选无交互与已选对外提供冲突", "☑01 对外提供给合成外部机构 ☑04 无交互", "issue_found"},
	}
	for _, scenario := range scenarios {
		t.Run(scenario.name, func(t *testing.T) {
			doc := branchWordFixture(t, "表六（1/1）数据摸底调查表", [][]string{
				{"10单位间数据流转情况", "数据来源单位1本单位业务系统 数据流出单位1本单位统计部门"},
				{"11与其他数据处理者的交互情况", scenario.options},
			})
			checks := PlanAuditSubchecks([]Document{doc}, Unit{})
			index := slices.IndexFunc(checks, func(check AuditSubcheck) bool { return check.Key == filingExternalInteractionField })
			if index < 0 || checks[index].Status != scenario.want || len(checks[index].Evidence) == 0 {
				t.Errorf("外部交互应为 %s，实际 %+v", scenario.want, checks)
			}
		})
	}
}

type originalBranchTable struct {
	caption string
	rows    [][]string
}

// originalBranchFixture 用途 通过正式 Word 入口构造含多张物理表的合成备案表。
// 参数 t 和 tables 为测试环境和按原件顺序写入的表题及各行。
// 返回值 具有原件段落和单元格定位的合成表单。
func originalBranchFixture(t *testing.T, tables ...originalBranchTable) Document {
	t.Helper()
	var markup strings.Builder
	markup.WriteString(`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>`)
	for _, table := range tables {
		markup.WriteString("<w:p><w:r><w:t>" + table.caption + "</w:t></w:r></w:p><w:tbl>")
		writeObjectFieldRows(&markup, table.rows)
		markup.WriteString("</w:tbl>")
	}
	markup.WriteString("</w:body></w:document>")
	return parseSyntheticFilingDocx(t, markup.String())
}
