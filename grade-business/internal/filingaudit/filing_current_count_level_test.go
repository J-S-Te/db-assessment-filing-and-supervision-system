package filingaudit

import (
	"slices"
	"strings"
	"testing"
)

// TestFilingCurrentCountComparesOnlySameObjectFinalLevel 用途 验证表一 14 与 R14 的实填等级分别取证。
// 参数 t 为同对象、缺项及歧义对照的测试上下文。
// 返回值 无。
func TestFilingCurrentCountComparesOnlySameObjectFinalLevel(t *testing.T) {
	for _, tc := range []struct {
		name, object, final, second, fourth, status string
	}{
		{"同对象发生冲突", "测试业务系统", "第三级", "1个", "0个", "issue_found"},
		{"累计级别不干扰", "测试业务系统", "第二级", "1个", "0个", "checked"},
		{"另一对象", "另一业务系统", "第三级", "1个", "0个", ""},
		{"仅有分项等级", "测试业务系统", "", "1个", "0个", ""},
		{"当前分项未填全", "测试业务系统", "第三级", "1个", "", ""},
		{"存在两格实填一", "测试业务系统", "第三级", "1个", "1个", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			formDoc, reportDoc := filingCurrentCountLevelFixtures(tc.object, tc.final, tc.second, tc.fourth)
			var checks []AuditSubcheck
			for _, check := range PlanAuditSubchecks([]Document{formDoc, reportDoc}, Unit{}) {
				if check.Key == filingCurrentReportLevelField {
					checks = append(checks, check)
				}
			}
			if tc.status == "" {
				if len(checks) != 0 {
					t.Fatalf("无明确表一 14 和同对象 R14 实填证据时不得下结论：%+v", checks)
				}
				return
			}
			if len(checks) != 1 || checks[0].Status != tc.status || checks[0].ScopeKey == "" {
				t.Fatalf("应核对表一 14 与同对象报告 R14 的实际等级，期望 %s，实际 %+v", tc.status, checks)
			}
			check := checks[0]
			if tc.status == "issue_found" {
				result := []Result{{RuleID: "object_number", Status: "pass"}}
				ApplyProvenFieldSubchecks(result, checks)
				if check.finding.Kind != "cross_defect" || result[0].Status != "fail" || !result[0].CrossMaterial {
					t.Fatalf("等级冲突应进入正式规则的问题记录，实际 %+v", result)
				}
			}
			if len(check.Evidence) != 3 || check.Evidence[1].AttachmentID != formDoc.AttachmentID ||
				check.Evidence[1].Location != formDoc.Lines[4].Location || check.Evidence[1].Quote != tc.second ||
				check.Evidence[2].AttachmentID != reportDoc.AttachmentID ||
				check.Evidence[2].Location != reportDoc.Lines[11].Location || check.Evidence[2].Quote != tc.final {
				t.Fatalf("核对应保留对应级别标签、实填 1 的格及 R14 最终等级值格，实际 %+v", check.Evidence)
			}
		})
	}
}

