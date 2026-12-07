package filingaudit

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

// TestFilingTableCoverageFindsEntireMissingTables 用途 验证同一份可定位的完整备案范围可报告缺整表。
// 参数 t 为覆盖全部六种物理表、两种适用门槛及实际采用技术的合成 Word 环境。
// 返回值 无。
func TestFilingTableCoverageFindsEntireMissingTables(t *testing.T) {
	base := inventoryFixtureTables("第三级")
	for _, number := range []int{1, 2, 3, 4, 5, 6} {
		t.Run(fmt.Sprint(number), func(t *testing.T) {
			tables := slices.DeleteFunc(slices.Clone(base), func(table originalBranchTable) bool {
				return strings.HasPrefix(table.caption, "表"+[]string{"", "一", "二", "三", "四", "五", "六"}[number])
			})
			doc := inventoryWordFixture(t, "", tables)
			check := filingCountFixtureCheck(t, []Document{doc}, number)
			if check.Status != "issue_found" || !strings.Contains(check.Message, "缺") || len(check.Evidence) == 0 {
				t.Fatalf("可定位的整表缺失应明确报告，实际 %+v", check)
			}
		})
	}
}

// TestFilingTableCoverageSeparatesEligibilityAndReadability 用途 覆盖部分表、二级门槛、多张分类与编号。
// 参数 t 为带真实单元格和不同材料范围的合成 Word 环境。
// 返回值 无。
func TestFilingTableCoverageSeparatesEligibilityAndReadability(t *testing.T) {
	tables := inventoryFixtureTables("第二级")
	tables = slices.DeleteFunc(tables, func(table originalBranchTable) bool {
		return strings.HasPrefix(table.caption, "表五")
	})
	doc := inventoryWordFixture(t, "", tables)
	if got := filingCountFixtureCheck(t, []Document{doc}, 5); got.Status != "not_applicable" {
		t.Fatalf("二级表五应为不适用，实际 %+v", got)
	}
	if got := filingCountFixtureCheck(t, []Document{doc}, 6); got.Status != "insufficient_evidence" ||
		!strings.Contains(got.Message, "数据分类") {
		t.Fatalf("二级适用表六且已见一张，分类清单未知时不强设总数，实际 %+v", got)
	}
	for _, notice := range []string{"本次仅提供部分备案表", "本文件仅包含表一至表三，表四至表六另附。", "说明：表四至表六另附。"} {
		partial := inventoryWordFixture(t, notice, tables[:3])
		if got := filingCountFixtureCheck(t, []Document{partial}, 6); got.Status != "insufficient_evidence" {
			t.Fatalf("部分原件 %q 的表六不能判整表缺失，实际 %+v", notice, got)
		}
	}
	missing := inventoryWordFixture(t, "", tables[:3])
	unknownPackage := Document{AttachmentID: "附件截断", FileName: "补充原件.zip", Kind: "filing_package",
		UnreadableReason: "归档读取不完整"}
	if got := filingCountFixtureCheck(t, []Document{missing, unknownPackage}, 6); got.Status != "insufficient_evidence" {
		t.Fatalf("归档内可能还有表六，实际 %+v", got)
	}
}

// TestFilingTableCoverageKeepsDifferentObjectsSeparate 用途 防止二三级对象之间用同数量的表五互相补位。
// 参数 t 为多对象已明确注明表五归属的合成 Word 环境。
// 返回值 无。
func TestFilingTableCoverageKeepsDifferentObjectsSeparate(t *testing.T) {
	tables := inventoryFixtureTables("第二级")
	tables[0].rows[1][1], tables[0].rows[1][5] = "2", "1"
	tables = append(tables,
		originalBranchTable{"表二 定级对象情况", [][]string{{"定级对象名称", "合成乙系统"}, {"定级对象编号", "260002"}}},
		originalBranchTable{"表三 定级对象定级情况", [][]string{{"定级对象名称", "合成乙系统"}, {"03定级对象安全保护等级", "☑第三级"}}},
	)
	doc := inventoryWordFixture(t, "", tables)
	got := filingCountFixtureCheck(t, []Document{doc}, 5)
	if got.Status != "issue_found" || !strings.Contains(got.Message, "合成乙系统") || !strings.Contains(got.Message, "合成甲系统") {
		t.Fatalf("表五虽有一张但属于二级对象，三级对象仍缺整表，实际 %+v", got)
	}
}

