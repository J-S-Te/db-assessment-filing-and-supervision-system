package filingaudit

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

// TestServiceScopeRejectsUnrelatedOriginalText 用途 确保服务结论必须受到正确字段的双方原文支持。
// 参数 t 为同一对象的主件与合成模型结果测试上下文。
// 返回值 无。
func TestServiceScopeRejectsUnrelatedOriginalText(t *testing.T) {
	const message = "表二 05 选择两者均包括，R10 明确排除社会公众。"
	const formText = "表二 05 服务对象 ☑03两者均包括"
	const reportText = "R10 系统服务仅面向内部员工，不向社会公众提供系统服务"
	for _, scenario := range []struct {
		name, formLine, reportLine, status string
	}{
		{"同对象且有实际服务原文", formText, reportText, "fail"},
		{"同对象但只有网络设备引文", "源站地址 192.0.2.1", "防火墙型号 合成-FW-01", "manual"},
		{"引用报告其他字段", formText, "防火墙型号 合成-FW-01", "manual"},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			docs := []Document{
				auditFixture(form, "合成备案表.docx", "定级对象名称：合成档案系统", scenario.formLine),
				auditFixture(report, "合成定级报告.docx", "定级对象名称：合成档案系统", scenario.reportLine),
			}
			index := make(map[string]preparedSource)
			var cites []aiCitation
			for i, doc := range docs {
				source := aiSource(i+1, doc, doc.Lines[1].Location)
				source.Prompt.Text = doc.Lines[1].Text
				index[source.Prompt.ID] = source
				cites = append(cites, aiCitation{SourceID: source.Prompt.ID, Quote: doc.Lines[1].Text})
			}
			result := verifiedAIItem(aiItem{
				RuleID: "business_description", Status: "fail", Message: message, Evidence: cites,
				Findings: []aiFinding{{Kind: "cross_defect", Field: businessServiceScopeField,
					Code: "R10", Text: message, Evidence: cites}},
			}, index)
			if result.Status != scenario.status {
				t.Fatalf("应按双方字段核对服务范围，实际 %+v", result)
			}
		})
	}
}

// TestTopologyLocationRejectsIdenticalValues 用途 防止图文描述同值时输出明确差异。
// 参数 t 为同设备、同报告且图文一致的合成引文测试上下文。
// 返回值 无。
func TestTopologyLocationRejectsIdenticalValues(t *testing.T) {
	const message = "设备位置与网络分区不符。"
	finding := reviewFinding{Kind: "defect", Code: "R02", Field: "topology_asset_location",
		Subject: "SW-01", Text: message,
		Evidence: []Evidence{
			{AttachmentID: "report-a", ScopeID: report, Kind: "image", VisualRegionID: "region",
				Location: "原图", Quote: "SW-01 位于业务区"},
			{AttachmentID: "report-a", ScopeID: report,
				Location: "正文", Quote: "SW-01 位于业务区"},
		}}
	got := guardTopologyAssetResult(Result{RuleID: "assets", Status: "fail",
		Message: message, findings: []reviewFinding{finding}})
	if got.Status == "fail" || got.findings[0].Kind == "defect" {
		t.Fatalf("同值不能被证实为图文差异：%+v", got)
	}
}

// TestReportPromptKeepsIndependentAndDependentSubitems 用途 覆盖长件规则拆分时的子项归属和必要依赖。
// 参数 t 为报告提示词和各规则组的测试上下文。
// 返回值 无。
func TestReportPromptKeepsIndependentAndDependentSubitems(t *testing.T) {
	for _, c := range []struct {
		group, rule, subitem string
	}{
		{"identity", SystemInformationRuleID, "R02-01"},
		{"identity", UnitInformationRuleID, "R01-07"},
		{"identity", "responsible_person", "R01-06"},
		{"business", "business_description", "R03-06"},
		{"assets_data", "carried_data", "R03-06"},
		{"assets_data", "carried_data", "R04-06"},
	} {
		prompt := reportPromptForGroup(ruleGroup{id: c.group, rules: []string{c.rule}})
		if !strings.Contains(prompt, c.subitem) {
			t.Errorf("规则 %s 拆分后漏掉子项 %s", c.rule, c.subitem)
		}
	}
}

// TestSealsRequireVisualProofForPass 用途 核对清晰主材料签章图和文字声明的不同证明力。
// 参数 t 为原件范围内图像观察及文字出处的测试上下文。
// 返回值 无。
func TestSealsRequireVisualProofForPass(t *testing.T) {
	const text = "备案单位盖章栏可见完整清晰印章"
	for _, c := range []struct {
		kind, want string
	}{{"image", "pass"}, {"image_location", "manual"}, {"", "manual"}} {
		index := map[string]preparedSource{"V1": {
			Prompt: promptSource{Text: text, RuleID: "seals", Category: form},
			Ref:    Evidence{AttachmentID: "fixture", Kind: c.kind, Location: "封面盖章栏", Quote: text},
		}}
		got := verifiedAIItem(aiItem{RuleID: "seals", Status: "pass",
			Message: text, Evidence: []aiCitation{{SourceID: "V1", Quote: text}}}, index)
		if got.Status != c.want || len(got.Evidence) != 1 {
			t.Errorf("引文类型 %q 的签章状态期望 %s，实际 %+v", c.kind, c.want, got)
		}
	}
}

