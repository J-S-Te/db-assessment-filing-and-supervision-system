package filingaudit

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
)

// TestTableWindowKeepsFirstRowContext 用途 验证续接大表时保留已脱敏的原件首行作为上下文。
// 参数 t 为模型请求替身和合成 Word 表格的测试上下文。
// 返回值 无。
func TestTableWindowKeepsFirstRowContext(t *testing.T) {
	doc := Document{FileName: "定级报告.docx", AttachmentID: "report", Kind: report}
	doc.Lines = append(doc.Lines,
		Line{Location: "第 1 段", Text: "系统名称", Structure: &wordLocation{Table: 1, Row: 1, Column: 1}},
		Line{Location: "第 2 段", Text: "负责人 13812345678", Structure: &wordLocation{Table: 1, Row: 1, Column: 2}},
	)
	for row := 2; row <= 60; row++ {
		doc.Lines = append(doc.Lines, Line{Location: fmt.Sprintf("第 %d 段", row+1),
			Text: strings.Repeat("原文需要审核", 30), Structure: &wordLocation{Table: 1, Row: row, Column: 1}})
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			Messages []struct{ Content json.RawMessage }
		}
		var parts []aiContent
		if json.NewDecoder(r.Body).Decode(&request) != nil || len(request.Messages) < 2 ||
			json.Unmarshal(request.Messages[1].Content, &parts) != nil || len(parts) == 0 {
			t.Error("未收到合法模型请求")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		var payload struct {
			Rules   []Rule
			Sources []promptSource
			Window  struct {
				Number       int
				Total        int
				First        string
				TableContext []struct{ Text string }
			}
		}
		if err := json.Unmarshal([]byte(parts[0].Text), &payload); err != nil {
			t.Error(err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		window := payload.Window
		if window.Total < 2 {
			t.Error("测试原件必须跨越多个原文分段")
		}
		if window.Number > 1 {
			if len(window.TableContext) != 2 || window.TableContext[0].Text != "系统名称" ||
				window.TableContext[1].Text != "负责人 138****5678" {
				t.Errorf("表格续块遗漏已脱敏的首行语境：%+v", window.TableContext)
			}
			if window.First == "第 1 段" || slices.ContainsFunc(payload.Sources, func(source promptSource) bool {
				return source.Location == "第 1 段"
			}) {
				t.Error("续块范围和可引用证据不能被表格语境改写")
			}
		} else if len(window.TableContext) != 0 {
			t.Error("首块已经包含原件首行，无需重复附带")
		}
		writeScopedFixture(w, payload.Rules, false)
	}))
	defer server.Close()
	model := newDeepSeek(defaultDeepSeekConfig(), "fixture-key")
	model.endpoint = server.URL
	file := reviewedDocument{doc: doc}
	batch := BatchResult{Materials: make([]MaterialReview, 1)}
	if err := model.reviewFileWindows(t.Context(), &file, 0, Unit{},
		func(string, []MaterialReview, int) error { return nil }, &batch, nil); err != nil {
		t.Fatal(err)
	}
}

// TestIdentityModelEvidenceStaysWithinSplitRules 用途 验证拆分后的规则只能引用本项字段。
// 参数 t 为合成备案原文、模型条目及判定结果的测试上下文。
// 返回值 无。
func TestIdentityModelEvidenceStaysWithinSplitRules(t *testing.T) {
	const systemRule, unitRule = "system_information", "unit_information"
	const systemName, credit = "定级对象名称：综合业务系统", "统一社会信用代码：91330100MA27XU6U0Q"
	index := map[string]preparedSource{
		"S1": {Prompt: promptSource{Text: systemName}, Ref: Evidence{AttachmentID: "form", Location: "第 1 段"}},
		"S2": {Prompt: promptSource{Text: credit}, Ref: Evidence{AttachmentID: "form", Location: "第 2 段"}},
	}
	for _, test := range []struct{ rule, id, quote, want string }{
		{systemRule, "S1", systemName, "pass"},
		{systemRule, "S2", credit, "manual"},
		{unitRule, "S1", systemName, "manual"},
		{unitRule, "S2", credit, "pass"},
	} {
		item := aiItem{RuleID: test.rule, Status: "pass", Message: "实填字段已核验",
			Evidence: []aiCitation{{SourceID: test.id, Quote: test.quote}}}
		if result := verifiedAIItem(item, index); result.Status != test.want {
			t.Errorf("规则 %s 引用 %s 得到 %s，预期为 %s", test.rule, test.id, result.Status, test.want)
		}
	}
	wrong := aiFinding{Kind: "defect", Field: "filing_unit_credit_code", Text: "信用代码与名录不一致",
		Evidence: []aiCitation{{SourceID: "S2", Quote: credit}}}
	if _, allowed := verifiedFinding(systemRule, wrong, index); allowed {
		t.Error("系统信息不应保留单位信用代码发现")
	}
}