// filingCurrentCountLevelFixtures 用途 准备本次数量、不同累计等级和独立 R14 表格。
// 参数 object、final 为报告对象及最终等级，second、fourth 为备案表本次第二、第四级的实填数字。
// 返回值 一份物理备案表和独立定级报告，双方段落均可作为引用。
func filingCurrentCountLevelFixtures(object, final, second, fourth string) (Document, Document) {
	formDoc := Document{Kind: form, AttachmentID: "current", FileName: "备案表.docx", Lines: wordLines([]string{
		"定级对象名称：测试业务系统", "14 本次备案的定级对象数量", "1个",
		"第二级定级对象数", second, "第三级定级对象数", "0个", "第四级定级对象数", fourth, "第五级定级对象数", "0个",
		"15 定级对象总数（含本次备案）", "3个", "第一级定级对象数", "0个", "第二级定级对象数", "1个",
		"第三级定级对象数", "0个", "第四级定级对象数", "2个", "第五级定级对象数", "0个",
	})}
	formDoc.Lines[1].FormRow = fixtureFormRow(formDoc, 1, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10)
	formDoc.Lines[11].FormRow = fixtureFormRow(formDoc, 1, 11, 12, 13, 14, 15, 16, 17, 18, 19, 20, 21, 22)
	reportDoc := Document{Kind: report, AttachmentID: "final", FileName: "定级报告.docx", Lines: wordLines([]string{
		"定级对象名称：" + object,
		"（二）系统服务安全保护等级的确定", "系统服务安全保护等级：第四级",
		"（三）安全保护等级的确定", "定级对象名称", "业务信息安全保护等级", "系统服务安全保护等级", "安全保护等级",
		object, "第二级", "第四级", final,
	})}
	for index := 4; index < len(reportDoc.Lines); index++ {
		row, column := (index-4)/4+1, (index-4)%4+1
		reportDoc.Lines[index].Structure = &wordLocation{Table: 1, Row: row, Column: column}
	}
	return formDoc, reportDoc
}

// TestFilingCurrentReportGradeRequiresR14Evidence 用途 验证报告章节以实际 R14 最终等级取证。
// 参数 t 为跨报告章节和重叠结论的测试上下文。
// 返回值 无。
func TestFilingCurrentReportGradeRequiresR14Evidence(t *testing.T) {
	doc := Document{Kind: report, AttachmentID: "scope", FileName: "定级报告.docx", Lines: wordLines([]string{
		"R13 其他结论", "最终安全保护等级：第四级",
		"R14 最终安全保护等级：第三级",
		"R15 后续说明", "最终安全保护等级：第二级",
	})}
	level, ref := filingCurrentReportGrade(doc)
	if level != "3" || ref.Location != doc.Lines[2].Location || ref.Quote != "最终安全保护等级：第三级" {
		t.Fatalf("不能引用其他章节的等级，实际 %s，出处 %+v", level, ref)
	}
	doc.Lines[3].Text = "最终安全保护等级：第二级"
	if level, _ := filingCurrentReportGrade(doc); level != "" {
		t.Fatalf("R14 中多个明确最终值不一致时应交由后续核对，实际 %s", level)
	}
}

