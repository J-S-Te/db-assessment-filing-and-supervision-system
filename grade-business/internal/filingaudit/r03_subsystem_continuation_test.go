package filingaudit

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// TestR03CatiBusinessRequestIncludesAllSubsystemRows 用途 用现有解析和组输入复验真实 CATI 续表。
// 参数 t 为可由 GRADE_R03_CATI_DOCX 指定授权原件的测试上下文。
// 返回值 无。原件不进入仓库。
func TestR03CatiBusinessRequestIncludesAllSubsystemRows(t *testing.T) {
	path := os.Getenv("GRADE_R03_CATI_DOCX")
	if path == "" {
		t.Skip("未提供本地 CATI 原件")
	}
	raw, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	info, err := raw.Stat()
	if err != nil {
		t.Fatal(err)
	}
	lines, err := Parse(t.Context(), filepath.Base(path), raw, info.Size(), nil)
	if err != nil {
		t.Fatal(err)
	}
	doc := Document{Kind: report, AttachmentID: "cati-local-replay", FileName: filepath.Base(path), Lines: lines}
	rows := reportSubsystemRows(doc)
	if len(rows) != 11 {
		t.Fatalf("正式 Word 解析应从子系统表读出 11 个实填名称，实际 %d", len(rows))
	}
	assertR03SourceRows(t, doc, rows)
	assertR03LoopbackCoverage(t, doc, 11, false)
}

// TestR03GroupedSourcesDoNotDropSubsystemContinuation 用途 验证组内筛选保留不含业务关键词的实填行。
// 参数 t 为带表格坐标的合成报告测试上下文。
// 返回值 无。
func TestR03GroupedSourcesDoNotDropSubsystemContinuation(t *testing.T) {
	doc := subsystemReportFixture(t)
	assertR03SourceRows(t, doc, reportSubsystemRows(doc))
}

// assertR03SourceRows 用途 检查名称和同一实际行的功能单元格都进入业务组。
// 参数 t、doc、rows 为测试上下文、原件及已解析的实填名称定位。
// 返回值 无。
func assertR03SourceRows(t *testing.T, doc Document, rows []value) {
	t.Helper()
	group := ruleGroup{id: "business", rules: []string{"business_description"},
		keywords: []string{"承载业务", "子系统名称", "业务功能"}}
	sources, _ := prepareDocumentSources(doc, &group)
	present := make(map[string]bool)
	for _, source := range sources {
		if source.Prompt.Structure != nil {
			present[source.Ref.Location] = true
		}
	}
	var complete int
	for _, row := range rows {
		i := slices.IndexFunc(doc.Lines, func(line Line) bool { return line.Location == row.source.Location })
		if i < 0 || doc.Lines[i].Structure == nil {
			t.Fatal("子系统名称缺少原件坐标")
		}
		cell := doc.Lines[i].Structure
		if present[row.source.Location] && slices.ContainsFunc(doc.Lines, func(line Line) bool {
			return line.Structure != nil && line.Structure.Table == cell.Table &&
				line.Structure.Row == cell.Row && line.Structure.Column > cell.Column &&
				strings.TrimSpace(line.Text) != "" && present[line.Location]
		}) {
			complete++
		}
	}
	if complete != len(rows) {
		t.Fatalf("业务组送审范围应同时包含每行名称与功能，实际 %d/%d", complete, len(rows))
	}
}

