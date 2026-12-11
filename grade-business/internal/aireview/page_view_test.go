package aireview

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestPageMarkdownWithoutFormalFindings(t *testing.T) {
	raw := []byte(`{
		"contract":"dbdr-review-v2",
		"review_queue":[{"item_id":"rq-only","title":"待确认的线索"}],
		"gaps":[{"gap_id":"gap-only","reason":"未完成的核查"}]
	}`)
	var view pageView
	if err := projectPageItems(raw, Job{Pages: "1"}, &view, nil); err != nil {
		t.Fatal(err)
	}
	if got := renderPageMarkdown(view.Items); got != "# 审核问题清单\n\n本次审核未发现正式问题。\n" {
		t.Fatalf("空问题清单内容错误：%q", got)
	}
}

func TestPageItemsUseChineseReviewExplanations(t *testing.T) {
	pack := filepath.Join(t.TempDir(), "rules.json")
	if err := os.WriteFile(pack, []byte(`{"rules":[{"id":"LP-XREF-006.01","title":"附录标记核查"}]}`), 0600); err != nil {
		t.Fatal(err)
	}
	titles, err := loadReviewRuleTitles(pack)
	if err != nil {
		t.Fatal(err)
	}
	raw := []byte(`{
		"evidence_index":{"anchors":[
			{"id":"original","source_kind":"REPORT_NATIVE","source_sha256":"test-sha","page_no_1based":166},
			{"id":"other","source_kind":"REPORT_NATIVE","source_sha256":"other-sha","page_no_1based":167}
		]},
		"findings":[{"finding_id":"f","rule_id":"LP-XREF-006.01","title":"REQUIRED_MARK",
			"reason":"PARSED_TEMPLATE_REQUIRED_MARK_ABSENT","observed":"指定位置未见审核人员签字","expected":"应有审核人员签字",
			"source_refs":["original","other"]}],
		"checks":[
			{"instance_id":"budget","rule_id":"LP-XREF-006.01","result":"NOT_EXECUTED","reason_codes":["MODEL_CALL_BUDGET_EXHAUSTED"]},
			{"instance_id":"deadline","result":"ERROR","reason_codes":["MODEL_REQUEST_TIMED_OUT"]},
			{"instance_id":"citation","result":"ERROR","reason_codes":["MODEL_OUTPUT_INVALID"],
				"semantic_audit":{"state":"FAILED","validation_error":"MODEL_EVIDENCE_QUOTE_NOT_FOUND"}},
			{"instance_id":"matrix-cell","result":"UNDETERMINED","reason_codes":["PARSED_REPORT_MATRIX_DETAIL_CELLS_REQUIRED"],"source_refs":["original"]},
			{"instance_id":"verified","result":"UNDETERMINED","execution_state":"SUCCEEDED","reason_codes":["SEMANTIC_MODEL_REASON_RECORDED"],
				"semantic_audit":{"state":"VALIDATED","effective_result":"UNDETERMINED","answer":{"reason":"报告证据不足以确定对象范围。"}}},
			{"instance_id":"rejected","result":"UNDETERMINED","reason_codes":["SEMANTIC_MODEL_REASON_RECORDED","FUTURE_CODE"],
				"semantic_audit":{"state":"REJECTED","effective_result":"UNDETERMINED","answer":{"reason":"未经校验的结论。"}}},
			{"instance_id":"prior","result":"UNDETERMINED","reason_codes":["P2_PRIOR_NUMBERED_REPORT_AND_ISSUE_REQUIRED"]},
			{"instance_id":"scope","rule_id":"LP-BASE-002.02","result":"NOT_APPLICABLE","reason_codes":["REPORT_ONLY_EXTERNAL_EVIDENCE_OUT_OF_SCOPE"]},
			{"instance_id":"irrelevant","result":"NOT_APPLICABLE","reason_codes":["CONDITION_NOT_MET"]}
		]
	}`)
	var view pageView
	if err := projectPageItems(raw, Job{Pages: "166-167", SourceSHA256: "test-sha"}, &view, titles); err != nil {
		t.Fatal(err)
	}
	if len(view.Items) != 1 {
		t.Fatalf("页面应仅显示实际发现，得到 %d 条", len(view.Items))
	}
	finding := view.Items[0]
	if finding.Type != "FINDING" || finding.Title != "未见审核人员签字" ||
		finding.Reason != "按报告模板要求，原件的指定位置应有审核人员签字。审核在该位置未发现这项内容。" {
		t.Fatalf("签字问题投影不正确：%+v", finding)
	}
	if finding.Primary == nil || *finding.Primary != 166 || !slices.Equal(finding.Pages, []int{166}) {
		t.Fatalf("原件定位不正确: %+v", finding)
	}
}