// TestCurrentCountReceiptCorrectsMissingR14Summary 用途 验证发布时只关闭同一范围内已核实的 R14 缺失提示。
// 参数 t 为正式本地回执与模型旧式和结构化结论的合成回归上下文。
// 返回值 无。
func TestCurrentCountReceiptCorrectsMissingR14Summary(t *testing.T) {
	const missing = "定级报告结论表未见最终安全保护等级实填值，无法核对R14最终等级是否同为第二级。"
	const action = "怎么处理：补充或核对定级报告R14最终安全保护等级后，与表一14第二级比对。"
	const settledCount = "【已核对】表一 14 本次备案对象数为 1，表一 15 含本次的累计总数为 1。"
	const other = "表一 15 第三级累计数量的实填值无法识别。"
	const realConflict = "备案表表一 14 的第二级与报告 R14 最终安全保护等级第三级不一致。"
	for _, test := range []struct {
		name, reportLevel, message, wantStatus string
		otherScope, typed                      bool
		removed                                bool
	}{
		{"还原终态摘要", "第二级", missing + "\n" + action + "\n" + settledCount, "pass", false, false, true},
		{"同句独立待核", "第二级", "表一 15 第三级累计数量的实填值无法识别，" + missing, "manual", false, true, true},
		{"不同附件范围", "第二级", missing, "manual", true, false, false},
		{"没有最终等级", "", missing, "manual", false, false, false},
		{"存在真正等级不一致", "第三级", missing, "fail", false, false, true},
		{"旧摘要还包含独立不一致", "第二级", missing + "\n" + action + "\n" + realConflict, "manual", false, false, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			f, r := filingCurrentCountLevelFixtures("测试业务系统", test.reportLevel, "1个", "0个")
			plan := PlanAuditSubchecks([]Document{f, r}, Unit{})
			reportRef := r.evidenceAt(r.Lines[4].Location, "定级对象名称")
			if test.otherScope {
				reportRef.ScopeID = "另一报告成员"
			}
			result := []Result{{RuleID: "object_number", Status: "manual", Message: test.message,
				Evidence: []Evidence{f.evidenceAt(f.Lines[1].Location, f.Lines[1].Text), reportRef}}}
			if test.typed {
				result[0].findings = []reviewFinding{{Field: filingCurrentReportLevelField,
					Kind: "pending", Text: missing, Evidence: []Evidence{reportRef}}}
			}
			ApplyProvenFieldSubchecks(result, plan)
			got := result[0]
			if got.Status != test.wantStatus {
				t.Errorf("状态应为 %s，实际 %+v", test.wantStatus, got)
			}
			for _, issue := range issuesForCheck(got) {
				if test.removed && strings.Contains(issue.Message, "未见最终安全保护等级") {
					t.Errorf("确证同一报告后应删除旧缺失待办：%+v", issue)
				}
			}
			if test.removed && (strings.Contains(got.Message, "未见最终安全保护等级") ||
				strings.Contains(got.Message, "补充或核对定级报告")) {
				t.Errorf("应把旧说明替换为本地已核回执：%+v", got)
			}
			if test.removed && strings.Contains(test.message, "累计数量的实填值无法识别") &&
				!strings.Contains(got.Message, strings.TrimSuffix(other, "。")) {
				t.Errorf("同句中的其他待核不可一并删除：%+v", got)
			}
			if test.reportLevel == "第二级" && test.removed && !strings.Contains(got.Message, "两者一致") {
				t.Errorf("应发布已核回执：%+v", got)
			}
			if test.reportLevel == "第三级" && !strings.Contains(got.Message, "两者不一致") {
				t.Errorf("应发布真实的等级冲突：%+v", got)
			}
			if strings.Contains(test.message, realConflict) && !strings.Contains(got.Message, realConflict) {
				t.Errorf("独立的矛盾表述仍需保留：%+v", got)
			}
			if test.otherScope && got.Message != missing {
				t.Errorf("同附件不同范围不能用同一报告回执结清：%+v", got)
			}
			if test.reportLevel == "" && got.Message != missing {
				t.Errorf("确实缺最终等级时应保留待核：%+v", got)
			}
		})
	}
}

