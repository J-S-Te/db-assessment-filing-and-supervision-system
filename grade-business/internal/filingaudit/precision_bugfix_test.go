package filingaudit

import (
	"fmt"
	"strings"
	"testing"
)

// TestMathMatrixWithoutGrayShadingDoesNotTraverseCells 用途 验证无灰色选中格时只报一条人工待核而不再遍历全表。
func TestMathMatrixWithoutGrayShadingDoesNotTraverseCells(t *testing.T) {
	doc := Document{Kind: report, AttachmentID: "report", FileName: "报告.docx", Lines: []Line{
		{Location: "第 1 段", Text: "R14 定级结论"},
		{Location: "第 2 段", Text: "第二级", Matrix: &matrixCell{Table: 1, X: 0, Y: 0}},
		{Location: "第 3 段", Text: "第三级", Matrix: &matrixCell{Table: 1, X: 1, Y: 1}},
	}}
	issues := mathMatrixIssues([]Document{doc})
	if len(issues) != 1 || issues[0].Status != "pending" ||
		!strings.Contains(issues[0].Message, "未检测到矩阵选中底纹") {
		t.Fatalf("无底纹选中格不得遍历全表：%+v", issues)
	}
}

// TestMathTimeCommissionBeforeFilingIsValid 用途 验证投运早于填表 8 年属于合法区间，不产生时间倒挂缺陷。
func TestMathTimeCommissionBeforeFilingIsValid(t *testing.T) {
	nodes := []TimeNode{
		{Event: "投运", Days: 17671, Location: "第 23 段"},
		{Event: "填表", Days: 20728, Location: "第 22 段"},
	}
	constraints := []TimeConstraint{{FromEvent: "投运", ToEvent: "填表", MinDays: 0, MaxDays: 36500,
		RuleDesc: "投运日期不得晚于填表日期"}}
	if issues := EvaluateTimeGraph(nodes, constraints); len(issues) != 0 {
		t.Fatalf("投运早于填表不应报时间缺陷：%+v", issues)
	}
}

// TestDynamicTargetTopologySuppressesUnapprovedGap 用途 验证已提取的拓扑目标图不再报缺少静态批准区域。
func TestDynamicTargetTopologySuppressesUnapprovedGap(t *testing.T) {
	doc := Document{Kind: report, AttachmentID: "report", FileName: "报告.docx",
		TargetImages: []Image{{Topology: true, Location: "第 10 段 · 内嵌图像 image1.png"}}}
	if !hasApprovedTopologyAt(doc, "第 10 段") {
		t.Fatal("动态拓扑目标图应被视为本次已授权视觉区域")
	}
}

// TestConclusionFactDeduplicationKeepsOneFactWithMergedSources 用途 验证同一规则、位置和核心字段的重复结论只保留一条。
func TestConclusionFactDeduplicationKeepsOneFactWithMergedSources(t *testing.T) {
	items := []AuditConclusion{
		{RuleIDs: []string{"system_information"}, CheckKey: "math_entity_alignment:system_name",
			Title: "本地数学前置核查", Conclusion: "defect", Reason: "系统名称前后不一致。",
			Sources: []string{"本地数学前置核查"}, Evidence: []Evidence{{Location: "第 2 段", Quote: "衢州市馆室一体化系统"}}},
		{RuleIDs: []string{"system_information"}, CheckKey: "report_system_name_consistency",
			Title: "系统信息", Conclusion: "defect", Reason: "系统名称前后不一致。",
			Sources: []string{"子项回执"}, Evidence: []Evidence{{Location: "第 2 段", Quote: "台州市馆室一体化系统"}}},
	}
	got := deduplicateConclusionsByFact(items)
	if len(got) != 1 || !slicesContains(got[0].Sources, "本地数学前置核查") ||
		!slicesContains(got[0].Sources, "子项回执") {
		t.Fatalf("同一事实应合并来源：%+v", got)
	}
}