// TestIdentityModelSummaryDropsMisroutedText 用途 验证已取到本项证据时也不能发布另一项的审核意见。
// 参数 t 为两类合成原文及独立问题的测试上下文。
// 返回值 无。
func TestIdentityModelSummaryDropsMisroutedText(t *testing.T) {
	const systemName = "系统名称：综合业务系统"
	const unitName = "单位名称：合成单位"
	const date = "定级时间：2025年1月1日"
	const filledDate = "填表日期：2025年1月2日"
	const systemMismatch = "系统名称与定级报告不一致"
	const creditMismatch = "统一社会信用代码与本地单位名录不一致"
	const dateMismatch = "定级时间与填表日期不一致"
	index := map[string]preparedSource{
		"S1": {Prompt: promptSource{Text: systemName}, Ref: Evidence{AttachmentID: "form", Location: "第 1 段"}},
		"S2": {Prompt: promptSource{Text: unitName}, Ref: Evidence{AttachmentID: "form", Location: "第 2 段"}},
	}
	dateForm := auditFixture(form, "合成备案表.doc", "表三定级对象定级情况", date, filledDate)
	dateForm.Lines[1].Location, dateForm.Lines[2].Location = "第 3 段", "第 4 段"
	for i, quote := range []string{date, filledDate} {
		source := aiSource(i+3, dateForm, dateForm.Lines[i+1].Location)
		source.Prompt.Text = quote
		index[source.Prompt.ID] = source
	}
	for _, test := range []struct{ rule, id, quote, message, removed, want string }{
		{SystemInformationRuleID, "S1", systemName, creditMismatch, creditMismatch, "manual"},
		{SystemInformationRuleID, "S1", systemName, systemMismatch + "。" + creditMismatch, creditMismatch, "fail"},
		{UnitInformationRuleID, "S2", unitName, systemMismatch, systemMismatch, "manual"},
		{UnitInformationRuleID, "S2", unitName, creditMismatch + "。" + systemMismatch, systemMismatch, "fail"},
		{"classification_date", "S3", date, creditMismatch, creditMismatch, "manual"},
		{"classification_date", "S3", date, dateMismatch + "。" + creditMismatch, creditMismatch, "fail"},
	} {
		item := aiItem{RuleID: test.rule, Status: "fail", Message: test.message,
			Evidence: []aiCitation{{SourceID: test.id, Quote: test.quote}}}
		if test.rule == "classification_date" {
			item.Evidence = append(item.Evidence, aiCitation{SourceID: "S4", Quote: filledDate})
		}
		result := verifiedAIItem(item, index)
		if result.Status != test.want || strings.Contains(result.Message, test.removed) {
			t.Errorf("规则 %s 得到 %s %q，预期 %s 且排除 %q", test.rule, result.Status, result.Message, test.want, test.removed)
		}
	}
}

