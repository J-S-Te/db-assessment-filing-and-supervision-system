package filingaudit

import (
	"fmt"
	"strings"
	"testing"
)

const orphanCallFlowAdvice = "补充报告后核对数据调用与流转。"
const orphanMatrixAdvice = "若以底纹为准，则需同步修正第 3、4 段及结论表等级。"
const orphanProofReview = "【待核实】备案表表四云平台备案证明已附图，图中关键信息需人工复核。"

// TestTerminalIssueActionsFollowSource 用途 核实报告中的补正子句附着在有真实原件证据的主事项下。
// 参数 t 为同附件和异范围待办的测试上下文。
// 返回值 无。
func TestTerminalIssueActionsFollowSource(t *testing.T) {
	doc := terminalOrdinalFixture(report, "定级报告.docx", "（三）承载业务", "从市级业务系统调取办理数据。",
		"（四）承载数据", "办理数据从区级受理系统流入。")
	check := Result{RuleID: carriedDataRuleID, Status: "manual", Message: orphanCallFlowAdvice,
		findings: []reviewFinding{{Kind: "pending", Field: dataCallFlowField, Text: callFlowComparisonPending,
			Evidence: []Evidence{doc.evidenceAt("第 2 段", "从市级业务系统调取办理数据。"),
				doc.evidenceAt("第 4 段", "办理数据从区级受理系统流入。")}}}}
	checks := []Result{check}
	issues := PublishTerminalAuditIssues(checks, nil, []Document{doc})
	AttachWordEvidenceAnchors([]Document{doc}, checks, nil, issues)
	if len(issues) != 1 || !strings.Contains(issues[0].Message, orphanCallFlowAdvice) || len(issues[0].Evidence) != 2 {
		t.Fatalf("补正应并回同报告的调用流转待核并保留两处引文：%+v", issues)
	}
}

// TestTerminalCertificateUsesEmbeddedLocation 用途 证明已附图时挂原图位置且内容仍待核，不生成适用性待办。
// 参数 t 为含物理证明栏位置的备案表测试上下文。
// 返回值 无。
func TestTerminalCertificateUsesEmbeddedLocation(t *testing.T) {
	doc := terminalOrdinalFixture(form, "备案表.docx", "表四 新技术新应用情况", "是否采用云计算技术：☑是 □否",
		"云平台的备案证明", "")
	doc.Lines[3].CertificateTechnology = "cloud"
	doc.Lines[3].CertificateSlot = "第 3 段"
	checks := []Result{{RuleID: "filing_certificate", Status: "manual",
		Message: "表四已勾选采用云计算技术，云平台备案证明适用。\n" + orphanProofReview}}
	issues := PublishTerminalAuditIssues(checks, nil, []Document{doc})
	AttachWordEvidenceAnchors([]Document{doc}, checks, nil, issues)
	if len(issues) != 1 || issues[0].Status != "pending" || len(issues[0].Evidence) != 1 ||
		issues[0].Evidence[0].Kind != certificateImageKind+"cloud" || issues[0].Evidence[0].WordAnchor.Paragraph != 4 {
		t.Fatalf("附件是否存在与内容是否可核应分开：%+v", issues)
	}
}

