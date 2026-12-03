package filingaudit

import (
	"slices"
	"strings"
	"testing"
	"time"
)

// TestFilingCoverDatesMayBeBlank 用途 验证封面两栏可留空且不遮盖表三的实际日期冲突。
// 参数 t 为同一合成备案表及模型输出的测试上下文。
// 返回值 无。
func TestFilingCoverDatesMayBeBlank(t *testing.T) {
	doc := Document{Kind: form, AttachmentID: "cover-fixture", FileName: "合成备案表.docx",
		Lines: wordLines([]string{"备 案 日 期：____", "受 理 日 期：____", "表三 定级对象定级情况",
			"定级时间：2026年10月22日", "填表日期：2026年10月21日"})}
	index := make(map[string]preparedSource)
	citations := make(map[string]aiCitation)
	sources, _ := prepareAISources(doc)
	for _, source := range sources {
		index[source.Prompt.ID] = source
		citations[source.Prompt.Text] = aiCitation{SourceID: source.Prompt.ID, Quote: source.Prompt.Text}
	}
	coverRef := citations["备 案 日 期：____"]
	const filing = "备案表封面备 案 日 期留空，需要补填。"
	const acceptance = "待核实：受 理 日 期后未见日期，需确认是否漏填。"
	const mismatch = "表三定级时间与填表日期不一致。"
	for _, conflict := range []bool{false, true} {
		item := aiItem{RuleID: "classification_date", Status: "fail", Message: filing + "\n" + acceptance,
			Evidence: []aiCitation{coverRef}, Findings: []aiFinding{{Kind: "defect", Field: "filing_form_dates",
				Text: filing, Evidence: []aiCitation{coverRef}}}}
		if conflict {
			item.Message += "\n" + mismatch
			dateRefs := []aiCitation{citations["定级时间：2026年10月22日"], citations["填表日期：2026年10月21日"]}
			item.Evidence = append(item.Evidence, dateRefs...)
			item.Findings = append(item.Findings, aiFinding{Kind: "defect", Field: "filing_form_dates",
				Text: mismatch, Evidence: dateRefs})
		}
		got := verifiedAIItem(item, index)
		if (got.Status == "fail") != conflict || strings.Contains(got.Message, filing) ||
			strings.Contains(got.Message, acceptance) || !strings.Contains(got.Message, "可以留空") {
			t.Errorf("封面日期留空不产生问题，表三冲突=%t：%+v", conflict, got)
		}
	}
}

// TestFilingFormUnitFields 用途 核对表一代码格式及实际勾选数，保留相应原件依据。
// 参数 t 为合成备案表和独立名录的测试上下文。
// 返回值 无。
func TestFilingFormUnitFields(t *testing.T) {
	const firstOptions = "□1中央 □2省（自治区、直辖市） □3地（区、市、州、盟）"
	const checkedOptions = "☑4县（区、市、旗） □9其他"
	for _, test := range []struct {
		name, code, first, last, status, problem string
	}{
		{"实际勾选单项", "0576", firstOptions, checkedOptions, "pass", ""},
		{"其他选项", "0000", firstOptions, "□4县 ☑9其他", "pass", ""},
		{"未选其他的预留文字", "0576", firstOptions, "☑4县 □9其他 XXX", "pass", ""},
		{"全角数字", "０５７６", firstOptions, checkedOptions, "pass", ""},
		{"六位编码", "330802", firstOptions, checkedOptions, "pass", ""},
		{"字母", "0A76", firstOptions, checkedOptions, "fail", "四位"},
		{"分隔符", "05-76", firstOptions, checkedOptions, "fail", "四位"},
		{"少一位", "576", firstOptions, checkedOptions, "fail", "四位"},
		{"全为空框", "0576", firstOptions, "□4县 □9其他", "fail", "未勾选"},
		{"有多个勾选", "0576", firstOptions, "☑4县 ☑9其他", "fail", "勾选多项"},
		{"旧版丢失符号", "0576", "(1中央 (2省 (3地", "(4县 (9其他", "manual", "勾选状态"},
		{"下一栏勾选不计入", "0576", firstOptions, "", "manual", "勾选状态"},
	} {
		t.Run(test.name, func(t *testing.T) {
			formDoc := auditFixture(form, "备案表.doc", "单位名称：合成单位", "系统名称：合成系统",
				"统一社会信用代码：TEST-CREDIT", "05 行政区划代码", test.code,
				"11 隶属关系", test.first, test.last, "12 单位类型", "☑4企业")
			docs := []Document{formDoc,
				auditFixture(report, "定级报告.docx", "单位名称：合成单位", "系统名称：合成系统"),
				auditFixture(ExpertOpinion, "专家意见.docx", "单位名称：合成单位", "系统名称：合成系统"),
			}
			unit := Unit{Name: "合成单位", Code: "TEST-CREDIT", District: "柯城区"}
			result := filingRuleResult(t, Evaluate(docs, unit, time.Now()), UnitInformationRuleID)
			if result.Status != test.status || !strings.Contains(result.Message, test.problem) {
				t.Fatalf("预期 %s %s，实际 %+v", test.status, test.problem, result)
			}
			if !slices.ContainsFunc(result.Evidence, func(ref Evidence) bool {
				return ref.AttachmentID == formDoc.AttachmentID && strings.Contains(ref.Quote, test.code)
			}) {
				t.Fatalf("缺少保留前导零的代码原文：%+v", result.Evidence)
			}
		})
	}
}