// TestIdentityGuardKeepsOnlyMatchingClauses 用途 验证同一逗号句只保留本审核项的结论和依据。
// 参数 t 为合成原文及混合模型说明测试上下文。
// 返回值 无。
func TestIdentityGuardKeepsOnlyMatchingClauses(t *testing.T) {
	const dates = "定级时间与填表日期一致"
	const credit = "统一社会信用代码与名录不一致"
	const system = "系统名称与备案表一致"
	for _, tc := range []struct{ rule, field, proof, message, retained, removed, status string }{
		{"classification_date", "report_dates", "定级日期：2025年1月1日", dates + "，但" + credit + "。", dates, credit, "manual"},
		{SystemInformationRuleID, "system_name", "系统名称：综合业务系统", credit + ", 但" + system, system, credit, "manual"},
		{UnitInformationRuleID, "filing_unit_credit_code", "统一社会信用代码：91330100MA27XU6U0Q",
			system + "，但" + credit, credit, system, "fail"},
	} {
		index := map[string]preparedSource{"S1": {Prompt: promptSource{Text: tc.proof}, Ref: Evidence{Location: "第 3 段"}}}
		ref := aiCitation{SourceID: "S1", Quote: tc.proof}
		item := aiItem{RuleID: tc.rule, Status: "fail", Message: tc.message, Evidence: []aiCitation{ref},
			Findings: []aiFinding{{Kind: "defect", Field: tc.field, Text: tc.message, Evidence: []aiCitation{ref}}}}
		result := verifiedAIItem(item, index)
		if result.Status != tc.status || !strings.Contains(result.Message, tc.retained) ||
			strings.Contains(result.Message, tc.removed) || len(result.Evidence) != 1 ||
			slices.ContainsFunc(result.findings, func(finding reviewFinding) bool {
				return strings.Contains(finding.Text, tc.removed)
			}) {
			t.Errorf("规则 %s 应保留本项和原文依据，实际 %+v", tc.rule, result)
		}
	}
}

// TestFilingServiceModelDropsCanceledComparisons 用途 验证表二 05 旧比对结论不影响报告正文审核。
// 参数 t 为合成引文及模型回包测试上下文。
// 返回值 无。
func TestFilingServiceModelDropsCanceledComparisons(t *testing.T) {
	const comparison = "备案表表二 05 服务对象与定级报告 R10 不一致"
	const quantity = "表二 05 地理服务范围选跨省后缺少省份数量"
	const reportCheck = "定级报告 R03 缺少实际服务对象说明"
	const businessCheck = "备案表业务描述列明办理登记，但定级报告 R10 服务对象说明明确不支持登记业务"
	const proof = "R03 承载业务：办理资料登记"
	index := map[string]preparedSource{"S1": {Prompt: promptSource{Text: proof, Category: report}, Ref: Evidence{Location: "第 3 段"}}}
	for _, test := range []struct{ message, status, kept string }{
		{comparison, "manual", ""},
		{quantity + "。" + comparison + "。" + reportCheck, "fail", reportCheck},
		{comparison + "。" + businessCheck, "fail", businessCheck},
	} {
		ref := aiCitation{SourceID: "S1", Quote: proof}
		item := aiItem{RuleID: "business_description", Status: "fail", Message: test.message, Evidence: []aiCitation{ref},
			Findings: []aiFinding{{Kind: "cross_defect", Field: "service_audience_consistency", Text: comparison, Evidence: []aiCitation{ref}}}}
		result := verifiedAIItem(item, index)
		if result.Status != test.status || len(result.findings) != 0 || !strings.Contains(result.Message, test.kept) ||
			containsOne(result.Message, []string{comparison, quantity}) {
			t.Errorf("只应保留报告正文问题，实际 %+v", result)
		}
	}
}

// TestReviewScopeKeepsInterconnectAndExternalFlowIndependent 用途 验证本地规则中的数据调用、内部流转和外部交互各自保留。
// 参数 t 为不同字段审核意见的测试上下文。
// 返回值 无。
func TestReviewScopeKeepsInterconnectAndExternalFlowIndependent(t *testing.T) {
	const call = "R03-06 数据调用未说明有无跨系统调用"
	const interconnection = "R03-05 系统互联缺少实际互联对象"
	const internalFlow = "表六第10项单位间数据流转未填本单位内部部门"
	const externalFlow = "表六第10项外部单位来源填报名称缺失"
	const reportFlow = "R04-06 报告中跨定级范围流转缺少接收系统"
	for _, test := range []struct{ rule, message, kept, removed string }{
		{"business_description", call + "。" + interconnection, call + "。" + interconnection, "错误口径"},
		{"carried_data", internalFlow + "。" + externalFlow + "。" + reportFlow, internalFlow + "。\n" + reportFlow, externalFlow},
	} {
		result := guardAuditReviewScope(Result{RuleID: test.rule, Status: "fail", Message: test.message})
		if result.Status != "fail" || !strings.Contains(result.Message, test.kept) || strings.Contains(result.Message, test.removed) {
			t.Errorf("规则 %s 应保留适用缺陷，实际 %+v", test.rule, result)
		}
	}
}