// TestTerminalFilingFlowLocatesActualValues 用途 根据当前物理字段回执定位步骤而非跳到表六标题。
// 参数 t 为备案表实际值及异来源回执的测试上下文。
// 返回值 无。
func TestTerminalFilingFlowLocatesActualValues(t *testing.T) {
	const text = "表六10数据来源单位1、数据流出单位1均填基层医疗机构，实际归属待核实。"
	doc := terminalOrdinalFixture(form, "备案表.docx", "表六 数据情况", "数据来源单位1：基层医疗机构", "数据流出单位1：基层医疗机构")
	coverage := &Coverage{Subchecks: []AuditSubcheck{{RuleID: carriedDataRuleID, Key: filingInternalFlowField,
		ScopeKey: "current-field", Status: "insufficient_evidence", Evidence: []Evidence{
			doc.evidenceAt("第 2 段", "数据来源单位1：基层医疗机构"),
			doc.evidenceAt("第 3 段", "数据流出单位1：基层医疗机构"),
		}}}}
	checks := []Result{{RuleID: carriedDataRuleID, Status: "manual", Message: text}}
	issues := PublishTerminalAuditIssues(checks, coverage, []Document{doc})
	AttachWordEvidenceAnchors([]Document{doc}, checks, coverage, issues)
	if len(issues) != 1 || len(issues[0].ReviewLocations) != 2 || issues[0].ReviewLocations[0].WordAnchor.Paragraph != 2 ||
		issues[0].ReviewLocations[1].WordAnchor.Paragraph != 3 || len(issues[0].Evidence) != 0 {
		t.Fatalf("应跳到回执对应实填而不把导航当成归属证据：%+v", issues)
	}
}

// terminalOrdinalFixture 用途 为测试原件赋予可锚定的真实段号格式。
// 参数 kind、name、lines 为材料类型、名称和原文。
// 返回值 含 Word 段落位置的合成原件。
func terminalOrdinalFixture(kind, name string, lines ...string) Document {
	doc := auditFixture(kind, name, lines...)
	for i := range doc.Lines {
		doc.Lines[i].Location = fmt.Sprintf("第 %d 段", i+1)
	}
	return doc
}

// TestTerminalMatrixAdvicePreservesDifferentReportScope 用途 验证只有同一原件的真实选格可以承接更正建议。
// 参数 t 为单件及多件报告的范围测试上下文。
// 返回值 无。
func TestTerminalMatrixAdvicePreservesDifferentReportScope(t *testing.T) {
	doc := terminalOrdinalFixture(report, "定级报告.docx", "业务信息矩阵", "第一级", "严重损害", "第二级")
	doc.Lines[1].Matrix = &matrixCell{Table: 1, X: 1, Y: 1, ActualText: "第一级", DirectFill: "A6A6A6"}
	makeCheck := func(advice string) []Result {
		return []Result{{RuleID: "protection_level", Status: "fail", Message: advice,
			findings: []reviewFinding{{Kind: "defect", Field: "report_business_matrix_selection",
				Text: "本报告选中格和正文不一致。", Evidence: []Evidence{
					doc.evidenceAt("第 2 段", "第一级"), doc.evidenceAt("第 3 段", "严重损害"),
					doc.evidenceAt("第 4 段", "第二级"),
				}}}}}
	}
	one := PublishTerminalAuditIssues(makeCheck(orphanMatrixAdvice), nil, []Document{doc})
	if len(one) != 1 || !strings.Contains(one[0].Message, "补正建议") || len(one[0].Evidence) != 3 {
		t.Fatalf("补正应并回同一报告底纹冲突：%+v", one)
	}
	other := doc
	other.AttachmentID = "other-report"
	two := PublishTerminalAuditIssues(makeCheck(orphanMatrixAdvice), nil, []Document{doc, other})
	outside := PublishTerminalAuditIssues(makeCheck("若以底纹为准，则需同步修正第 9、10 段及结论表等级。"), nil,
		[]Document{doc})
	if len(two) != 2 || len(outside) != 2 {
		t.Fatalf("相同编号的另一份报告或不相关段落不能并入：%+v %+v", two, outside)
	}
}

