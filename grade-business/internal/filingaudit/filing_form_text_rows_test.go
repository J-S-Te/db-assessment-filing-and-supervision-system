package filingaudit

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

// legacyTextParagraphs 按官方备案表的旧版文字层布局列出合成段落：每格一段，栏名与实填各占一段。
func legacyTextParagraphs() []string {
	return []string{
		"网络安全等级保护备案表", "备 案 单 位：合成测试局（盖章）",
		"表一  单位基本情况",
		"单位名称", "合成测试局",
		"单位统一社会信用代码", "12345678901234567X",
		"单位地址", "浙江 省  台州 市", "椒江 区 详细地址 合成路1号",
		"邮政编码", "318000",
		"行政区划代码", "331001",
		"单位负责人", "姓   名", "张样", "职务/职称", "主任", "办公电话", "0000-00000000", "电子邮件", "test@example.com",
		"网络安全责任部门", "数据管理部",
		"网络安全责任部门联系人", "姓   名", "李样", "职务/职称", "科员",
		"数据安全管理部门", "数据管理部",
		"数据安全管理部门联系人", "姓   名", "王样", "职务/职称", "科员",
		"隶属关系", "□1中央  □2省(自治区、直辖市)  √3地(区、市、州、盟)", "□4县（区、市、旗）  □9其他",
		"单位类型", "□1党委机关  □2政府机关  √3事业单位  □4企业  □9其他",
		"行业类别", "□40统计  □41市场监督管理",
		"本次备案的定级对象数量", "1 个",
		"第二级定级对象数", "1个", "第三级定级对象数", "0个", "第四级定级对象数", "0个", "第五级定级对象数", "0个",
		"定级对象总数（含本次备案）", "3 个",
		"第一级定级对象数", "0个", "第二级定级对象数", "3个", "第三级定级对象数", "0个",
		"第四级定级对象数", "0个", "第五级定级对象数", "0个",
		"表二（1/1）定级对象情况",
		"定级对象", "合成系统",
		"定级对象编号", "2", "6", "0", "0", "1",
		"定级对象类型", "□通信网络设施 √信息系统（采用：√1云计算技术 □2移动互联技术",
		"□3物联网技术 □4工业控制技术 □5大数据技术 □9其他 ）", "□数据资源",
		"承载业务情况", "业务类型", "□1生产作业  □2指挥调度  □3内部办公  √4公众服务", "□9其他",
		"业务描述", "合成业务描述。",
		"网络服务情况", "服务范围", "□10全国  □11跨省（区、市） 跨 个", "√30地（市、区）内", "□99其它",
		"服务对象", "□1单位内部人员  □2社会公众人员 √3两者均包括  □9其他",
		"网络平台", "部署范围", "□1局域网  □2城域网  □3广域网  □9其他",
		"网络性质", "□1业务专网  □2互联网  源站IP地址范围", "域名  主要协议/端口", "□9其他",
		"网络互联情况", "□1与其他行业系统连接  □2与本行业其他单位系统连接", "□3与本单位其他系统连接  √9其它",
		"何时投入运行使用", "2026年 9月 10日",
		"是否是分系统", "□是  √否（如选择是请填下两项）",
		"上级系统名称", "上级系统所属单位名称",
		"表三（1/1）定级对象定级情况",
		"定级对象安全保护等级", "√第二级  □第三级  □第四级  □第五级",
		"定级时间", "2026年 9月 4日",
		"表四（1/1）新技术新应用场景信息表", "是否采用云计算技术", "√是  □否",
		"表五（1/1）定级对象提交材料情况", "网络拓扑结构及说明", "□有  □无  附件名称",
		"表六（1/1）数据摸底调查表",
		"数据名称", "合成业务数据",
		"拟定数据级别", "√1 一般数据", "□2重要及以上数据",
		"数据类别", "业务数据",
		"数据安全责任部门", "数据管理部",
		"数据安全负责人", "王样",
		"个人信息涉及情况", "□1涉及敏感个人信息  □2涉及未成年人的个人信息", "√3涉及一般个人信息  □4不涉及",
		"数据总量", "√1__30___GB/_____TB（根据数据量级在适合的量级处填写）",
		"√2__4___万条（若为个人信息，填写该数据涉及的个人信息条数）",
		"数据月增长量", "__1__GB/_______TB（根据数据量级在适合的量级处填写）",
		"数据来源（可多选）", "√1系统采集  √2系统产生  □3人工填报", "□4交易购买  □5共享交换  □9其他______________",
		"单位间数据流转情况", "数据来源单位1     无", "数据流出单位1     无",
		"与其他数据处理者的交互情况", "□1对外提供给", "□2委托                           处理",
		"□3与                         共同处理", "√4无交互",
		"数据存储位置（名称）", "□1私有云", "□2公有云", "□3混合云", "√4政务云：合成政务云", "□5非云计算平台",
	}
}