// TestCrossFindingAcceptsKnownFieldsWithoutColon 用途 验证已定位字段的表格引文可独立支持同口径差异。
// 参数 t 为带有合成引文和负向对照的测试上下文。
// 返回值 无。
func TestCrossFindingAcceptsKnownFieldsWithoutColon(t *testing.T) {
	tests := []struct {
		name, rule, left, right string
		expect                  bool
	}{
		{"最终等级", "protection_level", "最终安全保护等级 第三级", "最终等级：第二级", true},
		{"定级日期", "classification_date", "04 定级时间 2025年2月1日", "定级日期 2025-02-02", true},
		{"相同日期", "classification_date", "定级日期 2025年2月1日", "定级时间：2025-02-01", false},
		{"定级与投运口径", "classification_date", "定级时间 2025年2月1日", "投入运行时间 2025-02-02", false},
		{"最终与分项口径", "protection_level", "最终等级 第三级", "业务信息安全保护等级 第二级", false},
		{"模板和表述", "protection_level", "最终等级 示例 第三级", "最终等级 第二级", false},
		{"字段仅出现于句中", "classification_date", "原文未载定级日期 2025-02-01", "定级日期 2025-02-02", false},
		{"对象编号", "object_number", "定级对象编号 25001", "对象编号：25002", true},
		{"不同单位角色", UnitInformationRuleID, "定级单位名称 甲单位", "运营使用单位名称 乙单位", false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			refs := []Evidence{{AttachmentID: "form", Quote: test.left}, {AttachmentID: "report", Quote: test.right}}
			if actual := crossFindingHasDifferentValues(test.rule, refs); actual != test.expect {
				t.Errorf("%q / %q 的比对为 %t，预期为 %t", test.left, test.right, actual, test.expect)
			}
			refs[1].AttachmentID = refs[0].AttachmentID
			if crossFindingHasDifferentValues(test.rule, refs) {
				t.Error("不同值来自同一原件时仍不可报为跨材料差异")
			}
		})
	}
}

// TestFilingUnitAliasRequiresSameClassificationObject 用途 验证备案单位与定级责任单位只在同一对象原件间对照。
// 参数 t 为同时提供同对象与不同对象原件的测试上下文。
// 返回值 无。
func TestFilingUnitAliasRequiresSameClassificationObject(t *testing.T) {
	const filedUnit = "备案单位名称：甲单位"
	for _, test := range []struct{ name, object, reportUnit, kind string }{
		{"同一对象的责任单位", "综合业务系统", "定级责任单位：乙单位", "cross_defect"},
		{"不同对象的同名字段", "其他业务系统", "定级责任单位：乙单位", "pending"},
		{"同一对象的不同角色", "综合业务系统", "运营使用单位名称：乙单位", "pending"},
		{"同一对象的同值", "综合业务系统", "定级责任单位：甲单位", "pending"},
	} {
		t.Run(test.name, func(t *testing.T) {
			formDoc := auditFixture(form, "合成备案表.docx", "系统名称：综合业务系统", filedUnit)
			reportDoc := auditFixture(report, "合成报告.docx", "系统名称："+test.object, test.reportUnit)
			left := aiSource(1, formDoc, formDoc.Lines[1].Location)
			right := aiSource(2, reportDoc, reportDoc.Lines[1].Location)
			left.Prompt.Text, right.Prompt.Text = filedUnit, test.reportUnit
			index := map[string]preparedSource{"S1": left, "S2": right}
			finding := aiFinding{Kind: "cross_defect", Field: "filing_unit_name", Text: "备案单位名称不一致",
				Evidence: []aiCitation{{SourceID: "S1", Quote: filedUnit}, {SourceID: "S2", Quote: test.reportUnit}}}
			result, ok := verifiedFinding(UnitInformationRuleID, finding, index)
			if !ok || result.Kind != test.kind {
				t.Errorf("单位角色核对为 %s，预期为 %s，内容 %+v", result.Kind, test.kind, result)
			}
		})
	}
}

