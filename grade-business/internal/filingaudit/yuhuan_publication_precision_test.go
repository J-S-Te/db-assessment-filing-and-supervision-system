package filingaudit

import (
	"slices"
	"strings"
	"testing"
)

// TestYuhuanVisualDifferencesPublishOneWarning 用途 验证图文差异只发一个待核而保留独立数量缺陷。
// 参数 t 为同图两种层级回执与独立数量事实的测试上下文。
// 返回值 无。
func TestYuhuanVisualDifferencesPublishOneWarning(t *testing.T) {
	doc := Document{Kind: report, FileName: "合成报告.docx", AttachmentID: "doc"}
	image := doc.evidenceAt("第 10 段 · 内嵌图像 image1.png", "安全隔离与信息交换设备")
	image.Kind, image.VisualRegionID = "image", "latest-image"
	refs := []Evidence{image, doc.evidenceAt("第 9 段", "边界防火墙")}
	links := reviewFinding{Kind: "defect", Field: "topology_visual_links", Text: "连线表述不同", Evidence: refs}
	boundary := reviewFinding{Kind: "defect", Field: "topology_visual_boundary", Text: "边界表述不同", Evidence: refs}
	count := reviewFinding{Kind: "defect", Field: topologyAssetCountField, Text: "数量不一致", Evidence: refs}
	result := Result{RuleID: "assets", Status: "fail", findings: []reviewFinding{links, boundary, count},
		Message: "【明确缺陷】连线表述不同\n【明确缺陷】边界表述不同\n【明确缺陷】数量不一致"}
	coverage := &Coverage{Subchecks: []AuditSubcheck{
		{RuleID: "assets", Key: links.Field, Status: "issue_found", finding: links},
		{RuleID: "assets", Key: boundary.Field, Status: "issue_found", finding: boundary},
	}}
	settleTopologyVisualWarnings(&result, coverage)
	if len(result.findings) != 2 || len(coverage.Subchecks) != 0 || !slices.ContainsFunc(result.findings,
		func(item reviewFinding) bool {
			return item.Kind == "pending" && item.Field == topologyVisualWordingField &&
				strings.Contains(item.Text, "连线") && strings.Contains(item.Text, "边界") && len(item.Evidence) == 2
		}) {
		t.Fatalf("图文表述必须汇为同图一条：%+v", result.findings)
	}
	if result.findings[0].Field != topologyAssetCountField || result.Status != "fail" {
		t.Fatalf("独立数量缺陷应保留：%+v", result)
	}
}

// TestIndependentSupportProofClearsReportFallback 用途 用本表适用性证据消除同职责报告标题的占位。
// 参数 t 为双边范围和另一独立报告缺口的测试上下文。
// 返回值 无。
func TestIndependentSupportProofClearsReportFallback(t *testing.T) {
	filing := Document{Kind: form, AttachmentID: "form", FileName: "合成备案表.doc"}
	design := Document{Kind: report, AttachmentID: "report", FileName: "合成报告.doc"}
	const rule, field = "business_description", "report_support_system_levels"
	check := AuditSubcheck{RuleID: rule, Key: field, Status: "not_applicable",
		Evidence: []Evidence{filing.evidenceAt("第 208 段", "☑其他独立系统")}}
	setFieldOccurrence(&check, design, "")
	makeGap := func(doc Document) CoverageGap {
		return CoverageGap{Kind: GapKindFieldUnverified, AttachmentID: doc.AttachmentID,
			FileName: doc.FileName, Location: "第 65 段", SubcheckRuleID: rule, SubcheckKey: field,
			SubcheckScopeKey: fieldSubcheckScope(doc, ""), Reason: "请核对原件中本项的实填内容；目前无法确认引用位置或字段对应关系。"}
	}
	other := Document{Kind: report, AttachmentID: "other", FileName: "另一报告.doc"}
	coverage := &Coverage{Subchecks: []AuditSubcheck{check}, Gaps: []CoverageGap{makeGap(design), makeGap(other)}}
	removeSettledFieldPlaceholders(coverage)
	if len(coverage.Gaps) != 1 || coverage.Gaps[0].AttachmentID != other.AttachmentID {
		t.Fatalf("只应保留另一报告的占位：%+v", coverage.Gaps)
	}
}