// TestFilingServiceCountKeepsScopedPending 用途 防止模型补查发现的跨区数量候选被直接丢掉。
// 参数 t 为尚无物理位置的结构化待核项测试上下文。
// 返回值 无。
func TestFilingServiceCountKeepsScopedPending(t *testing.T) {
	const text = "表二 05 选跨地市后数量未读清。"
	input := Result{RuleID: "business_description", Status: "manual", Message: text,
		findings: []reviewFinding{{Kind: "pending", Field: "filing_form_branch_cross_city_quantity", Text: text}}}
	got := guardAuditReviewScope(input)
	if !slices.ContainsFunc(got.findings, func(finding reviewFinding) bool {
		return finding.Kind == "pending" && finding.Text == text
	}) {
		t.Fatalf("应保留跨区数量的独立待核，实际 %+v", got)
	}
}

// TestEmptyTemplateSkipsModelRequests 用途 验证仅模板时给出材料提示并跳过模型。
// 参数 t 为无实填的合成 Word 汇总测试上下文。
// 返回值 无。
func TestEmptyTemplateSkipsModelRequests(t *testing.T) {
	var markup strings.Builder
	markup.WriteString(`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">
	<w:body><w:p><w:r><w:t>填表说明</w:t></w:r></w:p>
	<w:p><w:r><w:t>表二 定级对象情况</w:t></w:r></w:p><w:tbl>`)
	writeObjectFieldRows(&markup, [][]string{
		{"地理服务范围", "□本省 □跨省"},
		{"服务对象", "□本单位内部人员 □社会公众"},
	})
	markup.WriteString(`</w:tbl></w:body></w:document>`)
	doc := parseSyntheticFilingDocx(t, markup.String())
	model := newDeepSeek(defaultDeepSeekConfig(), "fixture-key")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("空模板应跳过模型")
		w.WriteHeader(http.StatusBadRequest)
	}))
	defer server.Close()
	model.endpoint = server.URL
	result, err := model.AssessBatch(t.Context(), []Document{doc}, Unit{}, nil)
	if !errors.Is(err, ErrNoEvidence) || len(result.Materials) != 1 ||
		!strings.Contains(result.Materials[0].FailureReason, "尚未提供待审核的备案表") {
		t.Fatalf("应展示对应材料的空模板提示，结果 %+v，错误 %v", result.Materials, err)
	}
}

// TestCertificateUnknownUseRemainsPending 用途 防止无明确技术适用范围时备案证明整项通过。
// 参数 t 为只引用可读表四大标题的合成测试上下文。
// 返回值 无。
func TestCertificateUnknownUseRemainsPending(t *testing.T) {
	doc := auditFixture(form, "合成备案表.docx", "表四 新技术新应用场景")
	source := aiSource(1, doc, doc.Lines[0].Location)
	source.Prompt.Text = doc.Lines[0].Text
	item := aiItem{RuleID: "filing_certificate", Status: "pass", Message: "备案证明符合要求。",
		Evidence: []aiCitation{{SourceID: source.Prompt.ID, Quote: source.Prompt.Text}}}
	result := verifiedAIItem(item, map[string]preparedSource{source.Prompt.ID: source})
	if result.Status != "manual" || !strings.Contains(result.Message, "适用条件") {
		t.Fatalf("没有云和大数据实际勾选时应列明待核：%+v", result)
	}
}

// TestMaterialIssuesRequireConfirmedLevel 用途 阻止模型绕过表五的三级适用条件。
// 参数 t 为带表五栏目和缺级别证据的合成 Word。
// 返回值 无。
func TestMaterialIssuesRequireConfirmedLevel(t *testing.T) {
	doc := branchWordFixture(t, "表五 定级对象提交材料情况", [][]string{
		{"序号", "材料名称", "有／无", "附件名称"},
		{"01", "拓扑及说明", "☑有 □无", ""},
	})
	var quote, location string
	for _, line := range doc.Lines {
		if strings.Contains(line.Text, "☑有") {
			quote, location = line.Text, line.Location
			break
		}
	}
	source := aiSource(1, doc, location)
	source.Prompt.Text = quote
	const text = "表五 01 拓扑及说明附件名称未填写。"
	citations := []aiCitation{{SourceID: source.Prompt.ID, Quote: quote}}
	got := verifiedAIItem(aiItem{RuleID: "assets", Status: "fail", Message: text, Evidence: citations,
		Findings: []aiFinding{{Kind: "defect", Field: "filing_form_branch_materials_01_attachment",
			Text: text, Evidence: citations}}},
		map[string]preparedSource{source.Prompt.ID: source})
	if got.Status == "fail" || len(got.findings) != 1 || got.findings[0].Kind != "pending" {
		t.Fatalf("表五缺少适用等级时只能待核：%+v", got)
	}
}