var historicalFixtureRows = map[int]map[string][]int{
	1: {
		"单位名称":          {1, 1},
		"单位统一社会信用代码":    {1, 1},
		"行政区划代码":        {1, 1},
		"隶属关系":          {1, 2},
		"本次备案的定级对象数量":   {1, 1},
		"第二级定级对象数":      {1, 1},
		"第三级定级对象数":      {1, 1},
		"第四级定级对象数":      {1, 1},
		"第五级定级对象数":      {1, 1},
		"定级对象总数（含本次备案）": {1, 1},
		"第一级定级对象数":      {1, 1},
	},
	2: {
		"定级对象":   {1, 1},
		"定级对象编号": {1, 1, 1, 1, 1, 1},
		"定级对象类型": {1, 3},
		"服务范围":   {1, 3},
		"服务对象":   {1, 1},
		"网络性质":   {1, 3},
		"网络互联情况": {1, 2},
	},
	6: {
		"数据名称":          {1, 1},
		"数据安全责任部门":      {1, 1},
		"数据安全负责人":       {1, 1},
		"个人信息涉及情况":      {1, 2},
		"数据总量":          {1, 2},
		"数据月增长量":        {1, 1},
		"数据来源（可多选）":     {1, 2},
		"单位间数据流转情况":     {1, 2},
		"与其他数据处理者的交互情况": {1, 4},
		"数据存储位置（名称）":    {1, 5},
	},
}

// legacyTextFilingFixture 用途 模拟已持久化的历史 DOC 结构化收据。
// 参数 paragraphs 为按正文顺序的段落文字。
// 返回值 各段带独立段号、已补出表一、表二、表六逻辑行的备案表。
func legacyTextFilingFixture(paragraphs []string) Document {
	doc := Document{Kind: form, FileName: "备案表.doc", AttachmentID: "filing_form"}
	for index, text := range paragraphs {
		doc.Lines = append(doc.Lines, Line{Location: fmt.Sprintf("第 %d 段", index+1), Text: text})
	}
	var table, page int
	for i, line := range doc.Lines {
		for n, heading := range []string{"表一", "表二", "表三", "表四", "表五", "表六"} {
			if strings.HasPrefix(line.Text, heading) {
				table, page = n+1, i+1
				break
			}
		}
		sizes := historicalFixtureRows[table][line.Text]
		if len(sizes) == 0 {
			continue
		}
		row := &filingFormRow{Table: table, Page: page, Legacy: true}
		start := i
		for _, size := range sizes {
			if start+size > len(doc.Lines) {
				break
			}
			cells := paragraphs[start : start+size]
			row.Cells = append(row.Cells, filingFormCell{Text: strings.Join(cells, " "),
				Line: start, End: start + size, Location: doc.Lines[start].Location})
			start += size
		}
		doc.Lines[i].FormRow = row
	}
	return doc
}

// legacyTextRow 用途 取出栏名所在段落的逻辑行。
// 参数 doc 为备案表，label 为栏名原文。
// 返回值 该栏的逻辑行；没有生成行时为空。
func legacyTextRow(doc Document, label string) *filingFormRow {
	for _, line := range doc.Lines {
		if row := line.FormRow; row != nil && row.Legacy && line.Text == label {
			return row
		}
	}
	return nil
}