func TestPageItemsPromoteDeterministicFindingsAndHideExcludedReasons(t *testing.T) {
	raw := []byte(`{
		"findings":[
			{"finding_id":"math","instance_id":"math-check","priority":"P2","reason":"TOTAL_MISMATCH"},
			{"finding_id":"semantic","instance_id":"semantic-check","priority":"P1","reason":"原文中的不适用项数量与明细总数矛盾"},
			{"finding_id":"legacy","instance_id":"legacy-check","priority":"P2","reason":"WRONG_OBJECT"},
			{"finding_id":"exclusion","instance_id":"excluded-check","priority":"P1","reason":"OTHER"},
			{"finding_id":"missing","instance_id":"missing-check","priority":"P1","reason":"D_REPORT_AUDIT_BACKUP_UNSUPPORTED"},
			{"finding_id":"na-label","priority":"P1","reason":"D_REPORT_APPLICABILITY_LABEL_CONFLICT"},
			{"finding_id":"na-reason","priority":"P1","reason":"D_REPORT_NA_REASON_WRONG_REQUIREMENT"},
			{"finding_id":"verified-blank","priority":"P1","reason":"PARSED_TEMPLATE_REQUIRED_MARK_ABSENT"}
		],
		"checks":[
			{"instance_id":"math-check","result":"FINDING","planning":{"component":"DETERMINISTIC"}},
			{"instance_id":"semantic-check","result":"FINDING","planning":{"component":"SEMANTIC"}},
			{"instance_id":"excluded-check","result":"NOT_APPLICABLE","applicability":"NOT_APPLICABLE"},
			{"instance_id":"missing-check","result":"FINDING","planning":{"component":"DETERMINISTIC"}},
			{"instance_id":"model-gap","result":"UNDETERMINED"},
			{"instance_id":"missing-explanation","result":"UNDETERMINED","reason_codes":["D_REPORT_AUDIT_BACKUP_UNSUPPORTED"]}
		]
	}`)
	for _, tc := range []struct {
		mode, legacyPriority, blankPriority string
	}{
		{modeFull, "P2", "P1"},
		{modeSemantic, "P2", "P1"},
		{modeDeterministic, "P0", "P0"},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			var view pageView
			if err := projectPageItems(raw, Job{Mode: tc.mode, Pages: "1"}, &view, nil); err != nil {
				t.Fatal(err)
			}
			got := make(map[string]string, len(view.Items))
			for _, item := range view.Items {
				got[item.ID] = item.Priority
			}
			want := map[string]string{"finding:math": "P0", "finding:semantic": "P1", "finding:legacy": tc.legacyPriority,
				"finding:verified-blank": tc.blankPriority}
			if len(got) != len(want) {
				t.Fatalf("页面条目 = %v，期望 %v", got, want)
			}
			for id, priority := range want {
				if actual, exists := got[id]; !exists || actual != priority {
					t.Errorf("%s 级别 = %q，期望 %q", id, actual, priority)
				}
			}
		})
	}
}

func TestPageItemsHideObjectMismatchFromRulesAndSemanticReview(t *testing.T) {
	raw := []byte(`{
		"findings":[
			{"finding_id":"rule-access","reason":"D_REPORT_ACCESS_OBJECT_GRANULARITY_UNSUPPORTED"},
			{"finding_id":"rule-trust","reason":"D_REPORT_TRUSTED_CHECK_WRONG_OBJECT"},
			{"finding_id":"model-access","instance_id":"access","rule_id":"LP-JUDGE-009.01",
				"reason":"实测描述的访问控制粒度低于标准要求，构成重大事实矛盾",
				"observed":"要求客体为文件、数据库表级，实测仅核查到客体为功能模块"},
			{"finding_id":"model-trust","instance_id":"trust","rule_id":"LP-JUDGE-009.01",
				"reason":"可信验证引用了其他类别的设备，测评对象不一致"},
			{"finding_id":"model-trust-disabled","instance_id":"trust-disabled","rule_id":"LP-JUDGE-009.01",
				"reason":"本设备未启用可信验证，报告却标为符合"},
			{"finding_id":"model-access-subject","instance_id":"access-subject","rule_id":"LP-JUDGE-009.01",
				"reason":"主体使用共享账号，未达到用户级访问控制粒度",
				"expected":"本项同时要求客体为文件、数据库表级"}
		],
		"checks":[
			{"instance_id":"access","result":"FINDING","planning":{"component":"SEMANTIC","parser_scope":{
				"control_point":"访问控制","item":"访问控制的粒度应达到主体为用户级或进程级，客体为文件、数据库表级"}}},
			{"instance_id":"trust","result":"FINDING","planning":{"component":"SEMANTIC","parser_scope":{"control_point":"可信验证"}}},
			{"instance_id":"trust-disabled","result":"FINDING","planning":{"component":"SEMANTIC","parser_scope":{"control_point":"可信验证"}}},
			{"instance_id":"access-subject","result":"FINDING","planning":{"component":"SEMANTIC","parser_scope":{
				"control_point":"访问控制","item":"访问控制的粒度应达到主体为用户级或进程级，客体为文件、数据库表级"}}}
		]
	}`)
	var view pageView
	if err := projectPageItems(raw, Job{Pages: "1", Mode: modeFull}, &view, nil); err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, item := range view.Items {
		ids = append(ids, item.ID)
	}
	if !slices.Equal(ids, []string{"finding:model-trust-disabled", "finding:model-access-subject"}) {
		t.Fatalf("报告问题 ID = %v", ids)
	}
}