// TestGroupedCarriedDataKeepsR04FlowSources 用途 验证承载数据分组取得 R04 的实际流转。
// 参数 t 为包含相关流转和同词无关正文的合成定级报告。
// 返回值 无。
func TestGroupedCarriedDataKeepsR04FlowSources(t *testing.T) {
	const flow = "数据流转：办件记录由受理系统分别向档案平台推送。"
	const unrelated = "数据流转：以下是办公附件与适用模板的说明。"
	doc := auditFixture(report, "合成定级报告.docx", "定级对象名称：合成办件系统",
		"（三）承载业务", "办理登记并与档案平台共享办件记录。", "（四）承载数据", flow,
		"（五）安全责任", unrelated)
	group := ruleGroup{id: "assets_data", rules: []string{carriedDataRuleID}}
	sources, _ := prepareDocumentSources(doc, &group)
	has := func(text string) bool {
		return slices.ContainsFunc(sources, func(source preparedSource) bool {
			return strings.Contains(source.Prompt.Text, text)
		})
	}
	if !has(flow) || has(unrelated) {
		t.Fatalf("R04 流转依据应进入分组且排除其他章节的同话题文字：%+v", sourcePrompts(sources))
	}
}

// TestMaterialFinalResultsUseActualRowStatus 用途 核对仅有案语或带逐项发现时的表五发布状态。
// 参数 t 为同对象明确二级或三级及真实附件值格的合成回包测试。
// 返回值 无。
func TestMaterialFinalResultsUseActualRowStatus(t *testing.T) {
	for _, c := range []struct {
		label, grade, filled, want string
		structured                 bool
	}{
		{"二级案语", "第二级", "", "manual", false},
		{"三级已填", "第三级", "合成拓扑说明", "manual", true},
		{"三级缺项", "第三级", "", "fail", false},
	} {
		t.Run(c.label, func(t *testing.T) {
			doc := originalBranchFixture(t,
				originalBranchTable{"表三 定级对象定级情况", [][]string{
					{"定级对象名称", "合成甲系统"}, {"03定级对象安全保护等级", "☑" + c.grade},
				}},
				originalBranchTable{"表五 定级对象提交材料情况", [][]string{
					{"定级对象名称", "合成甲系统"},
					{"01网络拓扑及说明", "☑有 □无", "附件名称", c.filled},
				}})
			var index map[string]preparedSource
			var refs []aiCitation
			for _, line := range doc.Lines {
				if line.Text == "☑有 □无" {
					source := aiSource(1, doc, line.Location)
					source.Prompt.Text = line.Text
					index = map[string]preparedSource{source.Prompt.ID: source}
					refs = []aiCitation{{SourceID: source.Prompt.ID, Quote: line.Text}}
					break
				}
			}
			const text = "表五 01 拓扑及说明附件名称未填写。"
			item := aiItem{RuleID: "assets", Status: "fail", Message: text, Evidence: refs}
			if c.structured {
				item.Findings = []aiFinding{{Kind: "defect", Field: "filing_form_branch_materials_01_attachment",
					Text: text, Evidence: refs}}
			}
			got := verifiedAIItem(item, index)
			if got.Status != c.want {
				t.Fatalf("表五同对象适用等级和真实附件格应决定缺陷，实际 %+v", got)
			}
		})
	}
}

// TestReadableProofDoesNotReplaceTechnologySelection 用途 验证清晰云证明图不能代替表四勾选。
// 参数 t 为同一原件清晰证明图以及不同采用状态的合成上下文。
// 返回值 无。
func TestReadableProofDoesNotReplaceTechnologySelection(t *testing.T) {
	const imageText = "合成云平台证明标明第三级，编号已脱敏"
	for _, c := range []struct{ selection, want string }{
		{"□是 □否", "manual"},
		{"☑是 □否", "pass"},
	} {
		doc := certificateVisualFixture(t, c.selection, "□是 ☑否")
		source := imageObservationSource(doc, doc.Images[0], 0,
			visualObservation{Status: topologyObserved, Value: imageText})
		item := aiItem{RuleID: "filing_certificate", Status: "pass", Message: "备案证明符合要求。",
			Evidence: []aiCitation{{SourceID: source.Prompt.ID, Quote: imageText}}}
		got := verifiedAIItem(item, map[string]preparedSource{source.Prompt.ID: *source})
		if got.Status != c.want || len(got.Evidence) == 0 {
			t.Errorf("已读图像应保留，实际采用 %s 的预期结论为 %s，得到 %+v", c.selection, c.want, got)
		}
	}
}