// legacyTextReceipt 用途 取出指定字段的本地回执。
// 参数 t 为测试环境，plan 为本地回执列表，key 为字段标识。
// 返回值 该字段的回执，缺失时终止测试。
func legacyTextReceipt(t *testing.T, plan []AuditSubcheck, key string) AuditSubcheck {
	t.Helper()
	index := slices.IndexFunc(plan, func(check AuditSubcheck) bool { return check.Key == key })
	if index < 0 {
		t.Fatalf("缺少回执 %s，实际字段 %v", key, legacyTextReceiptKeys(plan))
	}
	return plan[index]
}

// legacyTextReceiptKeys 用途 列出回执里的全部字段标识，便于失败时定位。
// 参数 plan 为本地回执列表。
// 返回值 按顺序排列的字段标识。
func legacyTextReceiptKeys(plan []AuditSubcheck) []string {
	keys := make([]string, 0, len(plan))
	for _, check := range plan {
		keys = append(keys, check.Key)
	}
	return keys
}

// TestLegacyTextFilingRows 用途 验证旧版 DOC 文字层按栏名补出的逻辑行结构与 Word 表格读取规则一致。
// 参数 t 为官方备案表文字层布局的合成段落。
// 返回值 无。
func TestLegacyTextFilingRows(t *testing.T) {
	doc := legacyTextFilingFixture(legacyTextParagraphs())
	unit := legacyTextRow(doc, "单位名称")
	if unit == nil || !unit.Legacy || unit.Table != 1 || len(unit.Cells) != 2 ||
		unit.Cells[0].Text != "单位名称" || unit.Cells[1].Text != "合成测试局" ||
		unit.Cells[1].Line != unit.Cells[0].Line+1 || unit.Cells[1].End-unit.Cells[1].Line != 1 {
		t.Fatalf("单位名称应补出栏名加实填的一行：%+v", unit)
	}
	number := legacyTextRow(doc, "定级对象编号")
	if number == nil || number.Table != 2 || len(number.Cells) != 6 {
		t.Fatalf("分格编号应逐格保留：%+v", number)
	}
	scope := legacyTextRow(doc, "服务范围")
	if scope == nil || len(scope.Cells) != 2 || scope.Cells[1].End-scope.Cells[1].Line != 3 ||
		!strings.Contains(scope.Cells[1].Text, "√30地（市、区）内") {
		t.Fatalf("勾选框栏应合并到下一栏名前的全部实填段：%+v", scope)
	}
	for _, label := range []string{"单位负责人", "单位类型", "行业类别", "是否是分系统", "拟定数据级别", "表三（1/1）定级对象定级情况"} {
		if legacyTextRow(doc, label) != nil {
			t.Errorf("%s 只用于结束上一栏的取值范围，不应生成逻辑行", label)
		}
	}
	if count := len(filingSubcheckTables(doc, 1, 2, 6)); count != 3 {
		t.Fatalf("应按表一、表二、表六各成一张物理表，实际 %d", count)
	}
	structured := fixtureFormRow(doc, 1, 3, 4)
	if structured.Legacy || len(structured.Cells) != 2 {
		t.Fatal("物理 Word 表格不能误标为历史逻辑行")
	}
}