// TestFilingTableCoverageDoesNotGuessTechnology 用途 验证未勾选模板及仅某项选否不等于无新技术。
// 参数 t 为当前对象技术原格证据缺失的合成 Word 环境。
// 返回值 无。
func TestFilingTableCoverageDoesNotGuessTechnology(t *testing.T) {
	tables := inventoryFixtureTables("第三级")
	tables[1].rows[2] = []string{"是否采用云计算技术", "□是 ☑否"}
	tables = slices.DeleteFunc(tables, func(table originalBranchTable) bool {
		return strings.HasPrefix(table.caption, "表四")
	})
	doc := inventoryWordFixture(t, "", tables)
	if got := filingCountFixtureCheck(t, []Document{doc}, 4); got.Status != "insufficient_evidence" {
		t.Fatalf("其他技术未知时应列待核，实际 %+v", got)
	}
	tables[1].rows[2] = []string{"是否采用新技术新应用", "□是 ☑否"}
	doc = inventoryWordFixture(t, "", tables)
	if got := filingCountFixtureCheck(t, []Document{doc}, 4); got.Status != "not_applicable" {
		t.Fatalf("明确总项选否时表四不适用，实际 %+v", got)
	}
}

// TestFilingTableCoveragePublishesOnlyLocalWholeTableDefects 用途 验证整表缺陷只由本地证据回执发布。
// 参数 t 为无法确认完整性的模型回包及本地已确认缺表的测试环境。
// 返回值 无。
func TestFilingTableCoveragePublishesOnlyLocalWholeTableDefects(t *testing.T) {
	const text = "表五缺整表。"
	doc := inventoryWordFixture(t, "", inventoryFixtureTables("第三级")[:3])
	source := aiSource(1, doc, doc.Lines[0].Location)
	source.Prompt.Text = doc.Lines[0].Text
	cite := aiCitation{SourceID: source.Prompt.ID, Quote: source.Prompt.Text}
	got := verifiedAIItem(aiItem{RuleID: "object_number", Status: "fail", Message: text,
		Evidence: []aiCitation{cite}}, map[string]preparedSource{source.Prompt.ID: source})
	if got.Status == "fail" {
		t.Fatalf("模型不能用节选确认少整表，实际 %+v", got)
	}
	results := []Result{got}
	ApplyProvenFieldSubchecks(results, PlanAuditSubchecks([]Document{doc}, Unit{}))
	if results[0].Status != "fail" || !slices.ContainsFunc(results[0].findings, func(finding reviewFinding) bool {
		return finding.Field == "filing_table_5_count"
	}) {
		t.Fatalf("可证实的本地缺表应进入最终问题结果，实际 %+v", results[0])
	}
}

// filingCountFixtureCheck 用途 查找指定表号的独立覆盖回执。
// 参数 t、docs、number 为测试环境、合成原件和表号。
// 返回值 当前批次中该物理表类型的业务回执。
func filingCountFixtureCheck(t *testing.T, docs []Document, number int) AuditSubcheck {
	t.Helper()
	for _, check := range PlanAuditSubchecks(docs, Unit{Name: "合成备案单位"}) {
		if check.Key == fmt.Sprintf("filing_table_%d_count", number) {
			return check
		}
	}
	t.Fatalf("没有表 %d 的独立回执", number)
	return AuditSubcheck{}
}

// inventoryFixtureTables 用途 提供具有表一14、真实对象和等级的可读表组。
// 参数 grade 为同一定级对象表三明确勾选的级别。
// 返回值 按物理顺序排列的六张合成备案表。
func inventoryFixtureTables(grade string) []originalBranchTable {
	g2, g3 := "1", "0"
	if grade == "第三级" {
		g2, g3 = "0", "1"
	}
	return []originalBranchTable{
		{"表一 单位基本情况", [][]string{{"单位名称", "合成备案单位"},
			{"本次备案的定级对象数量", "1", "第二级定级对象数", g2, "第三级定级对象数", g3, "第四级定级对象数", "0", "第五级定级对象数", "0"}}},
		{"表二 定级对象情况", [][]string{{"定级对象名称", "合成甲系统"}, {"定级对象编号", "260001"}, {"是否采用云计算技术", "☑是 □否"}}},
		{"表三 定级对象定级情况", [][]string{{"定级对象名称", "合成甲系统"}, {"03定级对象安全保护等级", "☑" + grade}}},
		{"表四 新技术新应用场景信息表", [][]string{{"定级对象名称", "合成甲系统"}, {"是否采用云计算技术", "☑是 □否"}}},
		{"表五 定级对象提交材料情况", [][]string{{"定级对象名称", "合成甲系统"}, {"01网络拓扑及说明", "☑有 □无", "附件名称", "合成图"}}},
		{"表六（1/1）数据摸底调查表", [][]string{{"数据名称", "合成业务数据"}}},
	}
}

