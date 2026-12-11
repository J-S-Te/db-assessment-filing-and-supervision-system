package filingaudit

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

// TestBatchCrossRulesUseSameObjectOriginals 用途 验证批次缺报告时保留其他对象的规则核验及原件证据。
// 参数 t 为正式表一、两组选定对象、单份报告的合成原件测试环境。
// 返回值 无。
func TestBatchCrossRulesUseSameObjectOriginals(t *testing.T) {
	tables := batchCrossFixtureTables()
	docs := []Document{inventoryWordFixture(t, "", tables), batchCrossFixtureReport("report-a", "合成甲系统", "260001",
		"本系统部署在政务云平台。", "本系统与合成交换系统进行数据交换。",
		"数据类别：用户信息、操作日志。", "")}
	plan := PlanAuditSubchecks(docs, Unit{Name: "合成备案单位"})
	want := map[string]string{
		"filing_batch_object_count": "issue_found", "CROSS_NEW_TECH_CONFLICT": "insufficient_evidence",
		"CROSS_DATA_FLOW_CONFLICT": "issue_found",
	}
	for key, status := range want {
		check := batchCrossFixtureCheck(t, plan, key, "合成甲系统")
		if check.Status != status || len(check.Evidence) == 0 || check.ScopeKey == "" {
			t.Errorf("%s expected %s with independently scoped evidence, got %+v", key, status, check)
		}
		if key != "filing_batch_object_count" && slices.ContainsFunc(check.Evidence, func(ref Evidence) bool {
			return strings.Contains(ref.Quote, "合成乙系统") || strings.Contains(ref.Quote, "乙系统业务数据")
		}) {
			t.Errorf("%s used a different object's evidence: %+v", key, check.Evidence)
		}
	}
	count := batchCrossFixtureCheck(t, plan, "filing_batch_object_count", "")
	if !strings.Contains(count.Message, "定级报告1") || !strings.Contains(count.Message, "表二2") ||
		!strings.Contains(count.Message, "表三2") {
		t.Fatalf("batch count did not identify the actual missing report: %s", count.Message)
	}
	flow := batchCrossFixtureCheck(t, plan, "CROSS_DATA_FLOW_CONFLICT", "合成甲系统")
	if len(flow.Evidence) < 3 || flow.finding.Kind != "cross_defect" || flow.finding.Subject == "" {
		t.Fatalf("data-flow defect needs three anchored facts and an object: %+v", flow)
	}
	_, issues := InitialPreparedAuditReview(docs, plan)
	for _, key := range []string{"filing_batch_object_count", "CROSS_DATA_FLOW_CONFLICT"} {
		if !slices.ContainsFunc(issues, func(issue Issue) bool { return issue.Field == key && issue.Status == "confirmed" }) {
			t.Errorf("confirmed %s did not survive initial publication: %+v", key, issues)
		}
	}
}

// TestBatchCrossRulesRequireAffirmations 用途 验证否定、示例及未勾选项不会触发交叉缺陷。
// 参数 t 为没有实际采用技术或数据流转的合成报告测试环境。
// 返回值 无。
func TestBatchCrossRulesRequireAffirmations(t *testing.T) {
	tables := batchCrossFixtureTables()[:5]
	tables[0].rows[1][1], tables[0].rows[1][3] = "1", "1"
	tables[4].rows[2][1] = "□04无交互"
	docs := []Document{inventoryWordFixture(t, "", tables), batchCrossFixtureReport("report-a", "合成甲系统", "260001",
		"本系统未部署在政务云平台。示例：本系统采用物联网技术。", "本系统不与其他系统进行数据交换。",
		"数据类别：用户信息。", "")}
	plan := PlanAuditSubchecks(docs, Unit{})
	for _, key := range []string{"CROSS_NEW_TECH_CONFLICT", "CROSS_DATA_FLOW_CONFLICT"} {
		check := batchCrossFixtureCheck(t, plan, key, "合成甲系统")
		if check.Status != "not_applicable" {
			t.Errorf("%s mistook negative or illustrative text for an affirmative: %+v", key, check)
		}
	}
}

// batchCrossFixtureCheck 用途 查找合成批次中指定对象的独立检查点。
// 参数 t、plan、key、object 为测试上下文、真实计划、稳定字段和目标对象。
// 返回值 该对象的检查点，未产生时终止测试。
func batchCrossFixtureCheck(t *testing.T, plan []AuditSubcheck, key, object string) AuditSubcheck {
	t.Helper()
	for _, check := range plan {
		if check.Key == key && (object == "" || strings.Contains(check.Title, object) || key == "filing_batch_object_count") {
			return check
		}
	}
	t.Fatalf("checkpoint %s/%s was not planned", key, object)
	return AuditSubcheck{}
}

// batchCrossFixtureTables 用途 构造两套对象区域及报告数据对应的表六行。
// 参数 无。
// 返回值 按同一正式备案文档排列的真实物理表数据。
func batchCrossFixtureTables() []originalBranchTable {
	return []originalBranchTable{
		{"表一 单位基本情况", [][]string{{"单位名称", "合成备案单位"},
			{"本次备案的定级对象数量", "2", "第二级定级对象数", "2", "第三级定级对象数", "0", "第四级定级对象数", "0", "第五级定级对象数", "0"}}},
		{"表二（1/2）定级对象情况", [][]string{{"定级对象名称", "合成甲系统"}, {"定级对象编号", "260001"}}},
		{"表三（1/2）定级对象定级情况", [][]string{{"03定级对象安全保护等级", "☑第二级"}}},
		{"表四（1/2）新技术新应用场景信息表", [][]string{{"是否采用云计算技术", "□是 ☑否"}}},
		{"表六（1/1）数据摸底调查表", [][]string{{"01 数据名称", "用户信息"},
			{"10 单位间数据流转情况", "无内部流转"}, {"11 与其他数据处理者的交互情况", "☑04无交互"}}},
		{"表二（2/2）定级对象情况", [][]string{{"定级对象名称", "合成乙系统"}, {"定级对象编号", "260002"}}},
		{"表三（2/2）定级对象定级情况", [][]string{{"03定级对象安全保护等级", "☑第二级"}}},
		{"表四（2/2）新技术新应用场景信息表", [][]string{{"是否采用云计算技术", "☑是 □否"}}},
		{"表六（1/1）数据摸底调查表", [][]string{{"01 数据名称", "乙系统业务数据"},
			{"10 单位间数据流转情况", "无内部流转"}, {"11 与其他数据处理者的交互情况", "☑04无交互"}}},
	}
}

