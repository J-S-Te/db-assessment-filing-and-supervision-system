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

// TestUnitFollowupUsesRealRoleAndKeepsUnprovenAssociation 用途 验证报告 R01 与表一 01 有原文但对象待核时，单位比较可正确收口。
// 参数 t 提供合成 Word 附件和回环模型替身。
// 返回值 无。
func TestUnitFollowupUsesRealRoleAndKeepsUnprovenAssociation(t *testing.T) {
	for _, scenario := range []struct {
		name, reportName, reportRole, expectedText string
		ownsComparison                             bool
	}{
		{"名称归属待核", "另一地合成业务系统", "合成档案单位为该定级对象的定级责任单位，承担保护责任。",
			"对象归属待核", true},
		{"明确同一对象和同名单位", "合成系统", "合成档案单位为该定级对象的定级责任单位，承担保护责任。",
			"单位名称一致", true},
		{"同一对象但单位称谓不同", "合成系统", "合成档案单位下属部门为该定级对象的定级责任单位。",
			"需核实法人归属", false},
		{"建设主体不能作为定级责任单位", "另一地合成业务系统", "合成档案单位负责建设。",
			"需核实法人归属", false},
		{"附件同名单位不属于R01", "合成系统", "定级责任单位：合成档案单位",
			"需核实法人归属", false},
		{"历史职责不能当作当前R01", "另一地合成业务系统", "原先合成档案单位为该定级对象的定级责任单位。",
			"需核实法人归属", false},
		{"模板占位不是已填写的单位", "另一地合成业务系统", "XX单位XX部门为该定级对象的定级责任单位。",
			"需核实法人归属", false},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			formDoc := objectFieldsFixture(t)
			formDoc.Lines = append(formDoc.Lines,
				Line{Location: "第 899 段", Text: "单位名称", FormRow: &filingFormRow{Table: 1, Cells: []filingFormCell{
					{Text: "01"}, {Text: "单位名称", Location: "第 899 段"},
					{Text: "合成档案单位", Location: "第 900 段"},
				}}},
				Line{Location: "第 900 段", Text: "合成档案单位"})

			reportDoc, _, _ := reportConclusionNameFixture(t, scenario.reportName)
			role := Line{Location: "第 901 段", Text: scenario.reportRole}
			if strings.HasPrefix(scenario.name, "附件") {
				reportDoc.Lines = append(reportDoc.Lines, Line{Location: "第 900 段", Text: "附件"}, role)
			} else {
				reportDoc.Lines = append([]Line{
					{Location: "第 898 段", Text: "（一）责任主体"}, role,
					{Location: "第 902 段", Text: "（二）定级对象构成"},
				}, reportDoc.Lines...)
			}
			var calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var wire completionInput
				var input reviewFollowup
				if json.NewDecoder(r.Body).Decode(&wire) != nil || len(wire.Messages) != 4 {
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				body, _ := wire.Messages[3].Content.(string)
				if json.Unmarshal([]byte(body), &input) != nil {
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				calls.Add(1)
				owned := slices.Contains(input.ServerComparisons, UnitInformationRuleID)
				if owned != scenario.ownsComparison {
					t.Errorf("跨材料比较职责不正确：%v", input.ServerComparisons)
				}
				var reportRef aiCitation
				for _, source := range input.Sources {
					if source.Category == report && strings.Contains(source.Text, scenario.reportRole) {
						reportRef = aiCitation{SourceID: source.ID, Quote: scenario.reportRole}
						break
					}
					if source.Category == report && source.Location == "第 901 段" &&
						strings.Contains(source.Text, "定级责任单位") {
						reportRef = aiCitation{SourceID: source.ID, Quote: source.Text}
					}
				}
				var refs []aiCitation
				if reportRef.SourceID != "" {
					refs = append(refs, reportRef)
				}
				if scenario.ownsComparison && len(refs) == 0 {
					t.Error("报告原文没有纳入本轮取证")
				}
				items := []aiItem{{RuleID: UnitInformationRuleID, Status: "manual",
					Message: "报告单件的独立单位说明仍需复核", Evidence: refs}}
				comparisons := []aiItem{}
				if !owned && scenario.ownsComparison {
					// 复现已知回包形态：把名录差异放到双边比较且仅引用一侧。
					comparisons = append(comparisons, aiItem{RuleID: UnitInformationRuleID, Status: "conflict",
						Message: "备案表信用代码与本地单位名录不一致", Evidence: []aiCitation{reportRef}})
				} else if !owned {
					comparisons = append(comparisons, aiItem{RuleID: UnitInformationRuleID, Status: "unresolved",
						Message: "需核实法人归属"})
				}
				response, _ := json.Marshal(map[string]any{"items": items, "comparisons": comparisons})
				fmt.Fprintf(w, `{"choices":[{"finish_reason":"stop","message":{"content":%q}}]}`, response)
			}))
			t.Cleanup(server.Close)
			model := newDeepSeek(defaultDeepSeekConfig(), "fixture-key")
			model.endpoint = server.URL
			rules := []Rule{{ID: UnitInformationRuleID}}
			result, err := model.requestFollowupGroup(t.Context(), reviewedDocument{doc: reportDoc},
				[]reviewedDocument{{doc: formDoc}}, Unit{}, nil, ComparingMaterials, nil, auditRuleGroups[0], rules)
			if err != nil || calls.Load() != 1 || len(result) != 1 ||
				!strings.Contains(result[0].Message, scenario.expectedText) ||
				!strings.Contains(result[0].Message, "报告单件的独立单位说明") {
				t.Fatalf("应分别保留单件和跨材料结果，实际调用 %d 次，结果 %+v，错误 %v",
					calls.Load(), result, err)
			}
			if scenario.ownsComparison && !slices.ContainsFunc(result[0].Evidence, func(e Evidence) bool {
				return e.AttachmentID == formDoc.AttachmentID && e.Location == "第 900 段"
			}) {
				t.Fatalf("结果缺少备案表实填值出处：%+v", result)
			}
		})
	}
}