// inventoryWordFixture 用途 使用合成 Word 构造正式封面、可选范围说明及物理表。
// 参数 t、note、tables 为测试环境、原件范围说明和合成表格。
// 返回值 经正常 Word 解析的备案原件。
func inventoryWordFixture(t *testing.T, note string, tables []originalBranchTable) Document {
	t.Helper()
	var xml strings.Builder
	xml.WriteString(`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>
	<w:p><w:r><w:t>网络安全等级保护备案表</w:t></w:r></w:p>
	<w:p><w:r><w:t>备案单位：合成备案单位</w:t></w:r></w:p>`)
	if note != "" {
		xml.WriteString("<w:p><w:r><w:t>" + note + "</w:t></w:r></w:p>")
	}
	for _, table := range tables {
		xml.WriteString("<w:p><w:r><w:t>" + table.caption + "</w:t></w:r></w:p><w:tbl>")
		writeObjectFieldRows(&xml, table.rows)
		xml.WriteString("</w:tbl>")
	}
	xml.WriteString("</w:body></w:document>")
	return parseSyntheticFilingDocx(t, xml.String())
}

// TestFilingTableCoverageCountsDataCategoriesNotCaption 用途 通过同对象报告清单复算表六数量并识别重复分类。
// 参数 t 为实际 Word 表六与同对象完整数据分类清单的合成验收环境。
// 返回值 无。
func TestFilingTableCoverageCountsDataCategoriesNotCaption(t *testing.T) {
	reportDoc := filingInventoryReportFixture(t, []string{"定级对象名称：合成甲系统",
		"R04 承载数据", "本次定级范围内数据分类最小单元共2类，分别为合成业务数据、合成日志数据。"}, nil)
	tables := inventoryFixtureTables("第二级")
	tables[5].caption = "表六（2/1）数据摸底调查表"
	doc := inventoryWordFixture(t, "", tables)
	check := filingCountFixtureCheck(t, []Document{doc, reportDoc}, 6)
	if check.Status != "issue_found" || !strings.Contains(check.Message, "缺少1张") {
		t.Fatalf("一张实际表和两项数据分类才证明数量缺失，实际 %+v", check)
	}
	second := originalBranchTable{"表六（2/1）数据摸底调查表", [][]string{{"01 数据名称", "合成日志数据"}}}
	doc = inventoryWordFixture(t, "", append(tables, second))
	check = filingCountFixtureCheck(t, []Document{doc, reportDoc}, 6)
	if check.Status != "checked" || !strings.Contains(check.Message, "应有2张") {
		t.Fatalf("标题重复由编号专项校验，整表数量仍按两张实际物理表确认，实际 %+v", check)
	}
	second.rows[0][1] = "合成业务数据"
	doc = inventoryWordFixture(t, "", append(tables, second))
	check = filingCountFixtureCheck(t, []Document{doc, reportDoc}, 6)
	if check.Status != "issue_found" || !strings.Contains(check.Message, "合成日志数据") {
		t.Fatalf("重复同一分类不能补齐另一项已确认分类，实际 %+v", check)
	}
	second.rows[0][1] = "别称待关联日志"
	doc = inventoryWordFixture(t, "", append(tables, second))
	check = filingCountFixtureCheck(t, []Document{doc, reportDoc}, 6)
	if check.Status != "insufficient_evidence" {
		t.Fatalf("张数相同但名称可能是别称时应保留关联待核，实际 %+v", check)
	}
}

// TestFilingTableCoverageDoesNotCountDuplicateObjectsAsComplete 用途 验证两个同对象表二不能覆盖其他对象。
// 参数 t 为表一明示两个对象但表二重复填写同对象的合成 Word。
// 返回值 无。
func TestFilingTableCoverageDoesNotCountDuplicateObjectsAsComplete(t *testing.T) {
	tables := inventoryFixtureTables("第三级")
	tables[0].rows[1][1], tables[0].rows[1][3] = "2", "1"
	doc := inventoryWordFixture(t, "", append(tables, tables[1]))
	got := filingCountFixtureCheck(t, []Document{doc}, 2)
	if got.Status != "issue_found" || !strings.Contains(got.Message, "重复提交表二") {
		t.Fatalf("同一对象两张表二不能算作两个对象，实际 %+v", got)
	}
}