func slicesContains(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

// TestBuildMathPrefilterTimeDirection 用途 验证生产接线构造的投运/填表约束方向正确。
func TestBuildMathPrefilterTimeDirection(t *testing.T) {
	doc := Document{Kind: form, AttachmentID: "form", FileName: "备案表.docx", Lines: []Line{
		{Location: "第 1 段", Text: "定级日期：2020-01-01"},
		{Location: "第 2 段", Text: "填表日期：2026-10-13"},
		{Location: "第 3 段", Text: "投入运行日期：2018-05-20"},
	}}
	results := BuildMathPrefilter([]Document{doc}, nil)
	for _, issue := range results.Issues {
		if strings.Contains(issue.CheckKey, "time_violation") {
			t.Fatalf("投运早于填表被错误判为倒挂：%+v", issue)
		}
	}
}

// TestMissingFieldRelationIsManualGap 用途 验证模型未返回字段对应关系时降为 manual 并生成 field_unverified 缺口。
func TestMissingFieldRelationIsManualGap(t *testing.T) {
	checks := []Result{{RuleID: "system_information", Status: "fail", CheckKeys: []string{"core_system_information"},
		Message:  "已定位原件候选位置，但模型未返回可核验的字段对应关系，请核对：第 229 段（上级系统名称）",
		Evidence: []Evidence{{AttachmentID: "report", Location: "第 229 段", Quote: "上级系统名称"}}}}
	checks = EnforceEvidenceBoundResults(checks)
	if checks[0].Status != "manual" {
		t.Fatalf("字段对应关系缺失应为 manual：%+v", checks[0])
	}
	coverage := &Coverage{}
	AttachUnlocatedDefectGaps(checks, coverage)
	if len(coverage.Gaps) != 1 || coverage.Gaps[0].Kind != GapKindFieldUnverified {
		t.Fatalf("应生成 field_unverified 缺口：%+v", coverage.Gaps)
	}
}

// TestCrossRuleSameDataGradeMerges 用途 验证承载数据与定级准确性对同一分级事实只保留一条结论。
func TestCrossRuleSameDataGradeMerges(t *testing.T) {
	refs := []Evidence{{Location: "报告第29段", Quote: "档案数据为重要及以上数据"},
		{Location: "备案表第432段", Quote: "一般数据"}}
	items := []AuditConclusion{
		{RuleIDs: []string{"carried_data"}, CheckKey: "carried_data_grade", Title: "承载数据准确性",
			Conclusion: "defect", Reason: "定级报告将档案数据定为重要及以上数据，备案表勾选一般数据。",
			Sources: []string{"子项回执"}, Evidence: refs},
		{RuleIDs: []string{"protection_level"}, CheckKey: "protection_level_grade", Title: "定级准确性",
			Conclusion: "defect", Reason: "档案数据分级不一致：报告为重要及以上数据，备案表为一般数据。",
			Sources: []string{"语义质量"}, Evidence: refs},
	}
	got := deduplicateConclusionsByFact(items)
	if len(got) != 1 || len(got[0].RuleIDs) != 2 {
		t.Fatalf("跨规则同一分级事实应合并：%+v", got)
	}
}

// TestSingleObjectNameMismatchDoesNotCreateObjectBlocker 用途 验证地名差异只作为普通缺陷，不阻断跨材料核对。
func TestSingleObjectNameMismatchDoesNotCreateObjectBlocker(t *testing.T) {
	items := []AuditConclusion{
		{RuleIDs: []string{"system_information"}, Conclusion: "defect",
			Reason: "定级对象名称不一致：备案表为衢州市柯城区馆室一体化系统，报告为台州市柯城区馆室一体化系统。"},
		{RuleIDs: []string{"classification_date"}, CheckKey: "core_commission_date", Conclusion: "pending",
			Reason: "请核对双边投运日期。"},
	}
	got := consolidateObjectBlockers(items)
	for _, item := range got {
		if item.ID == "object-blocked:parent" {
			t.Fatalf("系统名称差异不得生成对象未确认父问题：%+v", item)
		}
	}
}

// TestDateComparisonObjectBindsCrossCitySinglePair 用途 验证单对象跨地市名称仍可计算跨材料日期对象。
func TestDateComparisonObjectBindsCrossCitySinglePair(t *testing.T) {
	tables := inventoryFixtureTables("第二级")
	tables[1].rows[0][1] = "台州市合成甲系统"
	form := inventoryWordFixture(t, "", tables)
	report := batchCrossFixtureReport("report", "（衢州市合成甲系统）", "260001",
		"", "", "", "")
	if got := dateComparisonObject(form, report); got == "" {
		t.Fatal("单对象跨地市名称应允许后续跨材料日期核对")
	}
}

// TestQualityConclusionSuppressesCoveragePending 用途 验证已有语义质量结论时收敛同源覆盖待核占位。
func TestQualityConclusionSuppressesCoveragePending(t *testing.T) {
	items := []AuditConclusion{
		{ID: "quality", Domain: "business", DomainLabel: "业务与数据", Title: "业务描述",
			Conclusion: "attention", Quality: true, Reason: "业务描述服务对象不一致。",
			Evidence: []Evidence{{AttachmentID: "report", Location: "R03", Quote: "面向企业提供服务"}},
			Sources:  []string{"语义质量"}},
		{ID: "pending", Domain: "business", DomainLabel: "业务与数据", Title: "业务描述",
			Conclusion: "pending", CheckKey: "filing_interconnection_consistency",
			Reason: "网络互联情况待核实。", Sources: []string{"覆盖缺口"}},
	}
	got := suppressQualityShadowedPending(items)
	if len(got) != 1 || got[0].ID != "quality" {
		t.Fatalf("质量结论应保留且收敛覆盖待核：%+v", got)
	}
}

// TestTargetVisionFailureReasonEntersCoverage 用途 验证视觉失败原因带模型信息进入 CoverageGap。
func TestTargetVisionFailureReasonEntersCoverage(t *testing.T) {
	coverage := &Coverage{}
	job := targetVisionJob{doc: Document{AttachmentID: "report", FileName: "报告.docx"},
		image: Image{Topology: true, RuleID: "assets", Location: "第 10 段 · 内嵌图像 image1.png"}}
	(&DeepSeek{}).recordTargetVisionGaps(coverage, []targetVisionJob{job},
		[]targetVisionOutcome{{failure: "视觉模型 deepseek-vl 调用失败：HTTP 400 model not support image"}})
	if len(coverage.Gaps) != 1 || !strings.Contains(coverage.Gaps[0].Reason, "deepseek-vl") ||
		!strings.Contains(coverage.Gaps[0].Reason, "HTTP 400") {
		t.Fatalf("视觉失败应记录模型和 HTTP 原因：%+v", coverage.Gaps)
	}
}

// TestCanonicalConclusionFingerprintMergesGlobalSources 用途 验证同对象同坐标同冲突域只输出一条并合并来源。
func TestCanonicalConclusionFingerprintMergesGlobalSources(t *testing.T) {
	refs := []Evidence{{AttachmentID: "report", FileName: "报告.docx", Location: "R03"}}
	items := []AuditConclusion{
		{ID: "local", Domain: "business", ScopeKey: "object-1", Conclusion: "pending",
			Reason: "网络互联情况待核实。", Sources: []string{"覆盖缺口"}, RuleIDs: []string{"business_description"}, Evidence: refs},
		{ID: "quality", Domain: "business", ScopeKey: "object-1", Conclusion: "attention", Quality: true,
			Reason: "网络互联情况建议补充说明。", Sources: []string{"语义质量"}, RuleIDs: []string{"business_description"}, Evidence: refs},
	}
	got := deduplicateConclusionsByCanonicalFingerprint(items)
	if len(got) != 1 || got[0].Conclusion != "attention" || len(got[0].Sources) != 2 {
		t.Fatalf("同指纹结论应合并来源并取更高级别：%+v", got)
	}
}

// TestCoverageGapLocksFailToManual 用途 验证执行缺口命中同源缺陷时强制待核。
func TestCoverageGapLocksFailToManual(t *testing.T) {
	checks := []Result{{RuleID: "assets", Status: "fail", CheckKeys: []string{"topology_asset_count"},
		Message:  "拓扑图设备数量不一致。",
		Evidence: []Evidence{{AttachmentID: "report", Location: "第 10 段", Quote: "拓扑图"}}}}
	coverage := &Coverage{Gaps: []CoverageGap{{
		Kind: GapKindVisualUnverified, SubcheckRuleID: "assets", SubcheckKey: "topology_asset_count",
		Location: "第 10 段"}}}
	got := EnforceCoverageGapState(checks, coverage)
	if got[0].Status != "manual" {
		t.Fatalf("执行缺口命中后不得保持 fail：%+v", got[0])
	}
}

// TestInferImageRoleByAdjacentHeading 用途 验证图片角色按相邻标题和表四证明栏路由，不依赖静态白名单。
func TestInferImageRoleByAdjacentHeading(t *testing.T) {
	report := Document{Kind: report, Lines: []Line{
		{Location: "第 10 段", Text: "网络拓扑图"},
		{Location: "第 11 段", Text: ""},
	}}
	if rule, _ := InferImageRole(report, report.Lines[1]); rule != "assets" {
		t.Fatalf("拓扑标题附近图片应路由为 assets：%q", rule)
	}
	form := Document{Kind: form, Lines: []Line{
		{Location: "表四 云服务客户", Text: "云平台备案证明图片"},
	}}
	if rule, technology := InferImageRole(form, form.Lines[0]); rule != "filing_certificate" || technology != "cloud" {
		t.Fatalf("表四证明图片应路由为 certificate/cloud：%q %q", rule, technology)
	}
}

// TestVisionDiagnosticNamesMissingModel 用途 验证主模型为纯文本且未配置视觉模型时返回明确原因。
func TestVisionDiagnosticNamesMissingModel(t *testing.T) {
	model := &DeepSeek{config: defaultDeepSeekConfig(), key: "fixture-key"}
	if reason := model.VisionDiagnostic(); !strings.Contains(reason, "DEEPSEEK_VISION_MODEL") {
		t.Fatalf("视觉配置缺失原因不明确：%q", reason)
	}
	model.config.VisionModel = "fixture-vision"
	if reason := model.VisionDiagnostic(); reason != "" {
		t.Fatalf("已配置视觉模型不应报缺失：%q", reason)
	}
}

// TestTemplateInstructionExcludedFromFieldFallback 用途 验证模板填写说明不会被当成实填字段依据。
func TestTemplateInstructionExcludedFromFieldFallback(t *testing.T) {
	doc := Document{Kind: report, AttachmentID: "report", FileName: "报告.docx", Lines: []Line{
		{Location: "第 70 段", Text: "填写说明：根据数据量级在适合的量级处填写。"},
		{Location: "第 71 段", Text: "定级对象名称：合成系统"},
	}}
	ref := fallbackFieldEvidence("report_system_name", []Document{doc})
	if ref.Location != "第 71 段" {
		t.Fatalf("模板说明不应作为字段候选：%+v", ref)
	}
}

// TestCoverageIssueNeverBecomesDefect 用途 验证 summary/coverage 状态即使被上游标为 confirmed 也只能发布待核。
func TestCoverageIssueNeverBecomesDefect(t *testing.T) {
	issue := Issue{ID: "coverage", RuleID: "unit_information", Kind: "coverage", Status: "confirmed",
		Source: "summary", Message: "模型未返回可核验的字段对应关系：表一 01",
		Evidence: []Evidence{{AttachmentID: "form", Location: "第 70 段", Quote: "填写说明"}}}
	got := BuildAuditConclusions(&Coverage{}, []Issue{issue})
	if len(got) != 1 || got[0].Conclusion != "pending" {
		t.Fatalf("coverage 不得继承 defect：%+v", got)
	}
}

// TestQualitySuppressesGhostUnlocatedPending 用途 验证质量意见已有完整引文时删除同域空壳引文待核。
func TestQualitySuppressesGhostUnlocatedPending(t *testing.T) {
	items := []AuditConclusion{
		{ID: "quality", Domain: "system", DomainLabel: "系统信息与定级", Title: "系统描述",
			Conclusion: "attention", Quality: true, Reason: "错别字。",
			Evidence: []Evidence{{AttachmentID: "report", Location: "第 9 段", Quote: "业务系统"}},
			Sources:  []string{"语义质量"}},
		{ID: "ghost", Domain: "system", DomainLabel: "系统信息与定级", Title: "系统信息",
			Conclusion: "pending", CheckKey: "core_system_information",
			Reason: "引文位置待人工核对。", Sources: []string{"摘要"}},
	}
	got := suppressQualityShadowedPending(items)
	if len(got) != 1 || got[0].ID != "quality" {
		t.Fatalf("质量结论应吞并空壳待核：%+v", got)
	}
}

// TestDefectSuppressesSameLocationCoveragePending 用途 验证明确缺陷优先吞并同规则同位置覆盖待核。
func TestDefectSuppressesSameLocationCoveragePending(t *testing.T) {
	ref := Evidence{AttachmentID: "form", Location: "表一 01", Quote: "91330000000000000A"}
	items := []AuditConclusion{
		{ID: "defect", Domain: "unit", RuleIDs: []string{"unit_information"}, Conclusion: "defect",
			Reason: "统一社会信用代码与单位名录不一致。", Evidence: []Evidence{ref}},
		{ID: "pending", Domain: "unit", RuleIDs: []string{"unit_information"}, Conclusion: "pending",
			Reason: "未找到与实填信用代码完全匹配的有效单位档案。", Sources: []string{"覆盖缺口"}, Evidence: []Evidence{ref}},
	}
	got := suppressDefectShadowedPending(items)
	if len(got) != 1 || got[0].ID != "defect" {
		t.Fatalf("确定缺陷应吞并同位置待核：%+v", got)
	}
}

// TestQualitySourceChunksLimitParagraphs 用途 验证质量长文按段落窗口切分。
func TestQualitySourceChunksLimitParagraphs(t *testing.T) {
	lines := make([]Line, 0, 352)
	for i := 0; i < 352; i++ {
		lines = append(lines, Line{Location: fmt.Sprintf("第 %d 段", i+1), Text: fmt.Sprintf("第%d段有效实填内容", i+1)})
	}
	chunks := qualitySourceChunks([]Document{{Kind: report, FileName: "报告.docx", Lines: lines}}, 22)
	if len(chunks) != 16 || strings.Count(chunks[0], "\n") != 21 {
		t.Fatalf("质量正文应切分为 16 个约 22 段窗口：%d", len(chunks))
	}
}

// TestSemanticPassClearsLocalPlaceholder 用途 验证语义通过回执清除同检查点的章节锚点待核。
func TestSemanticPassClearsLocalPlaceholder(t *testing.T) {
	doc := auditFixture(report, "报告.docx", "业务描述")
	ref := doc.evidenceAt("第 1 段", "业务描述")
	coverage := &Coverage{
		Gaps: []CoverageGap{{Kind: GapKindFieldUnverified, AttachmentID: doc.AttachmentID, FileName: doc.FileName,
			Location: "第 1 段", Reason: "请核对原件是否明确记载本检查项所需内容。", SubcheckRuleID: "business_description", SubcheckKey: "business_impact_reason"}},
		Subchecks: []AuditSubcheck{{RuleID: "business_description", Key: "business_impact_reason", Status: "insufficient_evidence",
			Message: "请核对原件是否明确记载本检查项所需内容。", target: ref}},
	}
	spec := checkpointRegistration{RuleID: "business_description", CheckpointID: "business_impact_reason", ReportCheck: "R07"}
	job := semanticJob{docs: []Document{doc}, compact: true}
	receipt := semanticReceipt{spec: spec, result: Result{RuleID: spec.RuleID, Status: "pass", Evidence: []Evidence{ref}}}
	recordSemanticPass(coverage, job, receipt)
	if len(coverage.Gaps) != 0 || len(coverage.Subchecks) != 1 || coverage.Subchecks[0].Status != "checked" {
		t.Fatalf("通过回执应结清本地占位：gaps=%+v subchecks=%+v", coverage.Gaps, coverage.Subchecks)
	}
}

// TestIncompleteSemanticDateExplainsMissingDay 用途 验证月精度日期明确提示缺少具体日。
func TestIncompleteSemanticDateExplainsMissingDay(t *testing.T) {
	result := compareSemanticFact(checkpointRegistration{RuleID: "classification_date", CheckpointID: "report_classification_date"},
		Result{Status: "pass"}, []value{{text: "2026年11月 日"}}, Document{}, Document{})
	if result.Status != "manual" || !strings.Contains(result.Message, "缺少具体日") {
		t.Fatalf("不完整日期应明确提示：%+v", result)
	}
}

// TestMergedInternetConditionCellSplitsByLabel 用途 验证合并单元格按标签切出互联网栏位。
func TestMergedInternetConditionCellSplitsByLabel(t *testing.T) {
	table := filingSubcheckRows{rows: []*filingFormRow{{Table: 2, Cells: []filingFormCell{{Text: "源站IP地址范围1.1.1.1域名example.gov.cn主要协议/端口TCP443", Line: 1, End: 2, Location: "第 2 段"}}}}}
	cell, ok := findFilingConditionCell(table, "域名")
	if !ok || cell.value.Text != "example.gov.cn" {
		t.Fatalf("合并格域名应独立切出：%+v ok=%v", cell, ok)
	}
}

// TestDirectoryUnboundPendingConsolidated 用途 验证未绑定名录的名称和信用代码提示合并为一条。
func TestDirectoryUnboundPendingConsolidated(t *testing.T) {
	items := []AuditConclusion{
		{ID: "name", Domain: "unit", RuleIDs: []string{UnitInformationRuleID}, Conclusion: "pending", Reason: "本备案未绑定单位名录，单位名称待核", Sources: []string{"覆盖回执"}},
		{ID: "credit", Domain: "unit", RuleIDs: []string{UnitInformationRuleID}, Conclusion: "pending", Reason: "本案件授权范围内未找到与表一 02 实填信用代码完全匹配的有效单位档案", Sources: []string{"覆盖回执"}},
	}
	got := consolidateDirectoryUnboundPending(items)
	if len(got) != 1 || !strings.Contains(got[0].Reason, "信用代码") {
		t.Fatalf("未绑定名录提示应合并：%+v", got)
	}
}

// TestSemanticPassClearsDifferentChapterScope 用途 验证通过回执按材料结清不同章节坐标的本地占位。
func TestSemanticPassClearsDifferentChapterScope(t *testing.T) {
	doc := auditFixture(report, "报告.docx", "业务描述")
	ref := doc.evidenceAt("第 1 段", "业务描述")
	coverage := &Coverage{
		Gaps: []CoverageGap{{Kind: GapKindFieldUnverified, AttachmentID: doc.AttachmentID, FileName: doc.FileName,
			Location: "第 9 段", Reason: "请核对原件是否明确记载本检查项所需内容。", SubcheckRuleID: "business_description", SubcheckKey: "business_impact_reason"}},
		Subchecks: []AuditSubcheck{{RuleID: "business_description", Key: "business_impact_reason", Status: "checked",
			Evidence: []Evidence{ref}}},
	}
	removeSemanticPassedFieldPlaceholders(coverage)
	if len(coverage.Gaps) != 0 {
		t.Fatalf("同材料语义通过应清除章节占位：%+v", coverage.Gaps)
	}
}

// TestExplicitTopologyAssetCount 用途 验证仅显式数量参与图文数量比对。
func TestExplicitTopologyAssetCount(t *testing.T) {
	refs := []Evidence{{AttachmentID: "report", Location: "第 1 段", Quote: "服务器2台"},
		{AttachmentID: "report", Location: "第 2 段", Quote: "服务器2台"}}
	asset := topologyVisionAsset{ReportName: "服务器", Count: 2, ExplicitCount: true}
	finding, ok := explicitTopologyAssetCount(asset, refs)
	if !ok || finding.Kind != "checked" {
		t.Fatalf("明确数量应一致：%+v ok=%v", finding, ok)
	}
	asset.Count = 3
	finding, ok = explicitTopologyAssetCount(asset, refs)
	if !ok || finding.Kind != "defect" {
		t.Fatalf("明确数量差异应判定缺陷：%+v ok=%v", finding, ok)
	}
	asset.ExplicitCount = false
	if _, ok := explicitTopologyAssetCount(asset, refs); ok {
		t.Fatal("未显式标注数量不应进入数量比对")
	}
}
