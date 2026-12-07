package filingaudit

import (
	"slices"
	"strings"
	"testing"
)

// TestFilingBranchCountsOnlyTheExplicitCloudRole 用途 验证云服务商和客户的必填位置独立。
// 参数 t 为使用正式 Word 解析器的合成场景上下文。
// 返回值 无。
func TestFilingBranchCountsOnlyTheExplicitCloudRole(t *testing.T) {
	doc := branchWordFixture(t, "表四 新技术新应用场景", [][]string{
		{"是否采用云计算技术", "☑是 □否"},
		{"责任主体类型", "☑云服务商 □云服务客户"},
		{"服务模式", "☑IaaS □PaaS □SaaS □其他"},
		{"部署模式", "☑公有云 □私有云 □混合云"},
		{"客户数量", "0"}, {"基础设施地点", ""}, {"平台运维地点", "合成平台机房"},
		{"云服务客户运维地点", ""},
	})
	coverage := Coverage{Subchecks: planFilingBranchSubchecks([]Document{doc})}
	AttachWordEvidenceAnchors([]Document{doc}, nil, &coverage, nil)
	gap := branchTestCheck(t, coverage.Subchecks, "cloud_provider_infrastructure")
	if gap.Status != "issue_found" || gap.finding.Kind != "defect" || gap.ScopeKey == "" ||
		gap.target.Location == "" || !slices.ContainsFunc(gap.Evidence, func(ref Evidence) bool {
		return ref.Quote == "基础设施地点" && ref.WordAnchor.Row == 6 && ref.WordAnchor.Column == 1
	}) {
		t.Fatalf("云服务商实际空白需要独立结构化证据：%+v", gap)
	}
	if check := branchTestCheck(t, coverage.Subchecks, "cloud_provider_customer_count"); check.Status != "checked" {
		t.Errorf("已填写 0 是有效数量：%+v", check)
	}
	if slices.ContainsFunc(coverage.Subchecks, func(check AuditSubcheck) bool {
		return strings.HasPrefix(check.Key, "filing_form_branch_cloud_customer_")
	}) {
		t.Errorf("未选云服务客户不能启用客户分支：%+v", coverage.Subchecks)
	}
}

// TestFilingBranchSuppressesUncertainCloudRoles 用途 验证不可辨认的角色不触发该角色的缺项。
// 参数 t 为选项未勾、预印标签及冲突标记的合成测试上下文。
// 返回值 无。
func TestFilingBranchSuppressesUncertainCloudRoles(t *testing.T) {
	for _, role := range []string{"□云服务商 □云服务客户", "云服务商 云服务客户", "☑云服务商 □云服务商"} {
		t.Run(role, func(t *testing.T) {
			doc := branchWordFixture(t, "表四 新技术新应用场景", [][]string{
				{"是否采用云计算", "☑是 □否"}, {"责任主体类型", role},
				{"客户数量", ""}, {"云服务商名称", ""},
			})
			checks := planFilingBranchSubchecks([]Document{doc})
			if check := branchTestCheck(t, checks, "cloud_role"); check.Status != "insufficient_evidence" {
				t.Errorf("角色选项尚未确认：%+v", check)
			}
			for _, check := range checks {
				if check.Status == "issue_found" {
					t.Errorf("无角色证据不应生成分支缺陷：%+v", check)
				}
			}
		})
	}
}

// TestFilingBranchChecksMaterialStatusAndNameSeparately 用途 验证表五六行状态和自身附件名。
// 参数 t 为实际表头、各类状态和缺失列的合成测试上下文。
// 返回值 无。
func TestFilingBranchChecksMaterialStatusAndNameSeparately(t *testing.T) {
	doc := gradedBranchMaterialsFixture(t, [][]string{
		{"序号", "材料名称", "有／无", "附件名称"},
		{"01", "拓扑及说明", "☑有 □无", ""},
		{"02", "安全组织架构及制度清单", "☑有 □无", "合成安全制度清单"},
		{"03", "建设或整改方案", "□有 ☑无", ""},
		{"04", "专用产品清单及适用证书或许可", "☑有 ☑无", ""},
		{"05", "安全服务清单", "□有 ☑无", "合成安全服务清单"},
		{"06", "行业主管部门指导定级文件", "☑有 □无"},
	})
	checks := planFilingBranchSubchecks([]Document{doc})
	for _, tc := range []struct{ field, want string }{
		{"materials_01_status", "checked"}, {"materials_01_attachment", "issue_found"},
		{"materials_02_status", "checked"}, {"materials_02_attachment", "checked"},
		{"materials_03_status", "checked"}, {"materials_03_attachment", "not_applicable"},
		{"materials_04_status", "insufficient_evidence"}, {"materials_04_attachment", "insufficient_evidence"},
		{"materials_05_status", "checked"}, {"materials_05_attachment", "issue_found"},
		{"materials_06_status", "checked"}, {"materials_06_attachment", "insufficient_evidence"},
	} {
		check := branchTestCheck(t, checks, tc.field)
		if check.Status != tc.want || check.target.Location == "" || check.ScopeKey == "" ||
			(check.Status == "issue_found" && (check.finding.Kind != "defect" || len(check.Evidence) < 2)) {
			t.Errorf("材料栏 %s 期望 %s，实际 %+v", tc.field, tc.want, check)
		}
	}
}