// TestLegacyTextFilingReceipts 用途 验证旧版 DOC 备案表的本地回执与 Word 版口径一致，
// 数字写在占位线中间的实填按已填写处理。
// 参数 t 为含配套定级报告的合成材料。
// 返回值 无。
func TestLegacyTextFilingReceipts(t *testing.T) {
	form := legacyTextFilingFixture(legacyTextParagraphs())
	report, _, _ := reportConclusionNameFixture(t, "合成系统")
	report.Lines = append(report.Lines,
		Line{Location: "第 91 段", Text: "（二）定级对象构成"},
		Line{Location: "第 92 段", Text: "该定级对象采用了云计算技术，系云服务客户。"})
	plan := PlanAuditSubchecks([]Document{form, report}, Unit{})
	for key, want := range map[string]string{
		"filing_unit_name":                      "insufficient_evidence",
		"filing_unit_credit_code":               "insufficient_evidence",
		"district_code":                         "checked",
		"filing_affiliation":                    "checked",
		"current_count":                         "checked",
		"total_count":                           "checked",
		"object_count_relation":                 "checked",
		"object_number":                         "checked",
		"report_conclusion_object_name":         "checked",
		"form_report_final_level":               "checked",
		"filing_service_scope":                  "checked",
		"filing_service_audience":               "checked",
		"filing_interconnection":                "checked",
		"filing_data_department":                "checked",
		"filing_data_officer":                   "checked",
		"filing_internal_data_flow":             "checked",
		"filing_external_data_interaction":      "checked",
		"filing_form_branch_personal_selection": "checked",
		"filing_form_branch_personal_count":     "checked",
		"filing_form_branch_monthly_growth":     "checked",
		"filing_table_1_count":                  "checked",
		"filing_table_2_count":                  "checked",
		"filing_table_3_count":                  "checked",
		"filing_table_4_count":                  "checked",
		"filing_table_5_count":                  "not_applicable",
		"filing_table_6_count":                  "insufficient_evidence",
	} {
		if got := legacyTextReceipt(t, plan, key); got.Status != want {
			t.Errorf("%s 应为 %s，实际 %s：%s", key, want, got.Status, got.Message)
		}
	}
	name := legacyTextReceipt(t, plan, "filing_unit_name")
	if !strings.Contains(name.Message, "已填写，本备案未绑定单位名录") ||
		!strings.Contains(name.Evidence[0].Quote, "合成测试局") {
		t.Fatalf("名录未绑定时应说明已填写并引用实填原文：%+v", name)
	}
	if number := legacyTextReceipt(t, plan, "object_number"); !strings.Contains(number.Message, "26001") ||
		len(number.Evidence) != 3 {
		t.Fatalf("分格编号应读为完整编号并引用三位顺序号：%+v", number)
	}
	if scope := legacyTextReceipt(t, plan, "filing_service_scope"); scope.Message == "" ||
		len(scope.Evidence) != 1 || !strings.Contains(scope.Evidence[0].Quote, "√30地（市、区）内") {
		t.Fatalf("已核回执应说明结果并引用实际勾选：%+v", scope)
	}
	for _, check := range plan {
		if check.Status == "issue_found" {
			t.Errorf("填写完整的旧版备案表不应出现确认缺陷：%s %s", check.Key, check.Message)
		}
	}
}

// TestLegacyTextFilingQuantityInBlankLines 用途 验证表六万条栏只带勾选序号时仍判空白，
// 序号后的占位线内写有数字才算填写。
// 参数 t 为含两种写法的合成备案表。
// 返回值 无。
func TestLegacyTextFilingQuantityInBlankLines(t *testing.T) {
	paragraphs := legacyTextParagraphs()
	index := slices.Index(paragraphs, "√2__4___万条（若为个人信息，填写该数据涉及的个人信息条数）")
	if index < 0 {
		t.Fatal("合成段落缺少万条栏")
	}
	for _, test := range []struct {
		text, want string
	}{
		{"√2___万条（若为个人信息，填写该数据涉及的个人信息条数）", "issue_found"},
		{"□2___万条（若为个人信息，填写该数据涉及的个人信息条数）", "issue_found"},
		{"√2 4万条（若为个人信息，填写该数据涉及的个人信息条数）", "checked"},
		{"4___万条", "checked"},
	} {
		changed := slices.Clone(paragraphs)
		changed[index] = test.text
		plan := PlanAuditSubchecks([]Document{legacyTextFilingFixture(changed)}, Unit{})
		if got := legacyTextReceipt(t, plan, "filing_form_branch_personal_count"); got.Status != test.want {
			t.Errorf("万条栏“%s”应为 %s，实际 %s：%s", test.text, test.want, got.Status, got.Message)
		}
	}
}

// TestLegacyTextFilingMissingTableStaysPending 用途 验证旧版 DOC 缺少一类表的标题时只保留待核，
// 不按完整范围判缺整表。
// 参数 t 为删去表六的合成备案表。
// 返回值 无。
func TestLegacyTextFilingMissingTableStaysPending(t *testing.T) {
	paragraphs := legacyTextParagraphs()
	end := slices.Index(paragraphs, "表六（1/1）数据摸底调查表")
	if end < 0 {
		t.Fatal("合成段落缺少表六标题")
	}
	plan := PlanAuditSubchecks([]Document{legacyTextFilingFixture(paragraphs[:end])}, Unit{})
	for _, key := range []string{"filing_table_1_count", "filing_table_6_count"} {
		got := legacyTextReceipt(t, plan, key)
		if got.Status != "insufficient_evidence" || strings.Contains(got.Message, "缺整表") {
			t.Errorf("%s 在范围不完整时应保持待核且不判缺整表，实际 %s：%s", key, got.Status, got.Message)
		}
	}
}

