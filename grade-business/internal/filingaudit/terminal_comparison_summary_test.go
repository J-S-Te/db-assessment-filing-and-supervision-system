package filingaudit

import (
	"slices"
	"strings"
	"testing"
)

const terminalDateRecapFixture = "报告仅见落款 2026年10月22日，未载同口径定级日期或投入运行日期，跨材料日期关系待核报告是否另有明确记载"
const terminalDatesWithoutContext = "报告未载同口径定级日期或实际投运日期，跨材料日期关系待核报告是否另有明确记载"
const terminalPeerRecapFixture = "备案表表二07与定级报告第14段互联对象待确认：表二07为医院信息管理系统V4.0，报告为基层智慧医疗系统数据库。"
const terminalPeerChecklistFixture = "核对表二07与报告互联对象清单"

// TestDateTerminalSummaryUsesExistingReceipts 用途 用当前原件两项日期回执替代同范围重复案语。
// 参数 t 为同对象、独立差异和歧义原件的测试上下文。
// 返回值 无。
func TestDateTerminalSummaryUsesExistingReceipts(t *testing.T) {
	const independent = "备案表表三另一填报日期与定级日期不同。"
	for _, scenario := range []struct {
		name   string
		want   int
		remove bool
	}{
		{"收回同范围重复摘要", 2, true},
		{"收回不带落款的双字段复述", 2, true},
		{"缺一条字段回执", 0, false},
		{"存在不同材料范围", 0, false},
		{"同句另有独立差异", 2, false},
		{"落款在不同报告", 2, false},
		{"仅有原子回执", 2, false},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			formDoc := auditFixture(form, "当前备案表.docx", "定级对象名称：合成场馆系统",
				"定级时间：2026年10月22日", "填表日期：2026年10月22日", "投入运行日期：2025年1月2日")
			reportDoc := auditFixture(report, "当前定级报告.docx", "定级对象名称：合成场馆系统", "报告落款：2026年10月22日")
			docs := []Document{formDoc, reportDoc}
			receipts := crossDateSubchecks(formDoc, reportDoc, false)
			reportRef := reportDoc.evidenceAt(reportDoc.Lines[1].Location, reportDoc.Lines[1].Text)
			recap := terminalDateRecapFixture
			switch scenario.name {
			case "缺一条字段回执":
				receipts = receipts[:1]
			case "存在不同材料范围":
				other := reportDoc
				other.ScopeID = "报告乙"
				docs = append(docs, other)
			case "同句另有独立差异":
				recap += "，另有同口径定级日期与备案表不同"
			case "落款在不同报告":
				reportRef.ScopeID = "报告乙"
			case "收回不带落款的双字段复述":
				recap = terminalDatesWithoutContext
			case "仅有原子回执":
				recap = ""
			}
			check := Result{RuleID: "classification_date", Status: "manual",
				Message: recap + "\n" + independent, Evidence: []Evidence{reportRef},
				findings: []reviewFinding{{Kind: "cross_defect", Field: "independent_example", Text: independent}}}
			published := reconcileDateTerminalSummary(&check, receipts, docs)
			if len(published) != scenario.want || recap != "" && strings.Contains(check.Message, recap) == scenario.remove {
				t.Fatalf("重复提示和独立日期证据未正确处理，得到 %d 条投影与 %q", len(published), check.Message)
			}
			if !strings.Contains(check.Message, independent) || len(check.findings) != 1 {
				t.Fatal("独立日期差异与结构化回执应保持")
			}
		})
	}
}

// TestInterconnectionTerminalSummaryRequiresSameNamedPair 用途 核对业务互联摘要只投影同一表二和同一报告对端。
// 参数 t 为含其他对端、无原件及独立业务待核的测试上下文。
// 返回值 无。
func TestInterconnectionTerminalSummaryRequiresSameNamedPair(t *testing.T) {
	const independent = "定级报告正文提到子系统，实际填写情况需核对。"
	for _, scenario := range []struct {
		name   string
		want   int
		remove bool
	}{
		{"同一对象同一对端", 1, true},
		{"改成其他对端", 1, false},
		{"改成报告其他段落", 1, false},
		{"缺少权威字段回执", 0, false},
		{"多份报告不明归属", 0, false},
		{"同句有独立清单缺失", 1, false},
		{"另有不同对端待核", 1, true},
		{"仅有具名字段回执", 1, false},
		{"仅有泛称清单提醒", 1, false},
		{"报告引文没有对端", 0, false},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			formDoc := interconnectionTestForm("☑3与本单位其他系统连接（医院信息管理系统V4.0）", "表二 07 填写格", 1)
			reportDoc := interconnectionTestReport("备案业务系统", "（三）承载业务")
			reportDoc.Lines = append(reportDoc.Lines, Line{Location: "第 14 段",
				Text: "该定级为独立业务系统，通过行业云内网络与基层智慧医疗系统数据库互联，实时调取业务数据。"})
			docs := []Document{formDoc, reportDoc}
			receipts := PlanInterconnectionSubchecks(docs, nil)
			recap, generic := terminalPeerRecapFixture, terminalPeerChecklistFixture
			switch scenario.name {
			case "改成其他对端":
				recap = strings.ReplaceAll(recap, "医院信息管理系统V4.0", "医院信息管理系统V4.01")
			case "改成报告其他段落":
				recap = strings.ReplaceAll(recap, "第14段", "第15段")
			case "缺少权威字段回执":
				receipts = nil
			case "多份报告不明归属":
				other := reportDoc
				other.AttachmentID = "另一个报告"
				docs = append(docs, other)
			case "同句有独立清单缺失":
				recap = strings.TrimSuffix(recap, "。") + "，另有网络互联清单缺失。"
			case "另有不同对端待核":
				generic += "\n" + strings.ReplaceAll(recap, "基层智慧医疗系统数据库", "区域公卫系统数据库")
			case "仅有具名字段回执":
				recap, generic = "", ""
			case "仅有泛称清单提醒":
				recap = ""
			case "报告引文没有对端":
				receipts[0].Evidence[1].Quote = "通过行业云内网络"
			}
			if recap != "" {
				recap = "2、" + recap
			}
			check := Result{RuleID: "business_description", Status: "manual",
				Message: recap + "\n" + generic + "\n" + independent}
			published := reconcileInterconnectionTerminalSummary(&check, receipts, docs)
			if len(published) != scenario.want || recap != "" && strings.Contains(check.Message, recap) == scenario.remove {
				t.Fatalf("错误归并报告对端事项：%d，%q", len(published), check.Message)
			}
			if !strings.Contains(check.Message, independent) {
				t.Fatal("独立业务事项应保留")
			}
			if scenario.name == "同一对象同一对端" &&
				(strings.Contains(check.Message, terminalPeerChecklistFixture) || !slices.Equal(published[0].Evidence, receipts[0].Evidence)) {
				t.Fatal("泛称应归入带表二和报告真实原文的一个待核回执")
			}
			if scenario.name == "另有不同对端待核" && !strings.Contains(check.Message, generic) {
				t.Fatal("另有不同对端时应保留独立未核摘要与清单提醒")
			}
			if scenario.name == "仅有泛称清单提醒" && strings.Contains(check.Message, generic) {
				t.Fatal("可定位字段已发布时，精确对应的泛称提示应收回")
			}
		})
	}
}
