package filingaudit

import (
	"slices"
	"strings"
	"testing"
)

// TestFilingOriginalReceiptsUseFilledCells 用途 验证原版备案表的并排字段、条件分支和跨件取证。
// 参数 t 为使用正式 Word 解析入口的回归测试上下文。
// 返回值 无。
func TestFilingOriginalReceiptsUseFilledCells(t *testing.T) {
	tables := inventoryFixtureTables("第二级")
	tables[0].rows = append(tables[0].rows,
		[]string{"网络安全责任部门联系人", "姓 名 周宁"})
	tables[1].rows = [][]string{
		{"定级对象", "合成甲系统", "定级对象编号", "2", "6", "0", "0", "1"},
	}
	tables[2].rows = [][]string{
		{"定级对象安全保护等级", "☑第二级 □第三级 □第四级 □第五级"},
		{"是否有上级行业主管部门", "□有 ☑无（如选择有请填下两项）"},
	}
	tables[3].rows = [][]string{
		{"是否采用云计算技术", "☑是 □否"},
		{"云计算服务模式", "☑基础设施即服务IaaS \uf030 □平台即服务PaaS □软件即服务SaaS □其他_____"},
	}
	tables[4].rows = [][]string{{"01网络拓扑及说明", "□有 □无 附件名称"}}
	formDoc := inventoryWordFixture(t, "", tables)
	reportDoc, _, _ := reportConclusionNameFixture(t, "合成甲系统")
	reportDoc.Lines = append([]Line{
		{Text: "（五）安全责任", Location: "第 201 段"},
		{Text: "合成备案单位信息化中心负责人周宁（身份证号码：已脱敏）为直接负责的主管人员。", Location: "第 202 段"},
	}, reportDoc.Lines...)
	checks := PlanAuditSubchecks([]Document{formDoc, reportDoc}, Unit{})
	for key, want := range map[string]string{
		reportConclusionNameField: "checked", personnelContactField: "checked", filingObjectField: "checked",
		"filing_table_4_count": "checked", "filing_table_5_count": "not_applicable",
		filingBranchPrefix + "materials_applicability": "not_applicable",
		filingBranchPrefix + "grading_07_status":       "checked", filingBranchPrefix + "cloud_service_mode": "checked",
	} {
		index := slices.IndexFunc(checks, func(check AuditSubcheck) bool { return check.Key == key })
		if index < 0 {
			t.Errorf("缺少字段回执 %s", key)
		} else if check := checks[index]; check.Status != want || len(check.Evidence) == 0 {
			t.Errorf("%s 应为 %s 且引用实填证据，实际 %+v", key, want, check)
		} else if key == filingObjectField && (!strings.Contains(check.Message, "26001") ||
			len(check.Evidence) != 3 || check.Evidence[2].Quote != "1") {
			t.Errorf("应结清实际五位编号并保留三个顺序号格：%+v", check)
		}
	}
	if slices.ContainsFunc(checks, func(check AuditSubcheck) bool {
		return strings.HasPrefix(check.Key, filingBranchPrefix+"materials_01")
	}) {
		t.Fatal("二级对象不应登记表五附件子项")
	}
}

// TestAuditIssuesKeepsUnconfirmedUnitSelectionOutOfDefects 用途 防止单位名录缺陷把行业待核升级为补正。
// 参数 t 为规则结果和逐条意见的发布测试上下文。
// 返回值 无。
func TestAuditIssuesKeepsUnconfirmedUnitSelectionOutOfDefects(t *testing.T) {
	ref := Evidence{AttachmentID: "form", Location: "第 142 段", Quote: "☑45卫生"}
	issues := AuditIssues([]Result{{RuleID: UnitInformationRuleID, Status: "fail", Evidence: []Evidence{ref},
		Message:  "表一12单位类型和表一13行业类别勾选☑45卫生，登记依据不足。",
		findings: []reviewFinding{{Kind: "defect", Field: "filing_unit_credit_code", Text: "信用代码与单位名录不一致"}},
	}}, nil)
	if len(issues) != 2 || issues[0].Status != "confirmed" || issues[1].Status != "pending" {
		t.Fatalf("保留信用代码差异，并将没有登记证据的勾选意见列为待核：%+v", issues)
	}
	ref.Quote = "☑事业单位 ☑社会团体"
	multiple := AuditIssues([]Result{{RuleID: UnitInformationRuleID, Status: "fail",
		Message: "表一12单位类型同时勾选了两项，登记依据不足", Evidence: []Evidence{ref}}}, nil)
	if len(multiple) != 1 || multiple[0].Status != "confirmed" {
		t.Fatalf("原件已证实的多选缺陷须保留：%+v", multiple)
	}
}