// TestFilingBranchSkipsUnknownLayoutAndUnrelatedValues 用途 验证物理列缺失或无标签时保留待核。
// 参数 t 为缺少表头、缺少值格及同名重复字段的合成测试上下文。
// 返回值 无。
func TestFilingBranchSkipsUnknownLayoutAndUnrelatedValues(t *testing.T) {
	doc := gradedBranchMaterialsFixture(t, [][]string{
		{"01", "拓扑及说明", "☑有 □无", ""},
		{"02", "安全组织架构及制度清单", "☑有 □无", "附件名称", ""},
	})
	checks := planFilingBranchSubchecks([]Document{doc})
	if check := branchTestCheck(t, checks, "materials_01_attachment"); check.Status != "insufficient_evidence" {
		t.Errorf("没有表头或同行标签时，右邻空格不可判附件名称缺失：%+v", check)
	}
	if check := branchTestCheck(t, checks, "materials_02_attachment"); check.Status != "issue_found" {
		t.Errorf("同行明确的附件名称格为空，可独立判定：%+v", check)
	}
}

// TestFilingBranchLocatesReportNameWithoutCrossMaterialClaim 用途 验证表三报告附件各自取证。
// 参数 t 为表三同行状态、空格和已填写附件名的合成测试上下文。
// 返回值 无。
func TestFilingBranchLocatesReportNameWithoutCrossMaterialClaim(t *testing.T) {
	doc := branchWordFixture(t, "表三 定级对象定级情况", [][]string{
		{"05", "定级报告", "☑有 □无", "附件名称："},
		{"06", "评审状态", "☑已评审 □未评审", "附件名称：合成评审意见"},
		{"07", "上级行业主管部门", "□有 ☑无"},
		{"08", "上级行业主管部门名称", ""},
		{"09", "审核状态", "☑已审核 □未审核", "附件名称："},
	})
	checks := planFilingBranchSubchecks([]Document{doc})
	for _, tc := range []struct{ field, want string }{
		{"grading_05_status", "checked"}, {"grading_05_attachment", "issue_found"},
		{"grading_06_attachment", "checked"}, {"grading_07_status", "checked"},
	} {
		if check := branchTestCheck(t, checks, tc.field); check.Status != tc.want {
			t.Errorf("表三 %s 期望 %s，实际 %+v", tc.field, tc.want, check)
		}
	}
	for _, check := range checks {
		if (strings.Contains(check.Key, "grading_08") || strings.Contains(check.Key, "grading_09")) &&
			check.Status == "issue_found" {
			t.Errorf("明确无上级主管部门，不可触发 08 或 09 缺项：%+v", check)
		}
	}
}

// branchWordFixture 用途 通过正式 Word 入口构造一张包含模板栏位的本地合成原件。
// 参数 t、caption、rows 为测试上下文、表题和同行物理单元格。
// 返回值 含段落与物理行列来源的表单。
func branchWordFixture(t *testing.T, caption string, rows [][]string) Document {
	t.Helper()
	var markup strings.Builder
	markup.WriteString(`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">`)
	markup.WriteString(`<w:body><w:p><w:r><w:t>` + caption + `</w:t></w:r></w:p><w:tbl>`)
	writeObjectFieldRows(&markup, rows)
	markup.WriteString(`</w:tbl></w:body></w:document>`)
	return parseSyntheticFilingDocx(t, markup.String())
}