// TestUnitFollowupDoesNotReaskVerifiedReportRole 用途 在报告单位与绑定单位精确核对后复用本地回执。
// 参数 t 为两个原件和无须接受重复模型请求的测试上下文。
// 返回值 无。
func TestUnitFollowupDoesNotReaskVerifiedReportRole(t *testing.T) {
	formDoc := objectFieldsFixture(t)
	formDoc.Lines = append(formDoc.Lines,
		Line{Location: "第 89 段", FormRow: &filingFormRow{Table: 1, Cells: []filingFormCell{
			{Text: "01"}, {Text: "单位名称", Location: "第 89 段"}, {Text: "合成文化中心", Location: "第 90 段"},
		}}, Text: "单位名称"},
		Line{Location: "第 90 段", Text: "合成文化中心"})
	reportDoc, _, _ := reportConclusionNameFixture(t, "合成系统")
	reportDoc.Lines = append([]Line{
		{Location: "第 3 段", Text: "（一）责任主体"},
		{Location: "第 4 段", Text: "合成文化中心为该定级对象的定级责任单位。"},
		{Location: "第 5 段", Text: "（二）定级对象构成"},
	}, reportDoc.Lines...)
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusBadRequest)
	}))
	t.Cleanup(server.Close)
	model := newDeepSeek(defaultDeepSeekConfig(), "fixture-key")
	model.endpoint = server.URL
	rules := []Rule{{ID: UnitInformationRuleID}}
	got, err := model.requestFollowupGroup(t.Context(), reviewedDocument{doc: reportDoc},
		[]reviewedDocument{{doc: formDoc}}, Unit{Name: "合成文化中心"}, nil, ComparingMaterials, nil,
		auditRuleGroups[0], rules)
	if err != nil || calls.Load() != 0 || len(got) != 1 || got[0].Status != "pass" ||
		!strings.Contains(got[0].Message, "系统绑定单位") || !strings.Contains(got[0].Message, unitComparisonMatch) {
		t.Fatalf("已经由双方材料和名录证明的两项核对应直接发布：调用=%d，结果=%+v，错误=%v", calls.Load(), got, err)
	}
}
