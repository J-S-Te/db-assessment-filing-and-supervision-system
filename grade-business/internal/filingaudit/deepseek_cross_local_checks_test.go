package filingaudit

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
)

// TestBatchRoutesLocallyVerifiedPersonnel 用途 验证姓名差异由原件确认，同时继续审核报告职责。
// 参数 t 为一表一报且各有实填姓名的测试上下文。
// 返回值 无。
func TestBatchRoutesLocallyVerifiedPersonnel(t *testing.T) {
	files := personnelReviewFiles()
	files[1].doc.Lines[2].Text = "由孙样为直接负责的主管人员。"
	docs := []Document{files[0].doc, files[1].doc}
	var comparisons, summaries atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		checkPersonnelRoutingRequest(t, w, r, &comparisons, &summaries)
	}))
	defer server.Close()

	model := newDeepSeek(defaultDeepSeekConfig(), "fixture-key")
	model.endpoint = server.URL
	batch, err := model.AssessBatch(t.Context(), docs, Unit{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if comparisons.Load() != 1 || summaries.Load() == 0 {
		t.Fatalf("姓名由本地结清后，不应为缺少模型姓名比较再次续审：跨材料 %d 次，终审 %d 次",
			comparisons.Load(), summaries.Load())
	}
	index := slices.IndexFunc(batch.Checks, func(check Result) bool {
		return check.RuleID == "responsible_person"
	})
	if index < 0 || batch.Checks[index].Status != "fail" {
		t.Fatalf("本地姓名不一致应发布为主管人员缺陷：%+v", batch.Checks)
	}
	got := batch.Checks[index]
	if !slices.ContainsFunc(got.findings, func(finding reviewFinding) bool {
		if finding.Field != personnelContactField || finding.Kind != "cross_defect" || len(finding.Evidence) < 2 ||
			finding.Evidence[0].AttachmentID != "form" ||
			finding.Evidence[len(finding.Evidence)-1].AttachmentID != "report" {
			return false
		}
		return !slices.ContainsFunc(finding.Evidence, func(ref Evidence) bool {
			return ref.AttachmentID != "form" && ref.AttachmentID != "report"
		})
	}) {
		t.Fatalf("姓名缺陷须保留两份原件实填证据：%+v", got)
	}
	if !strings.Contains(got.Message, "应急巡检职责") &&
		!slices.ContainsFunc(got.findings, func(finding reviewFinding) bool {
			return finding.Kind == "pending" && strings.Contains(finding.Text, "应急巡检职责")
		}) {
		t.Fatalf("姓名比较覆盖了独立职责待核：%+v", got)
	}
}

// checkPersonnelRoutingRequest 用途 核对模型仍审核主管人员职责，已确认姓名仅在双边请求中排除。
// 参数 t、w、r 为测试上下文及请求响应，comparisons、summaries 记录已观察到的模型阶段。
// 返回值 无。
func checkPersonnelRoutingRequest(t *testing.T, w http.ResponseWriter, r *http.Request,
	comparisons, summaries *atomic.Int32,
) {
	t.Helper()
	var request struct {
		Messages []struct{ Content json.RawMessage }
	}
	if json.NewDecoder(r.Body).Decode(&request) != nil || len(request.Messages) < 2 {
		t.Error("模型请求正文不可读")
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	raw := request.Messages[len(request.Messages)-1].Content
	var text string
	if json.Unmarshal(raw, &text) != nil {
		var parts []aiContent
		if json.Unmarshal(raw, &parts) != nil || len(parts) != 1 {
			t.Error("模型请求未取得实际材料输入")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		text = parts[0].Text
	}
	type localCheck struct {
		Field         string
		Status        string
		CrossMaterial bool
		SourceIDs     []string
	}
	var input struct {
		Stage             string
		LocalChecks       []localCheck
		Rules             []Rule
		FileReviews       json.RawMessage
		ServerComparisons []string
	}
	if json.Unmarshal([]byte(text), &input) != nil {
		t.Error("模型输入无法解码")
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	cross, summary := input.Stage == "cross_check", len(input.FileReviews) > 0
	if cross {
		comparisons.Add(1)
		if !slices.Equal(input.ServerComparisons, []string{"responsible_person"}) {
			t.Errorf("跨材料请求应明确姓名比较由后端完成，同时保留报告职责审核：%v", input.ServerComparisons)
		}
	}
	if summary {
		summaries.Add(1)
	}
	for _, rule := range input.Rules {
		if rule.ID != "responsible_person" {
			continue
		}
		found := slices.ContainsFunc(input.LocalChecks, func(check localCheck) bool {
			return check.Field == personnelContactField && check.Status == "issue_found" &&
				check.CrossMaterial && len(check.SourceIDs) >= 2
		})
		if found != (cross || summary) {
			t.Errorf("姓名差异应只从双边核验事项移出：跨材料=%t 终审=%t 已核=%t", cross, summary, found)
		}
	}
	items := make([]aiItem, 0, len(input.Rules))
	for _, rule := range input.Rules {
		message := "待引用原件核对"
		if rule.ID == "responsible_person" {
			message = "报告 R05 应急巡检职责仍待核实。"
		}
		items = append(items, aiItem{RuleID: rule.ID, Status: "manual", Message: message})
	}
	payload := map[string]any{"items": items}
	if cross {
		payload["comparisons"] = slices.DeleteFunc(unresolvedComparisonFixtures(input.Rules), func(item aiItem) bool {
			return item.RuleID == "responsible_person"
		})
	}
	body, _ := json.Marshal(payload)
	fmt.Fprintf(w, `{"choices":[{"finish_reason":"stop","message":{"content":%q}}]}`, body)
}

// TestPersonnelNeedsExplicitObjectIdentity 用途 验证无同对象证据时两个人名不同只能待核。
// 参数 t 为单件和多件配对歧义的合成材料测试上下文。
// 返回值 无。
func TestPersonnelNeedsExplicitObjectIdentity(t *testing.T) {
	formDoc := auditFixture(form, "备案表.docx", "网络安全责任部门联系人 姓名 赵样")
	reportDoc := auditFixture(report, "报告.docx", "（五）安全责任", "直接负责的主管人员：孙样")
	for _, docs := range [][]Document{
		{formDoc, reportDoc},
		{formDoc, reportDoc, auditFixture(report, "其他报告.docx", "定级对象名称：其他系统")},
	} {
		var outcome evaluation
		evaluateResponsibilityContact(&outcome, docs)
		if len(outcome.Failed) != 0 || len(outcome.Manual) == 0 {
			t.Fatalf("缺少可核对的对象标识时必须待核：%+v", outcome)
		}
	}
}

// TestConclusionNameMismatchRequiresObjectNumber 用途 防止同批中的名称差异被当作材料已配对的依据。
// 参数 t 为有编号、缺编号和编号冲突的原件测试上下文。
// 返回值 无。
func TestConclusionNameMismatchRequiresObjectNumber(t *testing.T) {
	for _, scenario := range []struct {
		name, reportNumber, reportName, want string
	}{
		{"无独立对象编号", "", "另一系统", "insufficient_evidence"},
		{"同一对象明确编号", "260001", "另一系统", "issue_found"},
		{"同名但对象编号冲突", "260002", "合成系统", "insufficient_evidence"},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			formDoc := identityWordFixture(t, nil, "合成系统")
			formDoc.Lines = append(formDoc.Lines,
				Line{Location: "第 100 段", Text: "定级对象编号：260001"})
			reportDoc, _, _ := reportConclusionNameFixture(t, scenario.reportName)
			if scenario.reportNumber != "" {
				reportDoc.Lines = append(reportDoc.Lines,
					Line{Location: "第 101 段", Text: "定级对象编号：" + scenario.reportNumber})
			}
			receipt := identityNameSubcheck(formDoc, reportDoc)
			if receipt.Status != scenario.want {
				t.Fatalf("R14 对象身份口径错误，预期 %s 实际 %+v", scenario.want, receipt)
			}
		})
	}
}

// TestLocalLevelComparisonRequiresUniqueExplicitValues 用途 验证只在双方对象和最终等级均唯一时比较。
// 参数 t 为两份同对象材料和一份有相互矛盾实填等级的报告测试上下文。
// 返回值 无。
func TestLocalLevelComparisonRequiresUniqueExplicitValues(t *testing.T) {
	formDoc := auditFixture(form, "备案表.docx", "定级对象名称：合成系统", "安全保护等级：第三级")
	reportDoc := auditFixture(report, "报告.docx", "定级对象名称：合成系统", "安全保护等级：第二级")
	checks := PlanAuditSubchecks([]Document{formDoc, reportDoc}, Unit{})
	level := identityReceipt(t, checks, finalProtectionComparisonField, "issue_found")
	if len(level.Evidence) != 2 || level.finding.Kind != "cross_defect" ||
		!strings.Contains(level.Message, "第三级") || !strings.Contains(level.Message, "第二级") {
		t.Fatalf("同对象明确的最终等级差异应保留真实双边依据：%+v", level)
	}
	reportDoc.Lines = append(reportDoc.Lines, Line{Location: "第 8 段", Text: "安全保护等级：第四级"})
	checks = PlanAuditSubchecks([]Document{formDoc, reportDoc}, Unit{})
	if slices.ContainsFunc(checks, func(item AuditSubcheck) bool {
		return item.Key == finalProtectionComparisonField
	}) {
		t.Fatal("报告本身等级冲突时应保留跨材料比对待核")
	}
}

// TestCrossMaterialChecksPairByUniqueObjectNumber 用途 验证同名对象只按独立编号配对。
// 参数 t 为两个同名对象及可选重复报告的测试上下文。
// 返回值 无。
func TestCrossMaterialChecksPairByUniqueObjectNumber(t *testing.T) {
	formA := crossMaterialFixture(form, "form-A", "260001", "甲样", "2026年10月22日")
	formB := crossMaterialFixture(form, "form-B", "260002", "乙样", "2026年10月23日")
	reportA := crossMaterialFixture(report, "report-A", "260001", "丙样", "2026年10月22日")
	reportB := crossMaterialFixture(report, "report-B", "260002", "乙样", "2026年10月23日")
	duplicate := crossMaterialFixture(report, "duplicate", "260002", "丁样", "2026年10月24日")
	for _, tc := range []struct {
		name string
		docs []Document
		want int
	}{
		{"逆序的唯一编号", []Document{formA, reportB, formB, reportA}, 2},
		{"编号重复只影响对应对象", []Document{formA, reportB, formB, reportA, duplicate}, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			checks := PlanAuditSubchecks(tc.docs, Unit{})
			for _, field := range []string{personnelContactField, crossDateFieldPrefix + "classification_date"} {
				count := 0
				for _, check := range checks {
					if check.Key != field || len(check.Evidence) != 2 {
						continue
					}
					count++
					left, right := check.Evidence[0].AttachmentID, check.Evidence[1].AttachmentID
					if left == "form-A" && right != "report-A" || left == "form-B" && right != "report-B" ||
						left != "form-A" && left != "form-B" {
						t.Fatalf("发现同名对象错配：%+v", check)
					}
				}
				if count != tc.want {
					t.Fatalf("%s 应有 %d 个唯一配对，实得 %d", field, tc.want, count)
				}
			}
		})
	}
}

// crossMaterialFixture 用途 构造具有可定位原件编号、日期及实填姓名的同名测试材料。
// 参数 kind、id、number、name、date 为原件类型、附件标识、对象编号、姓名和定级日期。
// 返回值 合成的单对象主材料。
func crossMaterialFixture(kind, id, number, name, date string) Document {
	role := "网络安全责任部门联系人 姓名 "
	if kind == report {
		role = "直接负责的主管人员："
	}
	return Document{Kind: kind, AttachmentID: id, FileName: id + ".docx",
		Lines: wordLines([]string{"定级对象名称：同名系统", "定级对象编号：" + number,
			"定级时间：" + date, role + name})}
}

// TestVerifiedObjectNameComparisonLeavesReportTitleReview 用途 验证本地对象名称比较独立于报告标题和正文审核。
// 参数 t 为具有真实结论表值格的合成原件及续审回包测试上下文。
// 返回值 无。
func TestVerifiedObjectNameComparisonLeavesReportTitleReview(t *testing.T) {
	formDoc := objectFieldsFixture(t)
	reportDoc, _, _ := reportConclusionNameFixture(t, "合成系统")
	model := newDeepSeek(defaultDeepSeekConfig(), "fixture-key")
	model.localAuditPlan = localFilingAuditPlan([]Document{formDoc, reportDoc}, Unit{})
	rules := slices.DeleteFunc(Rules(), func(rule Rule) bool { return rule.ID != SystemInformationRuleID })
	own, _ := prepareAISources(reportDoc)
	input, sources := comparisonInput(own, nil, []reviewedDocument{{doc: formDoc}}, reportDoc, rules, model.localAuditPlan)
	input.Rules = rules
	local := model.scopeFollowupLocalChecks(&input, reportDoc, nil, sources)
	if !slices.Equal(input.ServerComparisons, []string{SystemInformationRuleID}) || len(local) != 1 {
		t.Fatalf("双边值格已核验时应仅省略模型对象名称比较：%+v", input.ServerComparisons)
	}
	titlePending := "定级报告封面标题仍待核实"
	raw, _ := json.Marshal(map[string][]aiItem{
		"items":       {{RuleID: SystemInformationRuleID, Status: "manual", Message: titlePending}},
		"comparisons": {},
	})
	results, err := validateFollowupWithServerResults(t.Context(), raw, sources, true, rules, nil, local)
	if err != nil || len(results) != 1 || results[0].Status != "manual" ||
		!strings.Contains(results[0].Message, titlePending) ||
		!strings.Contains(results[0].Message, "名称一致") {
		t.Fatalf("继续等待标题审核，同时保留双边名字结论：%+v，%v", results, err)
	}
	withoutReport, _ := json.Marshal(map[string][]aiItem{"items": {}, "comparisons": {}})
	results, err = validateFollowupWithServerResults(t.Context(), withoutReport, sources, true, rules, nil, local)
	if err == nil || len(results) != 0 {
		t.Fatalf("本地跨材料结果不能填补独立报告审核漏项：%+v，%v", results, err)
	}
}
