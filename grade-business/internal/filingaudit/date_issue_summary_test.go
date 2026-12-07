package filingaudit

import (
	"slices"
	"strings"
	"testing"
)

const dateGenericStatusLine = "原件内有独立事项需继续核实。"
const dateActualOrderLine = "投入运行日期2024年4月2日早于定级日期，时间关系合理。"
const dateNoReportComparisonLine = "报告未记载同口径定级或投入运行日期，不作差异。"

// TestDateSummaryKeepsOnlyActionableReviewItems 用途 复现真实终态把已核事实和免比说明作为待办的错误。
// 参数 t 为带同版日期证据的发布结果测试上下文。
// 返回值 无。
func TestDateSummaryKeepsOnlyActionableReviewItems(t *testing.T) {
	start := Evidence{AttachmentID: "form", Location: "第 224 段", Quote: "2024 年 4月 2日"}
	grade := Evidence{AttachmentID: "form", Location: "第 286 段", Quote: "2026年10月22日"}
	message := strings.Join([]string{dateGenericStatusLine, dateActualOrderLine, dateNoReportComparisonLine,
		"【已核对】备案表定级时间与填表日期为同一天"}, "\n")
	check := Result{RuleID: "classification_date", Status: "manual", Message: message,
		Evidence: []Evidence{start, grade}, findings: []reviewFinding{
			{Field: crossDateFieldPrefix + "classification_date", Kind: "pending",
				Text: "定级报告侧未定位到可与备案表比对的定级时间实填原文。", Evidence: []Evidence{grade}},
			{Field: crossDateFieldPrefix + "commission_date", Kind: "pending",
				Text: "定级报告侧未定位到可与备案表比对的投入运行日期实填原文。", Evidence: []Evidence{start}},
		},
	}
	issues := AuditIssues([]Result{check}, nil)
	if len(issues) != 2 || check.Message != message {
		t.Fatalf("只应产生两条有原件依据的待核，规则说明仍保留：%+v", issues)
	}
	if !slices.Equal(issues[0].Evidence, []Evidence{grade}) ||
		!slices.Equal(issues[1].Evidence, []Evidence{start}) {
		t.Fatalf("应保留两条日期的原件定位：%+v", issues)
	}
}

// TestDateSummaryPreservesIndependentIssues 用途 保留独立的日期缺项、技术失败和有证据的冲突。
// 参数 t 为多个保守边界样本的测试上下文。
// 返回值 无。
func TestDateSummaryPreservesIndependentIssues(t *testing.T) {
	formRef := Evidence{AttachmentID: "form", Location: "第 3 段", Quote: "2026年10月22日"}
	reportRef := Evidence{AttachmentID: "report", Location: "第 19 段", Quote: "定级日期：2026年10月23日"}
	const conflict = "备案表和报告的定级日期不一致。"
	const missing = "备案表表三 04 定级时间缺少实际填写。"
	for _, test := range []struct {
		name, rule, status, message, want string
		findings                          []reviewFinding
		keepCount                         int
	}{
		{"独立缺项", "classification_date", "manual",
			dateActualOrderLine + "\n" + missing, missing, nil, 1},
		{"真实矛盾", "classification_date", "fail",
			dateGenericStatusLine + "\n" + dateNoReportComparisonLine, conflict,
			[]reviewFinding{{Kind: "cross_defect", Field: crossDateFieldPrefix + "classification_date",
				Text: conflict, Evidence: []Evidence{formRef, reportRef}}}, 1},
		{"同句确有待核", "classification_date", "manual",
			"投入运行日期2024年4月2日早于定级日期，时间关系合理，但报告的另一日期栏有两处实填。", "另一日期栏", nil, 1},
		{"技术占位未被独立事项解决", "classification_date", "manual",
			incompleteReviewMessage + "\n" + dateGenericStatusLine, dateGenericStatusLine, nil, 1},
		{"只有整体待核提示", "classification_date", "manual", dateGenericStatusLine, dateGenericStatusLine, nil, 1},
		{"范围限制", "other", "manual", dateActualOrderLine, dateActualOrderLine, nil, 1},
	} {
		t.Run(test.name, func(t *testing.T) {
			got := issuesForCheck(Result{RuleID: test.rule, Status: test.status, Message: test.message,
				findings: test.findings})
			if len(got) != test.keepCount || !strings.Contains(got[0].Message, strings.TrimSuffix(test.want, "。")) {
				t.Errorf("独立事项应继续发布：%+v", got)
			}
			if test.status == "fail" && len(got) != 0 && got[0].Status != "confirmed" {
				t.Errorf("已确认的实际矛盾不能转成待核：%+v", got)
			}
		})
	}
}

