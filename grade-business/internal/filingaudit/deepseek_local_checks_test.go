package filingaudit

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync/atomic"
	"testing"
)

// TestBatchRoutesProvenFilingFieldsLocally 用途 验证相同正式规则下已结清和缺证字段仍各自处理。
// 参数 t 为合成备案表与本地模型服务的测试上下文。
// 返回值 无。
func TestBatchRoutesProvenFilingFieldsLocally(t *testing.T) {
	doc := identityWordFixture(t, [][]string{
		{"02", "统一社会信用代码", ""},
		{"05", "行政区划代码", "0576"},
		{"11", "隶属关系", "□01中央 ☑02省 □03地 □04县 □09其他"},
	}, "合成系统")
	doc.Lines = append(doc.Lines,
		Line{Location: "第 101 段", Text: "表三 定级对象定级情况"},
		Line{Location: "第 102 段", Text: "定级时间：2026年10月22日"},
		Line{Location: "第 103 段", Text: "填表日期：2026年10月23日"},
	)
	var documents, summaries atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		checkLocalAuditRequest(t, w, r, &documents, &summaries)
	}))
	defer server.Close()

	model := newDeepSeek(defaultDeepSeekConfig(), "fixture-key")
	model.endpoint = server.URL
	batch, err := model.AssessBatch(t.Context(), []Document{doc}, Unit{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if documents.Load() == 0 || summaries.Load() == 0 {
		t.Fatal("应当实测逐件请求及终审请求")
	}
	if !slices.ContainsFunc(batch.Checks, func(result Result) bool {
		return result.RuleID == "classification_date" && result.Status == "fail" &&
			slices.ContainsFunc(result.findings, func(finding reviewFinding) bool {
				return finding.Field == "filing_form_dates" && len(finding.Evidence) == 2
			})
	}) {
		t.Fatalf("模型未复核该字段时仍须发布本地日期缺陷：%+v", batch.Checks)
	}
}

// checkLocalAuditRequest 用途 验证同一模型请求内确定字段与待查字段的精确范围。
// 参数 t、w、r 为测试上下文、模型响应及请求，documents、summaries 记录已覆盖的请求阶段。
// 返回值 无。
func checkLocalAuditRequest(t *testing.T, w http.ResponseWriter, r *http.Request,
	documents, summaries *atomic.Int32,
) {
	t.Helper()
	var wire struct {
		Messages []struct{ Content json.RawMessage }
	}
	if json.NewDecoder(r.Body).Decode(&wire) != nil || len(wire.Messages) != 2 {
		t.Error("未收到期望的模型请求")
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	body := wire.Messages[1].Content
	var parts []aiContent
	var plain string
	switch {
	case json.Unmarshal(body, &parts) == nil && len(parts) == 1:
		plain = parts[0].Text
	case json.Unmarshal(body, &plain) != nil:
		t.Error("模型输入无法解码")
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	type scopedField struct {
		RuleID, Field, Status string
		SourceIDs             []string
	}
	var input struct {
		LocalChecks   []scopedField
		PendingChecks []struct{ RuleID, Field, ScopeKey string }
		Rules         []Rule
		Sources       []promptSource
		FileReviews   json.RawMessage
	}
	if json.Unmarshal([]byte(plain), &input) != nil {
		t.Error("模型输入正文格式无效")
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	if len(input.FileReviews) == 0 {
		documents.Add(1)
	} else {
		summaries.Add(1)
	}
	for _, check := range input.LocalChecks {
		if check.Field == "filing_unit_credit_code" || len(check.SourceIDs) == 0 {
			t.Errorf("缺证字段不得退出待审范围：%+v", check)
		}
	}
	for _, field := range []string{"district_code", "filing_affiliation", "filing_form_dates"} {
		if !slices.ContainsFunc(input.LocalChecks, func(check scopedField) bool {
			return check.Field == field
		}) {
			t.Errorf("未把已核字段 %s 标记为本地完成，终审=%t", field, len(input.FileReviews) != 0)
		}
	}
	if len(input.PendingChecks) == 0 {
		t.Error("实际请求必须携带剩余审核动作")
	}
	for _, action := range input.PendingChecks {
		if slices.Contains([]string{"district_code", "filing_affiliation", "filing_form_dates"}, action.Field) {
			t.Errorf("本地已结清的动作仍在待审清单：%s", action.Field)
		}
	}
	if !slices.ContainsFunc(input.PendingChecks, func(action struct{ RuleID, Field, ScopeKey string }) bool {
		return action.Field == "filing_unit_credit_code"
	}) {
		t.Error("信用代码缺证的检查动作必须保留在待审清单")
	}
	if !slices.ContainsFunc(input.Rules, func(rule Rule) bool { return rule.ID == UnitInformationRuleID }) {
		t.Error("缺证的信用代码仍属于系统信息和单位信息待审范围")
	}
	writeScopedFixture(w, input.Rules, false)
}

// TestLocalAuditReferencesKeepPhysicalScope 用途 防止已知字段跨分册、位置或摘录误用于其他事项。
// 参数 t 为同附件两个合成原件范围的测试上下文。
// 返回值 无。
func TestLocalAuditReferencesKeepPhysicalScope(t *testing.T) {
	first := Document{FileName: "合成合订.docx", AttachmentID: "bundle", ScopeID: "form-a"}
	other := first
	other.ScopeID = "form-b"
	ref := first.evidenceAt("第 2 段", "0576")
	wrongScope := aiSource(1, other, ref.Location)
	wrongScope.Prompt.Text = "行政区划代码：0576"
	wrongValue := aiSource(2, first, ref.Location)
	wrongValue.Prompt.Text = "行政区划代码：0577"
	right := aiSource(3, first, ref.Location)
	right.Prompt.Text = "行政区划代码：0576"

	sources := []preparedSource{wrongScope, wrongValue}
	if ids := localAuditSourceIDs([]Evidence{ref}, sources); len(ids) != 0 {
		t.Fatalf("其他分册或实填值不一致的证据不能结清当前事项：%v", ids)
	}
	if ids := localAuditSourceIDs([]Evidence{ref}, append(sources, right)); !slices.Equal(ids, []string{"S3"}) {
		t.Fatalf("本地结论必须限定到原件实际值和分册：%v", ids)
	}
}

// TestAuditPlanKeepsTableSixCaptionProof 用途 验证表六顺序号进入字段台账并保留实际标题。
// 参数 t 为两张合成数据摸底调查表的测试上下文。
// 返回值 无。
func TestAuditPlanKeepsTableSixCaptionProof(t *testing.T) {
	doc := Document{Kind: form, AttachmentID: "table-six", FileName: "合成备案表.docx",
		Lines: wordLines([]string{"表六（1/1）数据摸底调查表", "数据名称", "甲",
			"表六（3/2）数据摸底调查表", "数据名称", "乙"})}
	doc.Lines[1].FormRow = fixtureFormRow(doc, 6, 1, 2)
	doc.Lines[4].FormRow = fixtureFormRow(doc, 6, 4, 5)
	doc.Lines[4].FormRow.Page++
	receipt := identityReceipt(t, PlanAuditSubchecks([]Document{doc}, Unit{}),
		filingDataCaptionField, "issue_found")
	if len(receipt.Evidence) != 2 || receipt.Evidence[1].Quote != doc.Lines[3].Text {
		t.Fatalf("表六编号应保留真实标题证据：%+v", receipt)
	}
}

// TestFilingCurrentLevelComparisonKeepsResidualObligations 用途 核对编号续审只扣除已证实的等级原子义务。
// 参数 t 为包含多材料和模型漏项的合成流程测试上下文。
// 返回值 无。
func TestFilingCurrentLevelComparisonKeepsResidualObligations(t *testing.T) {
	formDoc, reportDoc := filingCurrentCountLevelFixtures("测试业务系统", "第二级", "1个", "0个")
	docs := []Document{formDoc, reportDoc}
	model := &DeepSeek{localAuditPlan: localFilingAuditPlan(docs, Unit{})}
	rules := []Rule{{ID: "object_number", Title: "定级对象编号"}}
	input, sources := comparisonInput(nil, nil, []reviewedDocument{{doc: formDoc}}, reportDoc, rules, model.localAuditPlan)
	input.Rules = rules
	group := ruleGroup{rules: []string{"object_number"}, keywords: followupRuleKeywords("object_number", nil)}
	sources = selectGroupSources(sources, group, nil)
	server := model.scopeFollowupLocalChecks(&input, reportDoc, nil, sources)
	receipt, ok := findCurrentLevelPromptReceipt(input.LocalChecks)
	if !ok || !receipt.CrossMaterial || receipt.FilingFieldOnly || receipt.Status != "checked" ||
		len(receipt.SourceIDs) != 3 {
		t.Errorf("编号续审要收到一个有双边三处原件引文的确定性等级回执，实得 %+v", receipt)
	}
	if len(input.ServerComparisons) != 0 || len(server) != 0 || len(input.Rules) != 1 {
		t.Fatal("已核等级不能替代整个编号规则比较")
	}
	otherRules := []Rule{{ID: "system_information", Title: "系统信息"}}
	results, err := validateFollowupWithServerResults(t.Context(),
		[]byte(`{"items":[],"comparisons":[]}`), sources, true, rules, nil, server)
	var gap *comparisonRuleGap
	if reusableRuleChecks(results, rules) || !errors.As(withComparisonRuleGap(err, results), &gap) ||
		!slices.Contains(gap.titles, "定级对象编号") {
		t.Fatalf("模型未返回剩余义务时要保持编号规则执行缺项，结果 %+v，错误 %v", results, err)
	}
	if _, ok := findCurrentLevelPromptReceipt(model.localAuditPromptChecks(sources, otherRules)); ok {
		t.Fatal("已核等级不能移到其他规则")
	}
	withoutReport := slices.DeleteFunc(slices.Clone(sources), func(source preparedSource) bool {
		return source.Ref.materialKey() == reportDoc.materialKey()
	})
	if _, ok := findCurrentLevelPromptReceipt(model.localAuditPromptChecks(withoutReport, rules)); ok {
		t.Fatal("任一原件引文未送出时不能声明该回执已结清")
	}
}

// findCurrentLevelPromptReceipt 用途 查找送给模型的表一 14 与报告 R14 明确回执。
// 参数 checks 为模型请求携带的本地已核字段。
// 返回值 字段回执以及是否实际出现。
func findCurrentLevelPromptReceipt(checks []localAuditPromptCheck) (localAuditPromptCheck, bool) {
	for _, check := range checks {
		if check.Field == filingCurrentReportLevelField {
			return check, true
		}
	}
	return localAuditPromptCheck{}, false
}

// TestComparisonSourcesUseOnlyPairedCurrentLevel 用途 保证跨材料比较只复用已配对的表一 14 与 R14 证据。
// 参数 t 为同一备案表和两个不同对象报告的测试上下文。
// 返回值 无。另一对象的 R14 值不能当成当前备案表的已核字段原文。
func TestComparisonSourcesUseOnlyPairedCurrentLevel(t *testing.T) {
	formDoc, otherReport := filingCurrentCountLevelFixtures("另一业务系统", "第二级", "1个", "0个")
	rules := []Rule{{ID: "object_number", Title: "定级对象编号"}}
	_, sources := comparisonInput(nil, nil, []reviewedDocument{{doc: formDoc}}, otherReport, rules, localFilingAuditPlan([]Document{formDoc, otherReport}, Unit{}))
	for _, source := range sources {
		if source.Ref.AttachmentID == otherReport.AttachmentID && source.Ref.Location == otherReport.Lines[11].Location {
			t.Fatalf("未经同对象原件核实的 R14 不应由本地优先证据注入比较请求：%+v", source.Ref)
		}
	}
}

// TestPendingChecksKeepSeparateFieldOccurrences 用途 确保跨材料和相同字段的另一位置仍有明确送审动作。
// 参数 t 为同一规则内的两处物理字段和双边语义比较测试。
// 返回值 无。
func TestPendingChecksKeepSeparateFieldOccurrences(t *testing.T) {
	formRef := Evidence{AttachmentID: "form", Location: "第 1 段", Quote: "0576"}
	openRef := Evidence{AttachmentID: "form", Location: "第 2 段", Quote: "行政区划代码"}
	reportRef := Evidence{AttachmentID: "report", Location: "第 1 段", Quote: "业务使用范围"}
	sources := []preparedSource{
		{Prompt: promptSource{ID: "S1", Category: form}, Ref: formRef},
		{Prompt: promptSource{ID: "S2", Category: form}, Ref: openRef},
		{Prompt: promptSource{ID: "S3", Category: report}, Ref: reportRef},
	}
	const rule = UnitInformationRuleID
	complete := AuditSubcheck{RuleID: rule, Key: "district_code", Status: "checked",
		ScopeKey: "verified", Evidence: []Evidence{formRef}}
	open := AuditSubcheck{RuleID: rule, Key: "district_code", Status: "insufficient_evidence",
		ScopeKey: "pending", Evidence: []Evidence{openRef}}
	model := DeepSeek{
		auditSubcheckPlan: []AuditSubcheck{complete, open},
		localAuditPlan:    []AuditSubcheck{complete},
	}
	rules := []Rule{{ID: rule, Title: "单位信息核对"}}
	pending := model.pendingAuditChecks(sources[:2], rules, pendingIndependent, nil, nil)
	if len(pending) != 2 || pending[1].ScopeKey != "pending" ||
		!slices.Equal(pending[1].SourceIDs, []string{"S2"}) {
		t.Fatalf("已核实位置应剔除，待核位置应保留：%#v", pending)
	}
	pending = model.pendingAuditChecks(sources, rules, pendingComparison, nil, nil)
	if len(pending) != 2 || pending[1].Action != "cross_material" {
		t.Fatalf("独审字段仅在独审登记，报告职责及独立比较留在续审：%#v", pending)
	}
	pending = model.pendingAuditChecks(sources, rules, pendingComparison, nil, []string{rule})
	if len(pending) != 1 || pending[0].Action != pendingComparison {
		t.Fatalf("服务端比较不能结清相同规则下的报告独立职责：%#v", pending)
	}
	if got := sourcePrompts(sources); len(got) != 3 {
		t.Fatalf("跨材料核对所用的两侧上下文必须保留：%#v", got)
	}
}

// TestPartiallyCheckedFilingDatesRemainPending 用途 保留表三其他日期口径缺证时的独立检查动作。
// 参数 t 为同时存在一组日期差异和一组不完整日期的模拟备案表。
// 返回值 无。
func TestPartiallyCheckedFilingDatesRemainPending(t *testing.T) {
	doc := Document{Kind: form, AttachmentID: "form", Lines: []Line{
		{Location: "第 1 段", Text: "表三 定级对象定级情况"},
		{Location: "第 2 段", Text: "定级时间：2026年10月22日"},
		{Location: "第 3 段", Text: "填表日期：2026年10月23日"},
		{Location: "第 4 段", Text: "定级时间：2026年12月05日"},
	}}
	check := formDateSubcheck(doc)
	if check.Status != "issue_found" || check.finding.Field == "" || settledFilingAuditField(check) {
		t.Fatalf("缺陷保留，其他未读到的日期仍待核：%#v", check)
	}
}