// TestFilingFormDates 用途 确认同一备案表内两个日期独立比对并引用各自实填值。
// 参数 t 为合成原件和不同日期写法的测试上下文。
// 返回值 无。
func TestFilingFormDates(t *testing.T) {
	for _, test := range []struct {
		name, filledDate, status string
	}{
		{"不同写法同一天", "2026 年 10 月 13日", "pass"},
		{"差一天且定级报告缺少", "2026 年 10 月 14日", "fail"},
		{"只填写年月", "2026 年 10 月", "manual"},
	} {
		t.Run(test.name, func(t *testing.T) {
			docs := []Document{auditFixture(form, "备案表.doc", "04 定级时间", "2026年 10月 13 日",
				"填表日期："+test.filledDate, "投入运行日期：2018-05-20", "审核日期：2026-10-15")}
			result := filingRuleResult(t, Evaluate(docs, Unit{}, time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)), "classification_date")
			if result.Status != test.status || (test.status == "fail" &&
				!strings.Contains(result.Message, "定级时间与填表日期")) {
				t.Fatalf("预期 %s，实际 %+v", test.status, result)
			}
			if !slices.ContainsFunc(result.Evidence, func(ref Evidence) bool {
				return strings.Contains(ref.Quote, "填表日期：") &&
					strings.Contains(ref.Quote, test.filledDate)
			}) {
				t.Fatalf("缺少填表日期的原件引文：%+v", result.Evidence)
			}
		})
	}
}

// TestFilingFormDatesAcrossObjects 用途 防止不同表三的缺失日期跨对象错配。
// 参数 t 为包含两个表三的合成备案表。
// 返回值 无。
func TestFilingFormDatesAcrossObjects(t *testing.T) {
	doc := auditFixture(form, "备案表.doc", "表三（1/2）定级对象定级情况",
		"04 定级时间", "2026年10月13日", "填表日期：", "",
		"表三（2/2）定级对象定级情况", "04 定级时间", "", "填表日期：2026年10月14日")
	result := filingRuleResult(t, Evaluate([]Document{doc}, Unit{}, time.Now()), "classification_date")
	if result.Status != "manual" || strings.Contains(result.Message, "日期不一致") {
		t.Fatalf("两张表缺少的日期应分别核实，实际 %+v", result)
	}
	doc = auditFixture(form, "备案表.doc", "表三（1/2）定级对象定级情况",
		"定级时间：2026-10-13", "填表日期：2026-10-13",
		"表三（2/2）定级对象定级情况", "定级时间：2026-10-14", "填表日期：2026-10-14")
	result = filingRuleResult(t, Evaluate([]Document{doc}, Unit{}, time.Now()), "classification_date")
	if result.Status != "manual" || strings.Contains(result.Message, "存在明确差异") {
		t.Fatalf("不同对象分别填报一致时，缺投入运行日期须待核实，实际 %+v", result)
	}
}

// TestFilingFormFieldsNeverUseNextColumn 用途 防止 PDF 相邻栏的文字冒充本栏填报值。
// 参数 t 为合成的跨栏 PDF 抽取结果。
// 返回值 无。
func TestFilingFormFieldsNeverUseNextColumn(t *testing.T) {
	doc := auditFixture(form, "备案表.pdf", "行政区划代码", "06 单位负责人",
		"隶属关系 □1中央 □2省 □3地 ☑4县 单位类型 □1党政机关 ☑9其他")
	result := filingRuleResult(t, Evaluate([]Document{doc}, Unit{}, time.Now()), UnitInformationRuleID)
	if result.Status != "manual" || !strings.Contains(result.Message, "未提取到表一 05 行政区划代码") ||
		!strings.Contains(result.Message, "无法确认备案表隶属关系的勾选状态") {
		t.Fatalf("相邻栏的文字及方框不得用于本栏的判断，实际 %+v", result)
	}
}