// TestAuditIssuesOmitsSettledCountComparison 用途 阻止表一数量和报告最终等级一致的说明进入待核。
// 参数 t 为已结清比对和仍缺依据的编号结果测试上下文。
// 返回值 无。
func TestAuditIssuesOmitsSettledCountComparison(t *testing.T) {
	issues := AuditIssues([]Result{{RuleID: "object_number", Status: "manual",
		Message: "表一14本次第二级定级对象数为1，与报告R14最终第二级一致\n【待核实】请核对表二 02 定级对象编号右侧的四位顺序号"}}, nil)
	if len(issues) != 1 || !strings.Contains(issues[0].Message, "表二 02") {
		t.Fatalf("仅编号应进入待核：%+v", issues)
	}
}

// TestFilingCountSummaryRetainsMixedDefect 用途 确保数量缺陷与另一个一致结果共句时仍保留待办。
// 参数 t 为旧格式终审摘要的测试上下文。
// 返回值 无。
func TestFilingCountSummaryRetainsMixedDefect(t *testing.T) {
	issues := AuditIssues([]Result{{RuleID: "object_number", Status: "manual",
		Message: "表一14第三等级计数填错，报告R14与表三最终等级一致"}}, nil)
	if len(issues) != 1 {
		t.Fatalf("同句中的数量问题不能被另一个一致结果抵消：%+v", issues)
	}
}

// TestTableFiveKeepsConflictingSingletonGradesPending 用途 防止用互相矛盾的分级证据豁免表五。
// 参数 t 为使用物理 Word 表格的回归测试上下文。
// 返回值 无。
func TestTableFiveKeepsConflictingSingletonGradesPending(t *testing.T) {
	tables := inventoryFixtureTables("第三级")
	tables[1].rows = [][]string{{"定级对象", "合成甲系统", "定级对象编号", "260001"}}
	tables[2].rows = [][]string{{"定级对象安全保护等级", "☑第二级 □第三级"}}
	tables[4].rows = [][]string{{"01网络拓扑及说明", "□有 □无 附件名称"}}
	checks := PlanAuditSubchecks([]Document{inventoryWordFixture(t, "", tables)}, Unit{})
	check := branchTestCheck(t, checks, "materials_applicability")
	if check.Status != "insufficient_evidence" {
		t.Fatalf("表一三级与表三二级冲突时仍须核对适用性：%+v", check)
	}
	count := filingCountFixtureCheck(t, []Document{inventoryWordFixture(t, "", tables)}, 5)
	if count.Status != "insufficient_evidence" {
		t.Fatalf("表五的预期张数也应保留等级冲突：%+v", count)
	}
}

// TestFilingTableTwoRetainsInlineLegacyValues 用途 保护名称及编号与标签写在同格的旧式备案表。
// 参数 t 为原件整表清点的回归测试上下文。
// 返回值 无。
func TestFilingTableTwoRetainsInlineLegacyValues(t *testing.T) {
	tables := inventoryFixtureTables("第二级")
	tables[1].rows = [][]string{{"定级对象：合成甲系统"}, {"定级对象编号：260001"}}
	check := filingCountFixtureCheck(t, []Document{inventoryWordFixture(t, "", tables)}, 4)
	if check.Status != "checked" {
		t.Fatalf("旧式同格对象仍可关联表四：%+v", check)
	}
}