// TestFilingTableCoveragePreservesFieldDefectsFromModel 用途 确保拒绝模型臆测整表时仍保留明确栏位问题。
// 参数 t 为含整表和实际欄位结论的两种混合合成回包。
// 返回值 无。
func TestFilingTableCoveragePreservesFieldDefectsFromModel(t *testing.T) {
	const field = "表一 14 分项合计错误。"
	const whole = "未见表六。"
	const other = "请人工核实日期。"
	for _, c := range []struct{ message, status, remaining string }{
		{whole + field, "fail", "分项合计错误"},
		{"未见表六，" + field, "fail", "分项合计错误"},
		{whole + other, "manual", "人工核实日期"},
	} {
		item := releaseFilingTableCountsToLocal(aiItem{RuleID: "object_number", Status: "fail",
			Message: c.message})
		if item.Status != c.status || strings.Contains(item.Message, whole) || !strings.Contains(item.Message, c.remaining) {
			t.Fatalf("只排除整表判断，实际 %+v", item)
		}
	}
}

// TestFilingTableCoverageRequiresCompleteDataInventory 用途 区分普通分级叙述和正式最小分类清单。
// 参数 t 为已附一张表六、同对象报告提及多个数据名称的合成 Word 环境。
// 返回值 无。
func TestFilingTableCoverageRequiresCompleteDataInventory(t *testing.T) {
	formDoc := inventoryWordFixture(t, "", inventoryFixtureTables("第二级"))
	reportDoc := filingInventoryReportFixture(t, []string{"定级对象名称：合成甲系统", "R06 业务信息描述",
		"日志数据为一般数据。业务记录为一般数据。"}, nil)
	reportDoc.AttachmentID = "合成报告"
	got := filingCountFixtureCheck(t, []Document{formDoc, reportDoc}, 6)
	if got.Status != "insufficient_evidence" || !strings.Contains(got.Message, "完整清单待核") {
		t.Fatalf("报告普通分级不能当单位最小分类张数：%s %s", got.Status, got.Message)
	}
}

// TestFilingTableCoverageRejectsModelWholeTableClaims 用途 拒绝模型以封面引文证明缺整表。
// 参数 t 为包含结构化发现、补交建议和真实引文的合成回包。
// 返回值 无。
func TestFilingTableCoverageRejectsModelWholeTableClaims(t *testing.T) {
	doc := inventoryWordFixture(t, "本次仅提供部分备案表", inventoryFixtureTables("第三级")[:3])
	source := aiSource(1, doc, doc.Lines[0].Location)
	source.Prompt.Text = doc.Lines[0].Text
	cite := aiCitation{SourceID: source.Prompt.ID, Quote: source.Prompt.Text}
	for _, text := range []string{"表六缺失，需补齐数据分类调查。", "未提供表五（定级对象提交材料情况）。",
		"应提交表五，但本次材料未见。", "表五未提交，需补充。"} {
		item := aiItem{RuleID: "carried_data", Status: "fail", Message: text, Evidence: []aiCitation{cite},
			Findings: []aiFinding{{Kind: "defect", Field: "table_missing", Text: text, Evidence: []aiCitation{cite}}}}
		result := verifiedAIItem(item, map[string]preparedSource{source.Prompt.ID: source})
		if result.Status == "fail" || len(result.findings) != 0 || strings.Contains(result.Message, text) {
			t.Fatalf("模型缺整表推断必须交本地清点，实际 %+v", result)
		}
	}
}

// TestFilingTableCoverageRejectsConflictingPopulation 用途 保护对象等级和表一张数声明有疑点的批次。
// 参数 t 为明确记录等级歧义及分级统计冲突的合成 Word 环境。
// 返回值 无。
func TestFilingTableCoverageRejectsConflictingPopulation(t *testing.T) {
	tables := inventoryFixtureTables("第二级")[:5]
	tables[2].rows[1][1] = "☑第一级 ☑第二级"
	doc := inventoryWordFixture(t, "", tables)
	if got := filingCountFixtureCheck(t, []Document{doc}, 6); got.Status != "insufficient_evidence" {
		t.Fatalf("不能用表一统计覆盖同对象表三的等级歧义：%+v", got)
	}
	tables[0].rows[1][1] = "2"
	doc = inventoryWordFixture(t, "", tables)
	if got := filingCountFixtureCheck(t, []Document{doc}, 2); got.Status != "insufficient_evidence" {
		t.Fatalf("表一总数与完整分项不符时，不能按其宣布缺少另一个对象的表二：%+v", got)
	}
}