// TestR03TerminalCannotPassOrClaimEmptyWithoutRowCoverage 用途 验证有数据但未逐行核对时的发布边界。
// 参数 t 为合成续表和旧式模型回包的测试上下文。
// 返回值 无。
func TestR03TerminalCannotPassOrClaimEmptyWithoutRowCoverage(t *testing.T) {
	doc := subsystemReportFixture(t)
	const claim = "R03-04 子系统表仅见表头，未见名称及功能行。"
	ref := reportSubsystemRows(doc)[0].source
	checks := []Result{{RuleID: "business_description", Status: "pass", Message: claim, Evidence: []Evidence{ref},
		findings: []reviewFinding{{Kind: "pending", Code: "R03", Field: "sub_system_table",
			Text: claim, Evidence: []Evidence{ref}}}}}
	coverage := AuditCoverage([]Document{doc}, BatchResult{}, checks, true)
	ReconcileTerminalAuditSummary(checks, coverage, []Document{doc})
	issues := PublishTerminalAuditIssues(checks, coverage, []Document{doc})
	if checks[0].Status == "pass" || strings.Contains(checks[0].Message, "仅见表头") ||
		slices.ContainsFunc(issues, func(issue Issue) bool { return strings.Contains(issue.Message, "仅见表头") }) {
		t.Fatalf("未覆盖的实填表不能通过或被称为空表，得到 %+v / %+v", checks, issues)
	}
}

// TestR03ReportsMissingOrCrossRowReceipts 用途 验证只有当前行完整的名称及功能才可解除发布阻断。
// 参数 t 为合成报告与回环供应商的测试上下文。
// 返回值 无。
func TestR03ReportsMissingOrCrossRowReceipts(t *testing.T) {
	doc := subsystemReportFixture(t)
	t.Run("完整", func(t *testing.T) { assertR03LoopbackCoverage(t, doc, 2, false) })
	t.Run("错行", func(t *testing.T) { assertR03LoopbackCoverage(t, doc, 1, true) })
}