// TestTerminalReportSummaryUsesCorroboratedParagraphs 用途 检验无引文的摘要只链接到确有对应内容的原文。
// 参数 t 为实填描述和不同规模原文的测试上下文。
// 返回值 无。
func TestTerminalReportSummaryUsesCorroboratedParagraphs(t *testing.T) {
	doc := terminalOrdinalFixture(report, "报告.docx", "（一）责任主体",
		"网络运营中心负责运行维护。", "（四）承载数据",
		"业务记录存储量1.5GB，月增长0.02GB。", "月增长2GB。")
	const describing = "第4段仅列业务记录及1.5GB、月增长0.02GB，未说明存储位置。"
	const wrongParagraph = "第5段仅列业务记录及1.5GB、月增长0.02GB，未说明存储位置。"
	const role = "数据责任仅见第2段运维部门“网络运营中心”，未逐类写明管理责任，待核。"
	for _, scenario := range []struct {
		summary   string
		paragraph int
	}{{describing, 4}, {wrongParagraph, 0}, {role, 2}} {
		checks := []Result{{RuleID: carriedDataRuleID, Status: "manual", Message: scenario.summary}}
		issues := PublishTerminalAuditIssues(checks, nil, []Document{doc})
		AttachWordEvidenceAnchors([]Document{doc}, checks, nil, issues)
		if len(issues) != 1 || len(issues[0].Evidence) != 0 {
			t.Fatalf("待核口径和结论证据不能被导航改变：%+v", issues)
		}
		locations := issues[0].ReviewLocations
		if scenario.paragraph != 0 &&
			(len(locations) != 1 || locations[0].WordAnchor.Paragraph != scenario.paragraph) ||
			scenario.paragraph == 0 && len(locations) != 0 {
			t.Errorf("只应跳到有相同原文的段落：%s %+v", scenario.summary, locations)
		}
	}
}

// TestTerminalCertificateContentsFollowTheSameImage 用途 验证证明图核对要求跟随原件卡且与处理顺序无关。
// 参数 t 为同一平台和其他平台案语的测试上下文。
// 返回值 无。
func TestTerminalCertificateContentsFollowTheSameImage(t *testing.T) {
	doc := terminalOrdinalFixture(form, "备案表.docx", "表四 新技术新应用情况",
		"是否采用云计算技术：☑是 □否", "平台名称_测试行业云_", "云平台的备案证明", "")
	doc.Lines[4].CertificateTechnology = "cloud"
	doc.Lines[4].CertificateSlot = "第 4 段"
	for _, example := range []struct {
		platform string
		want     int
	}{{"测试行业云", 1}, {"其他平台", 2}} {
		explanation := "图中备案编号、平台名称和等级无法读取，无法核对其与" + example.platform + "是否对应。"
		checks := []Result{{RuleID: "filing_certificate", Status: "manual", Message: explanation + "\n" + orphanProofReview}}
		issues := PublishTerminalAuditIssues(checks, nil, []Document{doc})
		AttachWordEvidenceAnchors([]Document{doc}, checks, nil, issues)
		if len(issues) != example.want || example.want == 1 && (issues[0].Status != "pending" ||
			issues[0].Field != "cloud_certificate_content" || !strings.Contains(issues[0].Message, "备案编号") ||
			len(issues[0].Evidence) != 1 || issues[0].Evidence[0].WordAnchor.Paragraph != 5) {
			t.Errorf("复核案语应只归并到同平台的原图：%s %+v", example.platform, issues)
		}
	}
}

// TestTerminalFlowStorageAdviceUsesPhysicalRow 用途 确认带“第”和“项”的表号能连接同一实填格。
// 参数 t 为相关物理表格入口的测试上下文。
// 返回值 无。
func TestTerminalFlowStorageAdviceUsesPhysicalRow(t *testing.T) {
	formDoc := terminalOrdinalFixture(form, "备案表.docx", "表六 数据情况", "数据来源单位1：业务中心")
	checks := []Result{{RuleID: carriedDataRuleID, Status: "manual",
		Message: "表六第10项流转来源是否属本单位内部待核。"}}
	coverage := &Coverage{Subchecks: []AuditSubcheck{{RuleID: carriedDataRuleID, Key: filingInternalFlowField,
		ScopeKey: "current", Status: "insufficient_evidence",
		Evidence: []Evidence{formDoc.evidenceAt("第 2 段", "数据来源单位1：业务中心")}}}}
	issues := PublishTerminalAuditIssues(checks, coverage, []Document{formDoc})
	AttachWordEvidenceAnchors([]Document{formDoc}, checks, coverage, issues)
	if len(issues) != 1 || len(issues[0].ReviewLocations) != 1 || issues[0].ReviewLocations[0].WordAnchor.Paragraph != 2 {
		t.Fatalf("实填行未定位：%+v", issues)
	}
}