// TestFilingTableTwoKeepsAdjacentFieldOutOfName 用途 验证空名称右边的编号标签不会被当成对象名称。
// 参数 t 为原版备案表物理单元格的回归测试上下文。
// 返回值 无。
func TestFilingTableTwoKeepsAdjacentFieldOutOfName(t *testing.T) {
	tables := inventoryFixtureTables("第二级")
	tables[1].rows = [][]string{{"定级对象", "定级对象编号", "260001"}}
	form := inventoryWordFixture(t, "", tables)
	names, known := filingTableTwoNames(form)
	if !known || len(names) != 0 {
		t.Fatalf("名称标签应可定位，值应为空：%+v", names)
	}
}

// TestFilingIssueConsolidationKeepsOneCardPerProvenFact 用途 验证同原件的等级错标与存储说明各归并为一条。
// 参数 t 为同一问题的多种表述及独立报告问题的测试上下文。
// 返回值 无。
func TestFilingIssueConsolidationKeepsOneCardPerProvenFact(t *testing.T) {
	grade := Evidence{AttachmentID: "report", Location: "第 71 段", Quote: "第一级"}
	degree := Evidence{AttachmentID: "report", Location: "第 67 段", Quote: "一般损害"}
	storage := Evidence{AttachmentID: "report", Location: "第 48 段", Quote: "数据处理活动仅涉及数据传输与使用，自身不存储公卫业务数据"}
	actualStorage := Evidence{AttachmentID: "report", Location: "第 47 段", Quote: "当前数据存储量约1.5 GB"}
	other := storage
	other.AttachmentID = "another-report"
	otherStorage := actualStorage
	otherStorage.AttachmentID = "another-report"
	separateStorage := Evidence{AttachmentID: "report", Location: "第 90 段", Quote: "日志数据另行存储在备份环境"}
	raw := []Issue{
		{ID: "matrix", RuleID: "protection_level", Code: "R09", Status: "confirmed", Kind: "defect",
			Message: "报告R09表一底纹标为一般损害第一级，与正文第二级不一致", Evidence: []Evidence{grade, degree}},
		{ID: "matrix-repeat", RuleID: "protection_level", Status: "confirmed", Kind: "defect",
			Message: "定级报告R09 表一底纹标为一般损害（第一级），与正文论证不一致，业务信息按模板应为第二级", Evidence: []Evidence{grade}},
		{ID: "storage", RuleID: "carried_data", Code: "R04", Status: "confirmed", Kind: "defect",
			Message: "报告第48段称自身不存储公卫业务数据，与修改记录的存储说明不一致", Evidence: []Evidence{storage, actualStorage}},
		{ID: "storage-repeat", RuleID: "carried_data", Status: "confirmed", Kind: "defect",
			Message: "报告第48段只说明数据传输与使用，与文中的数据库存储活动矛盾", Evidence: []Evidence{storage, actualStorage}},
		{ID: "other-report", RuleID: "carried_data", Status: "confirmed", Kind: "defect",
			Message: "报告第48段只说明数据传输与使用，与文中的数据库存储活动矛盾", Evidence: []Evidence{other, otherStorage}},
		{ID: "separate-storage", RuleID: "carried_data", Status: "confirmed", Kind: "defect",
			Message: "报告第48段只说明数据传输与使用，与第90段实际存储日志的声明矛盾", Evidence: []Evidence{storage, separateStorage}},
		{ID: "separate-grade", RuleID: "protection_level", Status: "confirmed", Kind: "defect",
			Message: "报告表一第71段的第一级单元格涂灰，与正文第三级冲突", Evidence: []Evidence{grade}},
	}
	issues := consolidateAuditIssues(raw, nil, true)
	if got := len(issues); got != 5 || issues[0].ID != "matrix" || issues[1].ID != "storage" ||
		issues[2].ID != "other-report" || issues[3].ID != "separate-storage" || issues[4].ID != "separate-grade" {
		t.Fatalf("应按同一原件的实际问题归并并保留独立报告：%+v", issues)
	}
	if historical := ConsolidateAuditIssues(raw, nil); len(historical) != len(raw) {
		t.Fatalf("历史批次中的独立问题标识须保留：%+v", historical)
	}
}