// batchCrossFixtureReport 用途 构造可定位并带同口径对象身份的报告正文。
// 参数 id、name、number 为报告与对象标识，r2 到 r5 为四个相互独立的章节正文。
// 返回值 与生产解析器输出同结构的报告。
func batchCrossFixtureReport(id, name, number, r2, r3, r4, r5 string) Document {
	paragraphs := []string{"R01 责任主体", "责任单位：合成备案单位", "R02 定级对象构成",
		"定级对象名称：" + name, "定级对象编号：" + number, r2,
		"R03 承载业务情况", r3, "R04 承载数据", r4, "R05 安全责任", r5}
	doc := Document{AttachmentID: id, FileName: id + ".docx", Kind: report}
	for i, paragraph := range paragraphs {
		doc.Lines = append(doc.Lines, Line{Location: fmt.Sprintf("第 %d 段", i+1), Text: paragraph})
	}
	return doc
}

// TestBatchCrossRulesKeepProvenRegionWhenAnotherTableIsMissing 用途 验证缺另一对象表三时保留完整首组的范围。
// 参数 t 为未填对象序号且含两张同对象表六的可读合成原件测试。
// 返回值 无。
func TestBatchCrossRulesKeepProvenRegionWhenAnotherTableIsMissing(t *testing.T) {
	tables := batchCrossFixtureTables()
	for i := range tables {
		tables[i].caption = strings.NewReplacer("（1/2）", "", "（2/2）", "").Replace(tables[i].caption)
	}
	tables = append(tables[:6], tables[7:]...)
	tables = slices.Insert(tables, 5, originalBranchTable{"表六（2/1）数据摸底调查表", [][]string{
		{"01 数据名称", "其他记录"}, {"03 数据类别", "操作日志"},
	}})
	docs := []Document{inventoryWordFixture(t, "", tables), batchCrossFixtureReport("report-a", "合成甲系统", "260001",
		"【填写说明：请描述新技术。】\n本系统采用云计算技术。", "", "数据类别：用户信息、操作日志。", "")}
	// Word 中说明和实际填写是相互独立的物理段落。
	doc := &docs[1]
	doc.Lines[5].Text = "【填写说明：请描述新技术。】"
	actual := Line{Location: "第 21 段", Text: "本系统采用云计算技术。"}
	doc.Lines = slices.Insert(doc.Lines, 6, actual)
	plan := PlanAuditSubchecks(docs, Unit{})
	if count := batchCrossFixtureCheck(t, plan, "filing_batch_object_count", ""); count.Status != "issue_found" || !strings.Contains(count.Message, "表三1") {
		t.Fatalf("missing Table III was not explicitly counted: %+v", count)
	}
	if tech := batchCrossFixtureCheck(t, plan, "CROSS_NEW_TECH_CONFLICT", "合成甲系统"); tech.Status != "insufficient_evidence" || len(tech.Evidence) < 2 {
		t.Fatalf("first complete object should retain its anonymous Table IV: %+v", tech)
	}
}

// TestBatchCrossHiddenTechnologyMention 用途 验证报告出现 AI 关键词而表四全部填否时只形成待核冲突。
// 参数 t 为合成表四和报告正文测试环境。
// 返回值 无。
func TestBatchCrossHiddenTechnologyMention(t *testing.T) {
	tables := batchCrossFixtureTables()[:5]
	docs := []Document{inventoryWordFixture(t, "", tables), batchCrossFixtureReport("report-a", "合成甲系统", "260001",
		"本系统部署人工智能智能助手。", "", "数据类别：用户信息。", "")}
	plan := PlanAuditSubchecks(docs, Unit{})
	check := batchCrossFixtureCheck(t, plan, "CROSS_NEW_TECH_CONFLICT", "合成甲系统")
	if check.Status != "insufficient_evidence" || !strings.Contains(check.Message, "人工智能") || len(check.Evidence) < 2 {
		t.Fatalf("AI 关键词与表四填否应形成带两侧证据的待核：%+v", check)
	}
}

// TestBatchCrossNamedDataFlowConflict 用途 验证具名系统数据交互与表六 10/11 均填无时直接形成缺陷。
// 参数 t 为合成报告和表六测试环境。
// 返回值 无。
func TestBatchCrossNamedDataFlowConflict(t *testing.T) {
	tables := batchCrossFixtureTables()[:5]
	docs := []Document{inventoryWordFixture(t, "", tables), batchCrossFixtureReport("report-a", "合成甲系统", "260001",
		"", "本系统与融合门户存在数据交互。", "", "")}
	check := batchCrossFixtureCheck(t, PlanAuditSubchecks(docs, Unit{}), "CROSS_DATA_FLOW_CONFLICT", "合成甲系统")
	if check.Status != "issue_found" || !strings.Contains(check.Message, "数据交换") || len(check.Evidence) < 3 {
		t.Fatalf("具名系统数据交互应形成三处原文缺陷：%+v", check)
	}
}