// TestTerminalTopologyLocationRecapRequiresSameSource 用途 归回同图同设备的位置复述，保留另一设备待核。
// 参数 t 为图文对照和不同设备边界的测试上下文。
// 返回值 无。
func TestTerminalTopologyLocationRecapRequiresSameSource(t *testing.T) {
	doc := terminalOrdinalFixture(report, "报告.docx", "（二）定级对象构成", "外部网络区访问业务数据库。")
	proof := doc.evidenceAt("第 3 段 · 内嵌图像 network.png", "内部网络区：业务数据库、日志数据库")
	proof.Kind, proof.VisualRegionID = "image", "region-1"
	for _, example := range []struct {
		name string
		want int
	}{{"业务数据库", 1}, {"日志数据库", 2}} {
		checks := []Result{{RuleID: "assets", Status: "manual",
			Message: "拓扑图将“" + example.name + "”列在内部，报告第2段记载外部访问，是否同一数据库及所在分区待确认。",
			findings: []reviewFinding{{Kind: "pending", Field: "topology_asset_location",
				Text: "业务数据库归属及部署待核。", Evidence: []Evidence{
					proof, doc.evidenceAt("第 2 段", "外部网络区访问业务数据库。"),
				}}}}}
		issues := PublishTerminalAuditIssues(checks, nil, []Document{doc})
		if len(issues) != example.want || len(issues[0].Evidence) != 2 {
			t.Errorf("只合并同设备位置复述：%s %+v", example.name, issues)
		}
	}
}

// TestTerminalReportCallIssuesReconcileSameSource 用途 保留一张同对端和调用方向的有据待核，异范围仍独立。
// 参数 t 为重复事项及独立定级范围的测试上下文。
// 返回值 无。
func TestTerminalReportCallIssuesReconcileSameSource(t *testing.T) {
	doc := terminalOrdinalFixture(report, "报告.docx",
		"（三）承载业务", "通过专线与上级受理平台互联，实时调取申请记录。",
		"（四）承载数据", "访问区管理平台实时调取业务数据。")
	refs := []Evidence{doc.evidenceAt("第 2 段", doc.Lines[1].Text), doc.evidenceAt("第 4 段", doc.Lines[3].Text)}
	message := "报告两处说明上级受理平台和区管理平台的对应关系待核。"
	checks := []Result{{RuleID: carriedDataRuleID, Status: "manual", findings: []reviewFinding{
		{Kind: "pending", Field: dataCallFlowField, Source: "deepseek", Text: message, Evidence: refs},
		{Kind: "pending", Field: dataCallFlowField, Source: "deepseek",
			Text: "上级受理平台和区管理平台是否为同一对端待确认。", Evidence: refs},
		{Kind: "pending", Field: dataCallFlowField, Source: "deepseek",
			Text: "需确认上级受理平台、区管理平台对应关系和所属定级范围。", Evidence: refs},
	}}}
	issues := PublishTerminalAuditIssues(checks, nil, []Document{doc})
	var merged, separate int
	for _, issue := range issues {
		if strings.Contains(issue.Message, "实际调取方向") {
			merged++
		}
		if strings.Contains(issue.Message, "所属定级范围") {
			separate++
		}
	}
	if len(issues) != 2 || merged != 1 || separate != 1 {
		t.Fatalf("独立范围事项和共享两侧原文的待核并存：%+v", issues)
	}
}