// TestR14MissingSummaryRewriteKeepsIndependentConclusions 用途 验证线上新回包及其他 R14 缺失表达的发布对账。
// 参数 t 为同一对象本地实填回执和若干混合摘要的测试上下文。
// 返回值 无。
func TestR14MissingSummaryRewriteKeepsIndependentConclusions(t *testing.T) {
	const actual = "表一14本次唯一对象为第二级，定级报告R14最终安全保护等级未提供，待核对二者是否一致。"
	const anotherMissing = "报告 R14 没有给出最终安全保护等级。"
	const otherPending = "表一 15 的累计数量仍待人工核实"
	const independentComparison = "待核对二者是否一致"
	const supportMissing = "定级报告R14未提供最终安全保护等级的论证依据"
	const contradiction = "表一14的分项等级与报告R14最终安全保护等级不一致"
	for _, test := range []struct {
		name, message, wantStatus, keep string
		typed, preserve                 bool
	}{
		{"线上新回包及结构化问题卡", actual, "pass", "", true, false},
		{"原件已核对且只缺本轮摘录", "1、表一14第二级定级对象数实填“1个”，本轮未定位定级报告R14最终安全保护等级实填原文，无法核对唯一对象等级是否为第二级。\n" +
			"怎么处理：补充报告R14结论表最终等级原文并与表一14第二级1核对", "pass", "", false, false},
		{"其他级别的数量列不等同于本次级别", "表一14第三级定级对象数实填“1个”，报告R14未定位最终保护等级原文。",
			"manual", "表一14第三级定级对象数", false, false},
		{"最终等级被误判未记载", "定级报告 R14 未记载最终安全保护等级。", "pass", "", false, false},
		{"最终等级被误判未写明", "报告 R14 最终安全保护等级未写明。", "pass", "", false, false},
		{"最终等级被误判未列出", "报告 R14 最终安全保护等级未列出。", "pass", "", false, false},
		{"最终等级单独待确认", "报告 R14 最终等级待确认。", "pass", "", false, false},
		{"两栏单独待比对", "表一 14 与报告 R14 最终等级待比对。", "pass", "", false, false},
		{"另一条独立比对说明保留", actual + "累计对象的数量凭证需与表一 14 比对。",
			"manual", "累计对象的数量凭证需与表一 14 比对", false, false},
		{"正向缺失改写和后续独立事项", anotherMissing + otherPending + "。", "manual", otherPending, false, false},
		{"保留同句独立待核", actual + otherPending + "。", "manual", otherPending, true, false},
		{"不移除隔开的泛称待比对", "报告R14最终安全保护等级未提供，" + otherPending + "，" +
			independentComparison + "。", "manual", independentComparison, false, false},
		{"不移除另一个句子的待比对", anotherMissing + otherPending + "，" + independentComparison + "。",
			"manual", independentComparison, false, false},
		{"等级值存在仍应保留论证缺失", supportMissing + "。", "manual", supportMissing, true, true},
		{"保留独立矛盾", actual + contradiction + "。", "manual", contradiction, false, false},
		{"本次等级自己的矛盾保留", "表一14本次唯一对象为第三级，定级报告R14最终安全保护等级未提供，待核对二者是否一致。",
			"manual", "表一14本次唯一对象为第三级", false, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			f, report := filingCurrentCountLevelFixtures("测试业务系统", "第二级", "1个", "0个")
			formRef := f.evidenceAt(f.Lines[3].Location, f.Lines[3].Text)
			checks := []Result{{RuleID: "object_number", Status: "manual", Message: test.message,
				Evidence: []Evidence{formRef}}}
			if test.typed {
				text := test.message
				if !test.preserve {
					text = actual
				}
				checks[0].findings = []reviewFinding{{Field: finalProtectionComparisonField, Kind: "pending",
					Text: text, Evidence: []Evidence{formRef}}}
			}
			ApplyProvenFieldSubchecks(checks, PlanAuditSubchecks([]Document{f, report}, Unit{}))
			got := checks[0]
			if got.Status != test.wantStatus || !strings.Contains(got.Message, test.keep) {
				t.Errorf("期望状态 %s 并保留 %q，实际 %s：%s", test.wantStatus, test.keep, got.Status, got.Message)
			}
			if test.preserve {
				if got.Message != test.message || len(got.findings) != 1 {
					t.Errorf("独立问题及其结构化记录应保留，实际 %+v", got)
				}
				return
			}
			if strings.Contains(got.Message, "最终安全保护等级未提供") ||
				strings.Contains(got.Message, "没有给出最终安全保护等级") ||
				!strings.Contains(got.Message, "两者一致") {
				t.Errorf("应以本地已核结论替换缺失说明：%+v", got)
			}
			if test.wantStatus == "pass" && (len(issuesForCheck(got)) != 0 || len(got.findings) != 0 ||
				!slices.ContainsFunc(got.Evidence, func(ref Evidence) bool {
					return ref.AttachmentID == report.AttachmentID && ref.Location == report.Lines[11].Location
				})) {
				t.Errorf("不应留下旧问题卡，且需保留实填依据：%+v", got)
			}
		})
	}
}

const unresolvedR14Excerpt = "定级报告R14结论表最终安全保护等级实填值未在摘录中定位，无法与备案表表三03“☑第二级”核对。"