func TestFindingExplanationUsesRecordedDetails(t *testing.T) {
	for _, tc := range []struct {
		code     string
		observed string
		expected string
		title    string
		cause    []string
	}{
		{"DUPLICATE_TABLE_OR_FIGURE_NUMBER", `"编号 表2-7 出现在不同图表"`, `"独立图表分别使用编号"`,
			"编号「表2-7」重复使用", []string{"多个独立图表", "各用一个编号"}},
		{"REPORT_CONTACT_EMAIL_FORMAT_MISMATCH", `"--"`, `"联系人的电子邮件地址"`,
			"联系人邮箱格式不正确", []string{"填写为「--」", "电子邮件地址"}},
		{"DECLARATION_ASSESSOR_NAME_MISMATCH", `"声明落款「甲机构」与封面「乙机构」的测评机构名称不同"`, `"声明落款与报告所列测评机构名称一致"`,
			"声明落款的测评机构名称与报告不一致", []string{"甲机构", "乙机构", "应与报告所列的测评机构名称一致"}},
		{"PARSED_REPORT_MATRIX_DETAIL_FOUR_STATE_MISMATCH", `"附录 C NONCONFORM 为 12"`, `"同对象同控制点附录 D NONCONFORM 为 13"`,
			"附录 C 汇总数量与附录 D 明细不一致", []string{"「不符合」的有 12 项", "「不符合」的有 13 项", "同一对象和控制点"}},
		{"NEW_CODE", `"前置表填写的范围为办公系统"`, `"同一材料范围应一致"`,
			"报告字段范围核对", []string{"前置表填写的范围为办公系统", "同一材料范围应一致"}},
		{"NEW_CODE", `17.5`, `"19"`,
			"报告字段范围核对", []string{"审核记录为「17.5」", "本次核对要求为「19」"}},
		{"NEW_CODE", `{"unsafe": "不得展示"}`, `"本次核对要求"`,
			"报告字段范围核对", []string{"本次核对要求"}},
	} {
		t.Run(tc.code, func(t *testing.T) {
			title, cause := findingExplanation("RULE_IDENTIFIER", "报告字段范围核对", tc.code,
				json.RawMessage(tc.observed), json.RawMessage(tc.expected))
			if title != tc.title || strings.Contains(cause, tc.code) || strings.Contains(cause, "不得展示") {
				t.Fatalf("说明不是可核对的中文：%q / %q", title, cause)
			}
			for _, detail := range tc.cause {
				if !strings.Contains(cause, detail) {
					t.Errorf("原因 %q 缺少事实 %q", cause, detail)
				}
			}
		})
	}
}