// TestYuhuanOCRFiltersShortUnconfirmedTokens 用途 区分 OCR 短噪声与真实设备型号。
// 参数 t 为经批准原图观察后的本机 OCR 测试上下文。
// 返回值 无。
func TestYuhuanOCRFiltersShortUnconfirmedTokens(t *testing.T) {
	doc, image := topologyOCRFollowupFixture()
	doc.Images = []Image{image}
	item := doc.LocalTopologyText[0]
	item.Text = "F3 Bs8/ WAF FW-01 USG-6000"
	ref := imageObservationSource(doc, image, 0, visualObservation{Status: topologyObserved, Value: "此图可见接入交换机。"})
	labels := missingTopologyOCRLabels(doc, item, []preparedSource{*ref})
	if slices.Contains(labels, "F3") || slices.Contains(labels, "Bs8/") ||
		!slices.Contains(labels, "WAF") || !slices.Contains(labels, "USG-6000") {
		t.Fatalf("不应混入无正文佐证的短乱码：%v", labels)
	}
}

// TestYuhuanEmptyGradeRecapIsNotAnIssue 用途 阻止等级复算通过句成为空待核卡。
// 参数 t 为旧摘要的测试上下文。
// 返回值 无。
func TestYuhuanEmptyGradeRecapIsNotAnIssue(t *testing.T) {
	issues := AuditIssues([]Result{{RuleID: "protection_level", Status: "manual",
		Message: "已复算最终等级等于业务信息和系统服务分项的较高值"}}, nil)
	if len(issues) != 0 {
		t.Fatalf("等级复算通过不能单独形成待核：%v", issues)
	}
}

// TestRepeatedFilingTableSixNamesUseTheirCaptions 用途 验证每张表六使用自身的页号和独立物理范围。
// 参数 t 为含两张同结构取样表及真实页号的 Word 测试上下文。
// 返回值 无。
func TestRepeatedFilingTableSixNamesUseTheirCaptions(t *testing.T) {
	var xml strings.Builder
	xml.WriteString(`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>`)
	for _, fraction := range []string{"1/2", "2/2"} {
		xml.WriteString(`<w:p><w:r><w:t>表六（` + fraction + `）数据摸底调查表</w:t></w:r></w:p><w:tbl>`)
		writeObjectFieldRows(&xml, [][]string{{"01数据名称", "档案数据"}, {"08数据月增长量", ""}})
		xml.WriteString(`</w:tbl>`)
	}
	xml.WriteString(`</w:body></w:document>`)
	doc := parseSyntheticFilingDocx(t, xml.String())
	results := planFilingDetailSubchecks([]Document{doc})
	for _, prefix := range []string{"[表六 1/2]", "[表六 2/2]"} {
		if !slices.ContainsFunc(results, func(item AuditSubcheck) bool {
			return strings.HasPrefix(item.Title, prefix+" 表六 08") && hasPhysicalReviewLocation(item.target)
		}) {
			t.Fatalf("未登记独立表六题签 %s", prefix)
		}
	}
}

// TestCompactReplyRecoversOnlyMissingOuterBrace 用途 复现完整 C 包字段只缺最后一层封口的真实返回形态。
// 参数 t 为有多种回执通道及截断反例的测试上下文。
// 返回值 无。
func TestCompactReplyRecoversOnlyMissingOuterBrace(t *testing.T) {
	raw := []byte(`{"passed_codes":["filing_business_description"],"subsystem_rows":[["n","f"]],"checks":{"report_system_data_call":{"status":"manual","findings":[{"description":"请核对数据调用","kind":"manual"}]}}`)
	job := semanticJob{bundle: bundleC, compact: true}
	reply, valid := readSemanticBundleReply(raw, job)
	if !valid || len(reply.PassedCodes) != 1 || len(reply.SubsystemRows) != 1 ||
		reply.Checks["report_system_data_call"].Status != "manual" {
		t.Fatalf("只缺外层封口时应保留已返回的原子回执：%+v", reply)
	}
	for _, broken := range [][]byte{raw[:len(raw)-1], []byte(`{"checks":{"field":{"status":"manu`),
		[]byte(`{"passed_codes":["one"],"checks":{"field":`)} {
		if _, ok := readSemanticBundleReply(broken, job); ok {
			t.Fatalf("不能补写未完整的子项：%s", broken)
		}
	}
	if _, valid := readSemanticBundleReply(raw, semanticJob{bundle: bundleD, compact: true}); valid {
		t.Fatal("其他语义包继续拒绝缺少封口的回包")
	}
}