// TestLegacyTextFilingCountRequiresTableBody 用途 验证标题只有表内栏目佐证后才能计入张数。
// 参数 t 为保留同一组标题、替换表三表体的合成备案表测试。
// 返回值 无。
func TestLegacyTextFilingCountRequiresTableBody(t *testing.T) {
	paragraphs := legacyTextParagraphs()
	start := slices.Index(paragraphs, "表三（1/1）定级对象定级情况")
	end := slices.Index(paragraphs, "表四（1/1）新技术新应用场景信息表")
	for _, body := range [][]string{nil, {"说明：表三另请经办人核对。"}} {
		changed := slices.Replace(slices.Clone(paragraphs), start+1, end, body...)
		doc := legacyTextFilingFixture(changed)
		inventory := readFilingTableInventory([]Document{doc}, Unit{})
		if len(inventory.sheets[3]) != 0 || !inventory.unrecognized[3] {
			t.Errorf("仅标题或无关正文应记录为表体待核，实际计数 %d", len(inventory.sheets[3]))
		}
		check := legacyTextReceipt(t, PlanAuditSubchecks([]Document{doc}, Unit{}), "filing_table_3_count")
		if check.Status != "insufficient_evidence" || strings.Contains(check.Message, "缺整表") {
			t.Errorf("仅标题或无关正文应待核，实际 %s：%s", check.Status, check.Message)
		}
	}
	dated := slices.Replace(slices.Clone(paragraphs), start+1, end, "定级时间", "2026年 9月 4日")
	doc := legacyTextFilingFixture(dated)
	check := legacyTextReceipt(t, PlanAuditSubchecks([]Document{doc}, Unit{}), "filing_table_3_count")
	if check.Status != "checked" {
		t.Errorf("可向原件确认表三日期栏和实填时仍应计入张数，实际 %s：%s", check.Status, check.Message)
	}
}

// TestFilingInventoryUnitKey 用途 验证封面单位名称的用章标记不会把同一单位当成两个。
// 参数 t 为无。
// 返回值 无。
func TestFilingInventoryUnitKey(t *testing.T) {
	for _, text := range []string{"合成测试局（盖章）", "合成测试局(公章)", "合成测试局 "} {
		if got := filingInventoryUnitKey(text); got != "合成测试局" {
			t.Errorf("%q 归一后应为合成测试局，实际 %q", text, got)
		}
	}
	if got := filingInventoryUnitKey("甲局"); got == filingInventoryUnitKey("乙局") {
		t.Fatal("不同单位名称不能归一为同一值")
	}
}

// TestFilingQuantityFilled 用途 验证数量栏区分勾选序号与占位线内的实填数字。
// 参数 t 为无。
// 返回值 无。
func TestFilingQuantityFilled(t *testing.T) {
	for _, test := range []struct {
		text string
		want bool
	}{
		{"√2__4___万条", true}, {"√2___万条", false}, {"√2万条", false}, {"2万条", true},
		{"□2___万条", false}, {"☐ ２＿＿万条", false}, {"□\u00a02___万条", false},
		{"1.5GB  ___万条", false}, {"√2 4万条", true}, {"√2__1.5___万条", true},
	} {
		if got := filingQuantityFilled(test.text, personalCountValue); got != test.want {
			t.Errorf("万条栏 %q 应为 %v，实际 %v", test.text, test.want, got)
		}
	}
	for _, test := range []struct {
		text string
		want bool
	}{
		{"__1__GB/_______TB", true}, {"√1___GB/_____TB", false}, {"√1__30___GB/_____TB", true},
		{"2.5 GB", true}, {"___GB/___TB", false}, {"□1___GB/_____TB", false},
	} {
		if got := filingQuantityFilled(test.text, filingGrowthQuantity); got != test.want {
			t.Errorf("容量栏 %q 应为 %v，实际 %v", test.text, test.want, got)
		}
	}
}