// TestIndustryOtherRemarkNeverReachesModel 用途 验证备案表行业备注在各模型阶段均保持本地留存。
// 参数 t 为含两份合成原件及循环模型服务的测试上下文。
// 返回值 无。
func TestIndustryOtherRemarkNeverReachesModel(t *testing.T) {
	const remark = "只在本地留存的合成行业备注"
	const selected = "☑99其他"
	formDoc := auditFixture(form, "合成备案表.pdf", "表一 单位基本情况", "13 行业类别", "□22银行",
		selected+"："+remark, "表一 14 本次备案数量", "表二 定级对象情况", "系统名称：综合业务系统",
		strings.Repeat("本段用于触发原文分段。", 400))
	for i := range formDoc.Lines {
		formDoc.Lines[i].Location = fmt.Sprintf("第 %d 段", i+1)
	}
	formSources, _ := prepareAISources(formDoc)
	for _, source := range formSources {
		if strings.Contains(source.Prompt.Text, remark) {
			t.Error("独立来源入口把 99 其他备注放入模型输入")
		}
	}
	var file, window, cross, final, selection atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
			return
		}
		if bytes.Contains(raw, []byte(remark)) {
			t.Error("模型请求出现本地留存的行业备注")
		}
		if bytes.Contains(raw, []byte(selected)) {
			selection.Store(true)
		}
		request, _ := readGroupFixture(t, raw)
		switch {
		case bytes.Contains(raw, []byte("fileReviews")):
			final.Store(true)
		case request.Stage == "cross_check":
			cross.Store(true)
		case bytes.Contains(raw, []byte(`\"window\"`)):
			window.Store(true)
		default:
			file.Store(true)
		}
		writeScopedFixture(w, request.Rules, request.Stage == "cross_check")
	}))
	defer server.Close()
	model := newDeepSeek(defaultDeepSeekConfig(), "fixture-key")
	model.endpoint = server.URL
	reportDoc := auditFixture(report, "合成报告.docx", "系统名称：综合业务系统")
	if _, err := model.AssessBatch(t.Context(), []Document{formDoc, reportDoc}, Unit{}, nil); err != nil {
		t.Fatal(err)
	}
	if !file.Load() || !window.Load() || !cross.Load() || !final.Load() || !selection.Load() {
		t.Errorf("应实际覆盖独审、原文分段、跨材料和终审并保留选项：%t %t %t %t %t",
			file.Load(), window.Load(), cross.Load(), final.Load(), selection.Load())
	}
	if formDoc.Lines[3].Text != selected+"："+remark {
		t.Error("送模屏蔽不得覆盖备案表原始备注")
	}
}

// TestResponsibilityHeadingAloneSupportsOnlyManualReview 用途 核对标题定位与实际未填字段的证据区别。
// 参数 t 为合成引用、规则结论及逐条发现的测试上下文。
// 返回值 无。
func TestResponsibilityHeadingAloneSupportsOnlyManualReview(t *testing.T) {
	const heading = "（一）责任主体"
	const actualBlank = "安全主管部门：未填"
	const suggestion = "安全主管部门未找到，建议补写实际主管部门。"
	index := map[string]preparedSource{
		"S1": {Prompt: promptSource{Text: heading}, Ref: Evidence{Location: "第 1 段"}},
		"S2": {Prompt: promptSource{Text: actualBlank}, Ref: Evidence{Location: "第 2 段"}},
	}
	for _, test := range []struct {
		id, quote, status, kind string
	}{
		{"S1", heading, "manual", "pending"},
		{"S2", actualBlank, "fail", "defect"},
	} {
		refs := []aiCitation{{SourceID: test.id, Quote: test.quote}}
		result := verifiedAIItem(aiItem{RuleID: "responsible_entity", Status: "fail", Message: suggestion,
			Evidence: refs, Findings: []aiFinding{{Kind: "defect", Field: "security_department", Code: "R01",
				Text: suggestion, Evidence: refs}}}, index)
		if result.Status != test.status || result.Message != suggestion || len(result.Evidence) != 1 ||
			result.Evidence[0].Quote != test.quote || len(result.findings) != 1 || result.findings[0].Kind != test.kind {
			t.Errorf("引文 %q 的规则状态或独立发现处理错误：%+v", test.quote, result)
		}
	}
}

