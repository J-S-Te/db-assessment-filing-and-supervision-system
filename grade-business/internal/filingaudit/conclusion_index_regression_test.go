package filingaudit

import (
	"slices"
	"strings"
	"testing"
)

// TestConclusionIndexKeepsIndependentTableRows 用途 验证同文案的两张物理分表各有独立复核入口。
// 参数 t 为测试上下文。
// 返回值 无。
func TestConclusionIndexKeepsIndependentTableRows(t *testing.T) {
	subchecks := []AuditSubcheck{
		{RuleID: "carried_data", Key: "filing_internal_data_flow", ScopeKey: "table-six-1",
			Status: "insufficient_evidence", Title: "表六 1/2 内部流转", Message: "请核对内部归属",
			Evidence: []Evidence{{AttachmentID: "form", FileName: "表.docx", Location: "第 40 段", Quote: "数据来源单位 财务部"}}},
		{RuleID: "carried_data", Key: "filing_internal_data_flow", ScopeKey: "table-six-2",
			Status: "insufficient_evidence", Title: "表六 2/2 内部流转", Message: "请核对内部归属",
			Evidence: []Evidence{{AttachmentID: "form", FileName: "表.docx", Location: "第 60 段", Quote: "数据来源单位 财务部"}}},
	}
	got := BuildAuditConclusions(&Coverage{Subchecks: subchecks}, nil)
	if len(got) != 2 || len(got[0].Evidence) != 1 || len(got[1].Evidence) != 1 {
		t.Fatalf("应保留两张物理表的各自行：%+v", got)
	}
}

// TestConclusionGapKeepsImagePositionWithoutInventingQuote 用途 验证视觉缺口仍可导航，说明不冒充引文。
// 参数 t 为测试上下文。
// 返回值 无。
func TestConclusionGapKeepsImagePositionWithoutInventingQuote(t *testing.T) {
	got := BuildAuditConclusions(&Coverage{Gaps: []CoverageGap{
		{AttachmentID: "report", FileName: "报告.docx", Location: "第 10 段 · 内嵌图像 image1.png",
			Kind: GapKindVisualUnverified, Reason: "请查看拓扑图", SubcheckRuleID: "assets", SubcheckKey: "report_topology_scope"},
	}}, nil)
	if len(got) != 1 || len(got[0].Evidence) != 1 ||
		got[0].Evidence[0].Kind != "image_location" || got[0].Evidence[0].Quote != "" {
		t.Fatalf("应仅发布可导航的图片证据：%+v", got)
	}
}

// TestConclusionIndexedReceiptAbsorbsEmptyDuplicate 用途 验证可定位回执覆盖同检查点无坐标缺口。
// 参数 t 为测试上下文。
// 返回值 无。
func TestConclusionIndexedReceiptAbsorbsEmptyDuplicate(t *testing.T) {
	evidence := []Evidence{
		{AttachmentID: "form", FileName: "表.docx", Location: "第 20 段", Quote: "甲系统"},
		{AttachmentID: "report", FileName: "报告.docx", Location: "第 24 段", Quote: "乙系统"},
	}
	state := Coverage{Subchecks: []AuditSubcheck{
		{RuleID: SystemInformationRuleID, Key: "report_conclusion_object_name", ScopeKey: "one",
			Title: "对象归属", Status: "insufficient_evidence", Message: "对象归属待核", Evidence: evidence},
		{RuleID: SystemInformationRuleID, Key: "core_object_name", ScopeKey: "one",
			Title: "定级对象名称", Status: "issue_found", Message: "两个名称不同", Evidence: evidence},
	}, Gaps: []CoverageGap{
		{AttachmentID: "form", FileName: "表.docx", Location: "对象名称栏", SubcheckRuleID: SystemInformationRuleID,
			SubcheckKey: "report_conclusion_object_name", SubcheckScopeKey: "one", Reason: "对象归属待核"},
	}}
	issues := []Issue{{ID: "placeholder", RuleID: SystemInformationRuleID, CheckKey: "core_object_name",
		Kind: "pending", Status: "pending", Source: "summary",
		Message: "待人工复核跨文件事实，缺少双方可定位的原件锚点"}}
	got := BuildAuditConclusions(&state, issues)
	if len(got) != 2 || slices.ContainsFunc(got, func(item AuditConclusion) bool { return len(item.Evidence) != 2 }) {
		t.Fatalf("规范化后应仅保留带双边出处的两个独立判断：%+v", got)
	}
}