// branchTestCheck 用途 按字段查找一条前置回执。
// 参数 t、plan、key 为测试上下文、回执清单和字段短名。
// 返回值 对应回执，缺失时终止当前测试。
func branchTestCheck(t *testing.T, plan []AuditSubcheck, key string) AuditSubcheck {
	t.Helper()
	for _, check := range plan {
		if check.Key == "filing_form_branch_"+key {
			return check
		}
	}
	t.Fatalf("未登记 %s：%+v", key, plan)
	return AuditSubcheck{}
}

// TestFilingBranchKeepsTechnologySectionsAndAdjacentFieldsSeparate 用途 验证同一行两栏和不同技术段各自取值。
// 参数 t 为多角色、多技术及同名字段的合成测试上下文。
// 返回值 无。
func TestFilingBranchKeepsTechnologySectionsAndAdjacentFieldsSeparate(t *testing.T) {
	doc := branchWordFixture(t, "表四 新技术新应用场景", [][]string{
		{"是否采用云计算技术", "☑是 □否"}, {"责任主体类型", "☑云服务商 ☑云服务客户"},
		{"云服务商名称", "合成云服务商", "平台名称", "测试云平台"},
		{"基础设施地点", "云服务机房"}, {"客户运维地点", ""},
		{"是否采用移动互联技术", "☑是 □否"}, {"移动应用软件或小程序名称", ""},
		{"是否采用物联网技术", "□是 ☑否"}, {"系统感知层", ""},
		{"是否采用工业控制技术", "☑是 □否"}, {"系统组成", "☑现场控制 □在线监控"},
		{"是否采用大数据技术", "☑是 □否"}, {"系统组成", "☑大数据平台 ☑大数据资源"},
		{"基础设施地点", ""}, {"大数据平台名称", "合成数据平台"},
	})
	checks := planFilingBranchSubchecks([]Document{doc})
	for _, tc := range []struct{ field, want string }{
		{"cloud_customer_provider", "checked"}, {"cloud_customer_platform", "checked"},
		{"cloud_customer_location", "issue_found"}, {"cloud_provider_infrastructure", "checked"},
		{"mobile_application", "issue_found"}, {"industrial_components", "checked"},
		{"bigdata_platform_infrastructure", "issue_found"}, {"bigdata_application_platform", "checked"},
	} {
		if check := branchTestCheck(t, checks, tc.field); check.Status != tc.want {
			t.Errorf("表四 %s 期望 %s，实际 %+v", tc.field, tc.want, check)
		}
	}
	if slices.ContainsFunc(checks, func(check AuditSubcheck) bool {
		return check.Key == "filing_form_branch_iot_perception"
	}) {
		t.Error("明确未采用物联网时，感知层不应被登记为必填")
	}
}

// TestFilingBranchDoesNotTreatEarlierChecklistRowAsHeader 用途 验证表五上一行的附件标签不能证明下一行列关系。
// 参数 t 为没有独立列头但一行内具有附件标签的合成测试上下文。
// 返回值 无。
func TestFilingBranchDoesNotTreatEarlierChecklistRowAsHeader(t *testing.T) {
	doc := gradedBranchMaterialsFixture(t, [][]string{
		{"01", "拓扑及说明", "☑有 □无", "附件名称", "合成材料"},
		{"02", "安全组织架构及制度清单", "☑有 □无", ""},
	})
	checks := planFilingBranchSubchecks([]Document{doc})
	check := branchTestCheck(t, checks, "materials_02_attachment")
	if check.Status != "insufficient_evidence" {
		t.Fatalf("同列的上一行字段标签不是表头：%+v", check)
	}
}

// gradedBranchMaterialsFixture 用途 为表五字段测试提供已确认的同对象三级表三。
// 参数 t 和 rows 为合成测试环境及表五实际清单行。
// 返回值 经过生产 Word 入口读取的同对象表三和表五。
func gradedBranchMaterialsFixture(t *testing.T, rows [][]string) Document {
	t.Helper()
	return originalBranchFixture(t,
		originalBranchTable{"表三 定级对象定级情况", [][]string{
			{"定级对象名称", "合成系统"}, {"03定级对象安全保护等级", "☑第三级 □第四级"},
		}},
		originalBranchTable{"表五 定级对象提交材料情况", append([][]string{{"定级对象名称", "合成系统"}}, rows...)},
	)
}
