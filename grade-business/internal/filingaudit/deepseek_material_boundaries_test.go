package filingaudit

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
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
		{"不同单位角色", "system_and_unit", "定级单位名称 甲单位", "运营使用单位名称 乙单位", false},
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