// TestProvenR14ReconcilesStructuredFieldOwner 用途 验证最终等级按具体字段和双边原件对账。
// 参数 t 为含已核证据、技术缺项和独立待核的发布测试上下文。
// 返回值 无。仅结清有唯一回执的旧事项，保留正确的规则归属和证据。
func TestProvenR14ReconcilesStructuredFieldOwner(t *testing.T) {
	const differentWording = "终审摘录没有呈现双方等级的对应结论。"
	const other = "表一 15 累计数量仍要和历史台账核对。"
	for _, tc := range []struct {
		name, text, subject, sourceScope, formGrade string
		removed                                     bool
	}{
		{"线上错归编号规则", unresolvedR14Excerpt, "测试业务系统", "", "第二级", true},
		{"同字段换一种措辞", differentWording, "测试业务系统", "", "第二级", true},
		{"真实差异只在保护等级规则发布", unresolvedR14Excerpt, "测试业务系统", "", "第三级", true},
		{"另一个备案对象", unresolvedR14Excerpt, "另一个系统", "", "第二级", false},
		{"另一个备案对象沿用旧措辞", "定级报告R14最终安全保护等级未提供。", "另一个系统", "", "第二级", false},
		{"同附件另一个合订范围", unresolvedR14Excerpt, "测试业务系统", "other", "第二级", false},
		{"备案表缺少独立最终级别证据", unresolvedR14Excerpt, "测试业务系统", "", "", false},
		{"同时提到独立等级论证", "报告最终等级的实填虽在，定级论证依据仍待核实。", "测试业务系统", "", "第二级", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			formDoc, reportDoc := filingCurrentCountLevelFixtures("测试业务系统", "第二级", "1个", "0个")
			const formAt = "第 100 段"
			if tc.formGrade != "" {
				formDoc.Lines = append(formDoc.Lines, Line{Location: formAt, Text: "安全保护等级：" + tc.formGrade})
			}
			ref := formDoc.evidenceAt(formAt, "安全保护等级："+tc.formGrade)
			ref.ScopeID = tc.sourceScope
			model := reviewFinding{Field: finalProtectionComparisonField, Kind: "pending",
				Subject: tc.subject, Text: tc.text, Evidence: []Evidence{ref}}
			results := []Result{{RuleID: "object_number", Status: "manual",
				Message:  tc.text + "\n" + other + "\n" + incompleteSummaryMessage,
				Evidence: []Evidence{ref}, findings: []reviewFinding{model}},
				{RuleID: "protection_level", Status: "pass"}}
			plan := PlanAuditSubchecks([]Document{formDoc, reportDoc}, Unit{})
			ApplyProvenFieldSubchecks(results, plan)
			filing := results[0]
			if strings.Contains(filing.Message, tc.text) == tc.removed {
				t.Errorf("编号规则旧案语的保留状态错误：%s", filing.Message)
			}
			if !strings.Contains(filing.Message, other) || !strings.Contains(filing.Message, incompleteSummaryMessage) ||
				filing.Status != "manual" {
				t.Errorf("独立待核和技术占位须保留：%+v", filing)
			}
			issues := AuditIssues(results, nil)
			for _, issue := range issues {
				if issue.RuleID == "object_number" && issue.Field == finalProtectionComparisonField && tc.removed {
					t.Errorf("原件已证实的保护等级事项不能重复发布在编号规则：%+v", issue)
				}
			}
			if tc.removed && !slices.ContainsFunc(results[1].Evidence, func(e Evidence) bool {
				return e.AttachmentID == reportDoc.AttachmentID && e.Location == reportDoc.Lines[11].Location
			}) {
				t.Errorf("保护等级规则应展示正确报告原文：%+v", results[1])
			}
			if (results[1].Status == "fail") != (tc.formGrade == "第三级") {
				t.Errorf("保护等级真实不一致须保持所属规则确认：%+v", results[1])
			}
		})
	}
}