// TestReportFallbackNeverBorrowsFormLabels 用途 验证报告字段优先读本报告实填，不借题签或落款。
// 参数 t 为测试上下文。
// 返回值 无。
func TestReportFallbackNeverBorrowsFormLabels(t *testing.T) {
	filing := Document{Kind: form, AttachmentID: "form", FileName: "表.docx", Lines: []Line{
		{Location: "第 1 段", Text: "上级系统名称"},
		{Location: "第 2 段", Text: "何时投入运行使用"},
	}}
	reportDoc := Document{Kind: report, AttachmentID: "report", FileName: "报告.docx", Lines: []Line{
		{Location: "第 3 段", Text: "定级对象名称：合成系统"},
		{Location: "第 4 段", Text: "2026年10月13日"},
	}}
	docs := []Document{filing, reportDoc}
	if got := fallbackFieldEvidence("report_system_name", docs); got.AttachmentID != "report" || got.Location != "第 3 段" {
		t.Fatalf("应定位报告中的系统名称：%+v", got)
	}
	if got := fallbackFieldEvidence("report_commission_date", docs); got.AttachmentID != "" {
		t.Fatalf("缺少投运日期不应借用备案表题签或报告落款：%+v", got)
	}
}

// TestReportDataResponsibilityRequiresQuotedRole 用途 验证同段另一个单位的责任不能证明被引部门的职责。
// 参数 t 为测试上下文。
// 返回值 无。
func TestReportDataResponsibilityRequiresQuotedRole(t *testing.T) {
	doc := Document{Kind: report}
	src := preparedSource{proof: &proofSections{doc: doc}}
	ref := Evidence{Quote: "档案中心是该系统的安全主管部门"}
	if semanticFactRole("report_data_responsibility", "档案中心", ref, src, true) {
		t.Fatal("不能将安全主管部门直接当作数据安全责任部门")
	}
	ref.Quote = "档案中心负责本系统的数据安全管理"
	if !semanticFactRole("report_data_responsibility", "档案中心", ref, src, true) {
		t.Fatal("应接受引文中明确的数据安全职责")
	}
}

// TestCloudNameDifferenceUsesNameParagraph 用途 验证近似转录待核对准名称实填而非同格服务商。
// 参数 t 为合成备案表和图像回包测试上下文。
// 返回值 无。
func TestCloudNameDifferenceUsesNameParagraph(t *testing.T) {
	const number = "33260019801-23456"
	doc := targetCloudNumberFixture(t, "padded", number)
	job, ok := prepareTargetVisionJob(doc, doc.TargetImages[0], nil)
	if !ok {
		t.Fatal("不能准备合成证明图")
	}
	got := verifyCertificateVision(job, []byte(
		`{"name":"合成政务平合","level":"第三级","number":"`+number+`"}`))
	if got.Status != "insufficient_evidence" || len(got.Evidence) < 2 {
		t.Fatalf("疑似转录误差应附图和实填名称待核：%+v", got)
	}
	if !strings.Contains(got.Evidence[1].Quote, "合成政务平台") ||
		slices.ContainsFunc(got.Evidence[1:], func(ref Evidence) bool {
			return strings.Contains(ref.Quote, "合成服务商")
		}) {
		t.Fatalf("应使用实际名称段，而不是同一格的服务商段：%+v", got.Evidence)
	}
}

// TestCarriedMatrixClaimChecksBothTables 用途 验证撤除与现行矩阵矛盾的历史建议并保留实际差异。
// 参数 t 为同一报告中两个等级矩阵的测试上下文。
// 返回值 无。
func TestCarriedMatrixClaimChecksBothTables(t *testing.T) {
	const label = "国家安全"
	for _, second := range []string{"第五级", "第四级"} {
		t.Run(second, func(t *testing.T) {
			doc := Document{AttachmentID: "report", FileName: "报告.docx", Kind: report, Lines: []Line{
				{Location: "第 61 段", Text: label, Matrix: &matrixCell{Table: 1, Y: 3, physicalTable: 1}},
				{Location: "第 62 段", Text: "第五级",
					Matrix: &matrixCell{Table: 1, X: 2, Y: 3, ActualText: "第五级", physicalTable: 1}},
				{Location: "第 91 段", Text: label, Matrix: &matrixCell{Table: 2, Y: 3, physicalTable: 2}},
				{Location: "第 92 段", Text: second,
					Matrix: &matrixCell{Table: 2, X: 2, Y: 3, ActualText: second, physicalTable: 2}},
			}}
			coverage := &Coverage{Quality: &QualityReview{Findings: []QualityFinding{{
				Category: "classification", Severity: "review", CarriedOver: true,
				Message:  "历史审核发现本次未复现，待复查：表一、表二国家安全行“严重损害”列应为第四级不符",
				Evidence: []Evidence{doc.evidenceAt("第 61 段", label)},
			}}}}
			got := BuildAuditConclusions(coverage, nil, doc)
			if (len(got) == 0) != (second == "第五级") {
				t.Fatalf("应查验两张表再撤回旧意见：%+v", got)
			}
		})
	}
}