const dateContextNote = "报告仅载建设时间2024年4月及落款2026年10月22日，" +
	"与表二08投入运行日期2024年4月2日不冲突，不因报告未单列定级日期判不一致"
const dateFieldsPlaceholder = "【待核实】请核对本项实际字段与原件依据。"

// TestDateSummaryOmitsContextAndRepeatedPlaceholder 用途 验证有明确子项时不重复发布日期说明。
// 参数 t 为输出待办和两侧原件引文的测试上下文。
// 返回值 无。
func TestDateSummaryOmitsContextAndRepeatedPlaceholder(t *testing.T) {
	formRef := Evidence{AttachmentID: "form", Location: "第 286 段", Quote: "2026年10月22日"}
	reportRef := Evidence{AttachmentID: "report", Location: "第 127 段", Quote: "2026年10月22日"}
	status := reviewFinding{Kind: "pending", Field: crossDateFieldPrefix + "classification_date",
		Text: "定级报告未找到可比较的定级时间。", Evidence: []Evidence{formRef}}
	for _, test := range []struct {
		name, message string
		findings      []reviewFinding
		want          int
	}{
		{"带具体日期的免比较说明", dateContextNote, []reviewFinding{status}, 1},
		{"无定位的通用待核", dateFieldsPlaceholder, []reviewFinding{status}, 1},
		{"同句另有限定冲突", dateContextNote + "，但备案表定级日期与填表日期相差一天。", nil, 1},
		{"无具体定位时保留通用待核", dateFieldsPlaceholder, nil, 1},
	} {
		t.Run(test.name, func(t *testing.T) {
			check := Result{RuleID: "classification_date", Status: "manual",
				Message: test.message + "\n【已核对】已读取备案表", Evidence: []Evidence{formRef, reportRef},
				findings: test.findings}
			issues := AuditIssues([]Result{check}, nil)
			if len(issues) != test.want {
				t.Fatalf("待核应按实际字段发布，实际 %d 项：%+v", len(issues), issues)
			}
			if len(test.findings) > 0 && !slices.Equal(issues[0].Evidence, []Evidence{formRef}) {
				t.Fatalf("日期待核应保留备案表实填位置：%+v", issues[0])
			}
		})
	}
}

const dateContextWithoutComparableConflict = "报告落款2026年10月22日、建设时间2024年4月" +
	"未明确构成定级或实际投运日期，未发现与备案表投入运行2024年4月2日的可比矛盾"

// TestDateSummaryOmitsContextWithoutComparableConflict 用途 验证落款与建设时间的说明不占人工待办。
// 参数 t 为同版原件证据和含独立日期结论的测试上下文。
// 返回值 无。
func TestDateSummaryOmitsContextWithoutComparableConflict(t *testing.T) {
	formRef := Evidence{AttachmentID: "form", Location: "第 224 段", Quote: "2024年4月2日"}
	reportRef := Evidence{AttachmentID: "report", Location: "第 127 段", Quote: "2026年10月22日"}
	const conflict = "但表三填表日期与定级日期不同"
	for _, scenario := range []struct {
		name, suffix string
		want         int
	}{
		{"只说明同口径证据不足", "", 1},
		{"同句另有真实差异", "，" + conflict, 2},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			check := Result{RuleID: "classification_date", Status: "manual",
				Message:  dateContextWithoutComparableConflict + scenario.suffix,
				Evidence: []Evidence{formRef, reportRef},
				findings: []reviewFinding{{Kind: "pending", Field: crossDateFieldPrefix + "commission_date",
					Text: "报告侧缺少可比的实际投运日期。", Evidence: []Evidence{formRef}}}}
			issues := AuditIssues([]Result{check}, nil)
			if len(issues) != scenario.want || !slices.Equal(issues[0].Evidence, []Evidence{formRef}) {
				t.Fatalf("仅保留有独立含义的日期待办及原文：%+v", issues)
			}
			if scenario.suffix != "" && !strings.Contains(issues[1].Message, conflict) {
				t.Fatal("同句另一项实填日期冲突应保留")
			}
		})
	}
}