// TestMatrixFindingUsesFrozenObjectAndCounts 用途：确认历史批次按原件证据展示对象、控制点及四态计数。
// 参数：t 为 Go 测试上下文。
// 返回值：无，页源不完整时保留已记录的首项差异。
func TestMatrixFindingUsesFrozenObjectAndCounts(t *testing.T) {
	for _, tc := range []struct {
		object, control string
		printedC        [4]string
		printedD        [4]string
		basePage        int
		incomplete      bool
	}{
		{"示例服务器", "身份鉴别", [4]string{"2", "1", "1", "0"}, [4]string{"符合", "符合", "符合", "不符合"}, 1, false},
		{"DB-NODE-07", "Access Control", [4]string{"二", "１", "一", "零"}, [4]string{"COMPLIANT", "符 合", "符合", "NONCOMPLIANT"}, 72, false},
		{"另一数据库设备", "访问控制", [4]string{"2", "1", "1", "0"}, [4]string{"符合", "符合", "符合", "不符合"}, 15, true},
	} {
		t.Run(tc.object, func(t *testing.T) {
			const findingID, unitID = "finding-matrix", "matrix-slot"
			sourceSHA := fmt.Sprintf("source-%d", tc.basePage)
			makeAnchor := func(id, loc, quote string, page int) map[string]any {
				return map[string]any{"id": id, "artifact_locator": loc, "source_kind": "REPORT_OBSERVATION",
					"source_sha256": sourceSHA, "page_no_1based": page, "quote": quote}
			}
			anchors := []any{makeAnchor("section", "#/count_matrices/matrices/0/record", "", tc.basePage)}
			refs := []string{"section"}
			members := []any{}
			for i, state := range matrixViewStates {
				number := []int{2, 1, 1, 0}[i]
				key := fmt.Sprintf("#/count_matrices/matrices/0/cells/%d", i)
				id := fmt.Sprint("matrix-", i)
				anchors = append(anchors, makeAnchor(id, key+"/value", tc.printedC[i], tc.basePage+3))
				refs = append(refs, id)
				members = append(members, matrixViewMember{Status: state, State: "IDENTIFIED", Count: &number,
					PhysicalCell: id, Locator: key, SourceIDs: []string{id}})
			}
			for i, status := range tc.printedD {
				key := fmt.Sprintf("#/item_records/records/%d", i)
				item, result := fmt.Sprint("item-", i), fmt.Sprint("result-", i)
				anchors = append(anchors, makeAnchor(item, key+"/item", "测评要求", tc.basePage+12),
					makeAnchor(result, key+"/conformance", status, tc.basePage+12))
				refs = append(refs, item)
				if !tc.incomplete || i != 3 {
					refs = append(refs, result)
				}
			}
			raw, err := json.Marshal(map[string]any{
				"evidence_index": map[string]any{"anchors": anchors},
				"findings": []any{map[string]any{"finding_id": findingID, "instance_id": "check",
					"rule_id": "LP-XREF-002.01", "reason": matrixCountMismatch,
					"observed": "附录 C CONFORM 为 2", "expected": "同对象同控制点附录 D CONFORM 为 3", "source_refs": refs}},
				"checks": []any{
					map[string]any{"instance_id": "check", "rule_id": "LP-XREF-002.01", "result": "FINDING",
						"planning": map[string]any{"unit_kind": "C/MATRIX_DETAIL_FOUR_STATE", "unit_id": unitID,
							"inputs": map[string]any{"matrix_axis_labels": map[string]string{"OBJECT": tc.object, "CONTROL_POINT": tc.control}}}},
					map[string]any{"rule_id": "LP-XREF-002.01", "result": "NO_FINDING",
						"planning":          map[string]any{"unit_kind": "C/UNIQUE", "unit_id": unitID},
						"relation_evidence": map[string]any{"members": members}},
				},
			})
			if err != nil {
				t.Fatal(err)
			}
			var view pageView
			if err := projectPageItems(raw, Job{Pages: fmt.Sprintf("%d-%d", tc.basePage, tc.basePage+12), SourceSHA256: sourceSHA}, &view, nil); err != nil {
				t.Fatal(err)
			}
			if len(view.Items) != 1 || view.Items[0].Title != "「"+tc.object+"」的「"+tc.control+"」结果汇总与明细不一致" {
				t.Fatalf("缺少对象和控制点：%+v", view.Items)
			}
			item := view.Items[0]
			if tc.incomplete {
				if strings.Contains(item.Reason, "部分符合") || !strings.Contains(item.Reason, "有 3 项") {
					t.Fatalf("缺少原件判定时未回退到已知差异：%s", item.Reason)
				}
				return
			}
			for _, want := range []string{"符合 2 项、部分符合 1 项、不符合 1 项、不适用 0 项",
				"符合 3 项、部分符合 0 项、不符合 1 项、不适用 0 项", "「符合」和「部分符合」数量不同"} {
				if !strings.Contains(item.Reason, want) {
					t.Errorf("页面原因缺少 %q：%s", want, item.Reason)
				}
			}
			if item.Primary == nil || *item.Primary != tc.basePage+3 || !slices.Equal(item.Pages, []int{tc.basePage, tc.basePage + 3, tc.basePage + 12}) {
				t.Errorf("应优先定位矩阵差异原格：%+v", item)
			}
		})
	}
}