// assertR03LoopbackCoverage 用途 经真实分组 HTTP 路径核对每行发送、引文验证及终态发布。
// 参数 t、doc、want、crossRow 分别为测试上下文、原件、预期有效回执数和是否注入错行引用。
// 返回值 无。
func assertR03LoopbackCoverage(t *testing.T, doc Document, want int, crossRow bool) {
	t.Helper()
	_, tableRows := subsystemTableRows(doc.Lines)
	rules := slices.DeleteFunc(Rules(), func(rule Rule) bool { return rule.ID != "business_description" })
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var wire struct{ Messages []struct{ Content string } }
		if err := json.NewDecoder(r.Body).Decode(&wire); err != nil || len(wire.Messages) != 2 {
			t.Errorf("读取分组请求失败：%v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		var input struct{ Sources []promptSource }
		if err := json.Unmarshal([]byte(wire.Messages[1].Content), &input); err != nil {
			t.Errorf("读取模型原文失败：%v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		sources := make(map[string]promptSource)
		for _, source := range input.Sources {
			sources[source.Location] = source
		}
		item := aiItem{RuleID: "business_description", Status: "pass", Message: "R03 审核完成"}
		if !strings.Contains(wire.Messages[0].Content, reportSubsystemRowField) {
			t.Error("送审提示必须明确要求逐行回执")
		}
		for index, row := range tableRows {
			if len(row.name) == 0 || len(row.function) == 0 {
				t.Error("回放原件必须含名称和功能栏")
				continue
			}
			name := sources[doc.Lines[row.name[0]].Location]
			function := sources[doc.Lines[row.function[0]].Location]
			if crossRow && index == len(tableRows)-1 {
				function = sources[doc.Lines[tableRows[0].function[0]].Location]
			}
			if name.ID == "" || function.ID == "" {
				t.Errorf("原件物理第 %d 行未完整进入模型请求", row.number)
				continue
			}
			refs := []aiCitation{{SourceID: name.ID, Quote: name.Text},
				{SourceID: function.ID, Quote: firstSubsystemQuote(function.Text)}}
			if len(item.Evidence) == 0 {
				item.Evidence = refs[:1]
			}
			item.Findings = append(item.Findings, aiFinding{Kind: "checked", Code: "R03",
				Field: reportSubsystemRowField, Text: "核读本行名称和功能", Evidence: refs})
		}
		data, err := json.Marshal(map[string][]aiItem{"items": {item}})
		if err != nil {
			t.Error(err)
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		_, _ = fmt.Fprintf(w, `{"choices":[{"finish_reason":"stop","message":{"content":%q}}]}`, data)
	}))
	defer server.Close()
	model := newDeepSeek(defaultDeepSeekConfig(), "fixture-key")
	model.endpoint = server.URL
	group := ruleGroup{id: "business", rules: []string{"business_description"}, keywords: []string{"承载业务"}}
	checks, err := model.requestDocumentGroup(t.Context(), doc, Unit{}, group, rules, nil)
	if err != nil || len(checks) != 1 {
		t.Fatalf("组内结论应正常解析：%+v，错误 %v", checks, err)
	}
	coverage := AuditCoverage([]Document{doc}, BatchResult{}, checks, true)
	ReconcileTerminalAuditSummary(checks, coverage, []Document{doc})
	passed := 0
	for _, item := range coverage.Subchecks {
		if item.Key == reportSubsystemRowField && item.Status == "checked" {
			passed++
		}
	}
	if passed != want || (checks[0].Status == "pass") != (want == len(tableRows)) {
		t.Fatalf("有效回执数应为 %d，实际 %d/%d，终审 %s", want, passed, len(tableRows), checks[0].Status)
	}
}

// firstSubsystemQuote 用途 从已发送的长功能段抽取可用于回环测试的连续短引文。
// 参数 text 为送审原文。
// 返回值 段落最多二十个字符的原句。
func firstSubsystemQuote(text string) string {
	chars := []rune(text)
	return string(chars[:min(len(chars), 20)])
}

// TestR03RetainsIndependentBusinessDefect 用途 验证清除空表误报时保留同规则下的另一项缺陷。
// 参数 t 为混合业务摘要和真实表格坐标的验证上下文。
// 返回值 无。
func TestR03RetainsIndependentBusinessDefect(t *testing.T) {
	doc := subsystemReportFixture(t)
	ref := reportSubsystemRows(doc)[0].source
	const absent = "R03-04 子系统表仅见表头，未见名称及功能行。"
	const independent = "R03-06 报告所列业务流程与附图流程方向冲突。"
	check := Result{RuleID: "business_description", Status: "fail", Message: absent + independent,
		Evidence: []Evidence{ref}}
	removeFalseSubsystemClaims(&check, []Document{doc})
	if check.Status != "fail" || check.Message != independent {
		t.Fatalf("清除空表断言后仍需保留独立缺陷，实际 %+v", check)
	}
}

// TestR03RequiresRowReceiptToReuseSourceCoverage 用途 验证长文补审不会把其他业务引文记为逐行已核。
// 参数 t 为可重复出现的子系统行和覆盖记录的测试上下文。
// 返回值 无。
func TestR03RequiresRowReceiptToReuseSourceCoverage(t *testing.T) {
	doc := subsystemReportFixture(t)
	sources, _ := prepareDocumentSources(doc, nil)
	ref := reportSubsystemRows(doc)[0].source
	pos := slices.IndexFunc(sources, func(source preparedSource) bool {
		return source.Ref.Location == ref.Location && source.subsystemCell
	})
	if pos < 0 {
		t.Fatal("子系统名称作为独立原文参与覆盖记录")
	}
	source := sources[pos]
	snapshot := make(documentWindowCoverage)
	check := Result{RuleID: "business_description", Status: "pass", Evidence: []Evidence{ref}}
	snapshot.record([]preparedSource{source}, []Result{check})
	if slices.Contains(snapshot[source.windowCoverageKey()], check.RuleID) {
		t.Fatal("其他业务结论不能结清这个具体子系统行")
	}
	check.findings = []reviewFinding{{Kind: "checked", Source: subsystemRowReviewSource, Evidence: []Evidence{ref}}}
	snapshot.record([]preparedSource{source}, []Result{check})
	if !slices.Contains(snapshot[source.windowCoverageKey()], check.RuleID) {
		t.Fatal("具有当前原文的已核回执应能用于后续补审的去重")
	}
}