// TestPreserveResponsibilityHeadingBesideConfirmedFailure 用途 保留已确认缺陷旁的标题定位待核事项。
// 参数 t 为同一规则含明确未填和另一项标题引文的测试上下文。
// 返回值 无。
func TestPreserveResponsibilityHeadingBesideConfirmedFailure(t *testing.T) {
	const suggestion = "安全主管部门未找到，建议补写实际主管部门。"
	const explicit = "定级责任单位：未填"
	const heading = "（一）责任主体"
	confirmed := Result{RuleID: "responsible_entity", Status: "fail", Message: explicit,
		Evidence: []Evidence{{AttachmentID: "report-id", Location: "第 2 段", Quote: explicit}}}
	unconfirmed := Result{RuleID: "responsible_entity", Status: "manual", Message: suggestion,
		Evidence: []Evidence{{AttachmentID: "report-id", Location: "第 1 段", Quote: heading}}}
	results := []Result{confirmed}
	preserveDocumentIssues(results, []reviewedDocument{{doc: Document{Kind: report}, checks: []Result{unconfirmed}}})
	got := results[0]
	if got.Status != "fail" || !strings.Contains(got.Message, explicit) ||
		!strings.Contains(got.Message, "【待核实】"+suggestion) || len(got.Evidence) != 2 {
		t.Fatalf("应保留明确缺陷并把章节线索列为待核：%+v", got)
	}
}

// TestBusinessServiceScopeRequiresSameObject 用途 验证合成的表二 05 与 R10 明确冲突需同对象原文。
// 参数 t 为真实来源校验与对象配对的测试上下文。
// 返回值 无。
func TestBusinessServiceScopeRequiresSameObject(t *testing.T) {
	const formText = "表二 05 服务对象 ☑03两者均包括"
	const reportText = "R10 系统服务仅面向内部员工，不向社会公众提供系统服务"
	const message = "表二 05 选择两者均包括，R10 明确排除社会公众。"
	for _, scenario := range []struct {
		name, system, status, kind string
	}{
		{"同一对象", "合成档案系统", "fail", "cross_defect"},
		{"不同对象", "合成其他系统", "manual", "pending"},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			application := auditFixture(form, "合成备案表.docx", "定级对象名称：合成档案系统", formText)
			classification := auditFixture(report, "合成定级报告.docx", "定级对象名称："+scenario.system, reportText)
			index := make(map[string]preparedSource)
			var citations []aiCitation
			for i, doc := range []Document{application, classification} {
				source := aiSource(i+1, doc, doc.Lines[1].Location)
				source.Prompt.Text = doc.Lines[1].Text
				index[source.Prompt.ID] = source
				citations = append(citations, aiCitation{SourceID: source.Prompt.ID, Quote: doc.Lines[1].Text})
			}
			result := verifiedAIItem(aiItem{RuleID: "business_description", Status: "fail", Message: message, Evidence: citations,
				Findings: []aiFinding{{Kind: "cross_defect", Field: businessServiceScopeField, Code: "R10", Text: message, Evidence: citations}}},
				index)
			if result.Status != scenario.status || len(result.findings) != 1 || result.findings[0].Kind != scenario.kind {
				t.Fatalf("服务对象差异只由同对象双方的实际服务表述支持：%+v", result)
			}
		})
	}
}
