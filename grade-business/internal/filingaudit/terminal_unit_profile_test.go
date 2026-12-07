package filingaudit

import (
	"slices"
	"strings"
	"testing"
)

// TestFilingUnitProfileUsesSamePhysicalValueCells 用途 防止从邻栏或图片误读邮编及负责人。
// 参数 t 为用物理 Word 单元格模拟已填、空白、错位及重复标题的测试上下文。
// 返回值 无。
func TestFilingUnitProfileUsesSamePhysicalValueCells(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func(Document)
		skip string
	}{
		{"全栏有效", func(Document) {}, ""},
		{"邮编缺失，不借同行区划码", func(doc Document) {
			for i := range doc.Lines {
				l := &doc.Lines[i]
				if l.Text == "318000" {
					l.Text = ""
				}
				if l.FormRow != nil {
					for i := range l.FormRow.Cells {
						if l.FormRow.Cells[i].Text == "318000" {
							l.FormRow.Cells[i].Text = ""
						}
					}
				}
			}
		}, unitPostcodeField},
		{"职务属于其他物理行", func(doc Document) {
			for _, l := range doc.Lines {
				if l.Text == "党委委员" {
					l.Structure.Row++
				}
			}
		}, unitLeadIdentityField},
		{"职务实填格包含图片", func(doc Document) {
			for i := range doc.Lines {
				if doc.Lines[i].Text == "党委委员" {
					doc.Lines[i].WordImages = []string{"unknown.png"}
				}
			}
		}, unitLeadIdentityField},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc := unitProfileFixture(t)
			tc.edit(doc)
			got := planFilingUnitProfileSubchecks(doc)
			want := 2
			if tc.skip != "" {
				want--
			}
			if len(got) != want || slices.ContainsFunc(got, func(item AuditSubcheck) bool {
				return item.Status != "checked" || item.Key == tc.skip
			}) {
				t.Fatalf("没有独立真实值格时必须继续待核: %+v", got)
			}
		})
	}
}

// TestTerminalUnitProfileKeepsOtherFieldsAndTypedLead 用途 对账终态而保留独立数字、职责和来源意见。
// 参数 t 为合成邮编和负责人填报、原件已核回执及三个相邻的业务问题。
// 返回值 无。
func TestTerminalUnitProfileKeepsOtherFieldsAndTypedLead(t *testing.T) {
	const postal = "表一 04 邮政编码在本件摘录中未见实填值，需核对是否已填写。"
	const lead = "表一 06 单位负责人合成甲（职务/职称：党委委员）是否为本单位分管网络安全工作的领导，尚缺少佐证材料。"
	const district = "行政区划代码的来源仍须核对。"
	const independent = "单位负责人签字原件未收到。"
	doc := unitProfileFixture(t)
	docs := []Document{doc}
	receipts := planIdentitySubchecks(docs, Unit{Name: "合成单位"})
	leadReceipt := identityReceipt(t, receipts, unitLeadIdentityField, "checked")
	checks := []Result{{RuleID: UnitInformationRuleID, Status: "manual",
		Message: strings.Join([]string{postal, "补填邮政编码", "提供分管文件，确认单位负责人。", district}, "\n"),
		findings: []reviewFinding{
			{Kind: "pending", Field: unitLeadResponsibilityField, Text: lead, Evidence: leadReceipt.Evidence},
			{Kind: "pending", Field: "unit_signature", Text: independent, Evidence: leadReceipt.Evidence},
		},
	}}
	coverage := &Coverage{Subchecks: receipts}
	for range 2 {
		ReconcileTerminalAuditSummary(checks, coverage, docs)
	}
	got := checks[0]
	if strings.Contains(got.Message, postal) || strings.Contains(got.Message, "补填邮政编码") ||
		strings.Contains(got.Message, "提供分管文件") || !strings.Contains(got.Message, district) ||
		strings.Count(got.Message, "已填写邮政编码") != 1 {
		t.Fatalf("只应替换当前邮编缺项及分管补正动作: %s", got.Message)
	}
	if len(got.findings) != 2 ||
		!slices.ContainsFunc(got.findings, func(f reviewFinding) bool { return f.Text == independent }) ||
		!slices.ContainsFunc(got.findings, func(f reviewFinding) bool {
			return f.Field == unitLeadResponsibilityField && f.Source == "local_rules" &&
				slices.Equal(f.Evidence, leadReceipt.Evidence)
		}) {
		t.Fatalf("分管缺证应独立保留实际姓名及职务: %+v", got.findings)
	}
}

// TestTerminalUnitProfileSettlesStandalonePostcodeAdvice 用途 验证实填回执能消除单独的补填动作。
// 参数 t 为已填写邮编和独立地址核对的测试上下文。
// 返回值 无。
func TestTerminalUnitProfileSettlesStandalonePostcodeAdvice(t *testing.T) {
	doc := unitProfileFixture(t)
	docs := []Document{doc}
	checks := []Result{{RuleID: UnitInformationRuleID, Status: "manual",
		Message: "补填邮政编码\n请核实邮编与实际地址是否对应。"}}
	coverage := &Coverage{Subchecks: planIdentitySubchecks(docs, Unit{Name: "合成单位"})}
	ReconcileTerminalAuditSummary(checks, coverage, docs)
	got := checks[0].Message
	if strings.Contains(got, "补填邮政编码") || !strings.Contains(got, "已填写邮政编码") ||
		!strings.Contains(got, "请核实邮编与实际地址是否对应") {
		t.Fatalf("只应关闭已有实填的补填动作：%s", got)
	}
}

// unitProfileFixture 用途 创建含实体行和相邻独立编号栏的备案表。
// 参数 t 为 Word 表结构测试上下文。
// 返回值 可复核邮编和负责人身份格的合成材料。
func unitProfileFixture(t *testing.T) Document {
	return identityWordFixture(t, [][]string{
		{"01", "单位名称", "合成单位"},
		{"04", "邮政编码", "318000", "行政区划代码", "330000"},
		{"06", "单位负责人", "姓名", "合成甲", "职务/职称", "党委委员"},
	}, "合成系统")
}

// TestUnitPublicationRemovesOnlyStandaloneDraftMarker 用途 验证独立模板标记不混入已发布的业务待核。
// 参数 t 为带物理依据的单位信息结果及孤立标记边界的测试上下文。
// 返回值 无。
func TestUnitPublicationRemovesOnlyStandaloneDraftMarker(t *testing.T) {
	const marker = "【填写框架，需确认后使用】。"
	const actual = "913000000000000001"
	doc := identityWordFixture(t, [][]string{
		{"01", "单位名称", "合成测试单位"},
		{"02", "统一社会信用代码", actual},
	}, "合成系统")
	docs := []Document{doc}
	plan := planIdentitySubchecks(docs, Unit{Name: "合成测试单位", Code: "913000000000000002"})
	const independent = "【填写框架，需确认后使用】法人登记资料盖章页仍待核。"
	for _, scenario := range []struct {
		name     string
		receipts []AuditSubcheck
		want     int
	}{
		{"已有同规则原文发布", plan, 1},
		{"只有模型摘要", nil, 2},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			checks := []Result{{RuleID: UnitInformationRuleID, Status: "manual", Message: marker + "\n" + independent}}
			ReconcileTerminalAuditSummary(checks, &Coverage{Subchecks: scenario.receipts}, docs)
			if got := strings.Count(checks[0].Message, "填写框架"); got != scenario.want ||
				!strings.Contains(checks[0].Message, independent) {
				t.Fatalf("只有无独立内容的模板标记可收掉，实际 %q", checks[0].Message)
			}
		})
	}
}
